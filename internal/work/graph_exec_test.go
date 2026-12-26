//go:build integration

package work

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
)

// fakeGraph is the git and GitHub side of plan graphs for the orchestrator tests.
type fakeGraph struct {
	gmu      sync.Mutex
	prepared int
	// preparedIn are the projects PrepareIntegration was called for, one per call ("" the primary);
	// removedIn those RemoveIntegration was, droppedIn those DropIntegration was.
	preparedIn []string
	removedIn  []string
	droppedIn  []string
	prepErr    error
	specs      []BuilderSpec
	startErr   error
	merges     []string // piece ids, one per MergePiece call
	mergedIn   []string // the projects of those pieces
	mergeQueue map[string][]MergeOutcome
	mergeErr   error
	salvaged   []string
	prs        []string // titles
	prBodies   []string
	prReqs     []PRRequest
	prErr      error
	// openPRs are pull requests GitHub already has, by branch: OpenPR adopts one, as the daemon does.
	openPRs map[string]PR
	// labelErr makes adding labels fail; salvageNote is what Salvage reports.
	labelErr    string
	salvageNote string
	salvageErr  error
	costs       map[string]int64
	removed     int
	fkBranches  int
	// crashAfterStart makes StartBuilder create the session and then panic, as a daemon dying before
	// it could record the builder does; placed is where each session was put.
	crashAfterStart bool
	// onStart, when set, is called after a builder, reviewer or worker session was created and before
	// the start returns: a test blocks in it to cancel the work while the session is being created.
	onStart func(kind string)
	// notAncestor are merge commits the integration branch does not contain.
	notAncestor map[string]bool
	placed      map[string][2]string
	// reviewers: StartReviewer specs, RefreshReviewer calls ("session ref"), and their errors.
	reviewSpecs   []ReviewerSpec
	refreshes     []string
	refreshErr    error
	startRevErr   error
	revStartCalls int
	// syncErr makes SyncIntegration fail; buildersAtSync are how many builders had started at each
	// sync, syncedIn the project of each. updates are the UpdatePR calls; updateErr makes them fail.
	syncErr        error
	buildersAtSync []int
	syncedIn       []string
	updates        []PRUpdate
	updateErr      error
}

func (f *fakeAgents) StartReviewer(w store.Work, spec ReviewerSpec) (string, error) {
	f.gmu.Lock()
	f.revStartCalls++
	if f.startRevErr != nil {
		err := f.startRevErr
		f.gmu.Unlock()
		return "", err
	}
	f.reviewSpecs = append(f.reviewSpecs, spec)
	hook := f.onStart
	f.gmu.Unlock()
	f.set(spec.SessionID, SessionInfo{Exists: true, ChatID: "rchat-" + spec.SessionID})
	if hook != nil {
		hook("reviewer")
	}
	return "/scratch/" + spec.SessionID, nil
}

func (f *fakeAgents) RefreshReviewer(sessionID, ref string) (string, error) {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	if f.refreshErr != nil {
		return "", f.refreshErr
	}
	f.refreshes = append(f.refreshes, sessionID+" "+ref)
	return fmt.Sprintf("tip%d", len(f.refreshes)), nil
}

// reviewerSpecs are the reviewers started so far.
func (f *fakeAgents) reviewerSpecs() []ReviewerSpec {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	return append([]ReviewerSpec(nil), f.reviewSpecs...)
}

func (f *fakeAgents) refreshLog() []string {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	return append([]string(nil), f.refreshes...)
}

func (f *fakeAgents) PrepareIntegration(w store.Work, repo string) (string, error) {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	if f.prepErr != nil {
		return "", f.prepErr
	}
	f.prepared++
	f.preparedIn = append(f.preparedIn, repo)
	if repo != "" {
		return "/int/" + repo + "/" + w.IntegrationBranch, nil
	}
	return "/int/" + w.IntegrationBranch, nil
}

func (f *fakeAgents) StartBuilder(w store.Work, spec BuilderSpec) (string, string, error) {
	f.gmu.Lock()
	if f.startErr != nil {
		err := f.startErr
		f.gmu.Unlock()
		return "", "", err
	}
	f.specs = append(f.specs, spec)
	f.fkBranches++
	branch := spec.Branch
	if branch == "" {
		branch = fmt.Sprintf("agent/%s-%d", spec.Piece, f.fkBranches)
	}
	if f.placed == nil {
		f.placed = map[string][2]string{}
	}
	f.placed[spec.SessionID] = [2]string{"/wt/" + spec.SessionID, branch}
	crash, hook := f.crashAfterStart, f.onStart
	f.gmu.Unlock()
	f.set(spec.SessionID, SessionInfo{Exists: true, ChatID: "bchat-" + spec.SessionID})
	if hook != nil {
		hook("builder")
	}
	if crash {
		panic("the daemon died after creating the builder")
	}
	return "/wt/" + spec.SessionID, branch, nil
}

func (f *fakeAgents) IsAncestor(w store.Work, repo, sha string) (bool, error) {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	return !f.notAncestor[sha], nil
}

func (f *fakeAgents) SessionPlace(sessionID string) (string, string, bool) {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	p, ok := f.placed[sessionID]
	return p[0], p[1], ok
}

func (f *fakeAgents) MergePiece(w store.Work, p store.WorkPiece, message string) (MergeOutcome, error) {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	f.merges = append(f.merges, p.ID)
	f.mergedIn = append(f.mergedIn, p.Repo)
	if f.mergeErr != nil {
		return MergeOutcome{}, f.mergeErr
	}
	if q := f.mergeQueue[p.ID]; len(q) > 0 {
		f.mergeQueue[p.ID] = q[1:]
		return q[0], nil
	}
	return MergeOutcome{SHA: "sha-" + p.ID}, nil
}

func (f *fakeAgents) BranchSummary(w store.Work, repo, branch string) string {
	return "branch " + branch + ": 2 commits"
}

func (f *fakeAgents) Salvage(sessionID string) (string, error) {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	f.salvaged = append(f.salvaged, sessionID)
	return f.salvageNote, f.salvageErr
}

func (f *fakeAgents) OpenPR(w store.Work, req PRRequest) (PR, error) {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	f.prReqs = append(f.prReqs, req)
	if f.prErr != nil {
		return PR{}, f.prErr
	}
	pr, adopted := f.openPRs[req.Branch]
	if !adopted {
		f.prs = append(f.prs, req.Title)
		f.prBodies = append(f.prBodies, req.Body)
		pr = PR{URL: fmt.Sprintf("https://example.test/pull/%d", len(f.prs)), Number: len(f.prs), Title: req.Title, State: "OPEN"}
	}
	if len(req.Labels) > 0 {
		pr.LabelError = f.labelErr
	}
	return pr, nil
}

func (f *fakeAgents) RemoveIntegration(w store.Work, repo string) error {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	f.removed++
	f.removedIn = append(f.removedIn, repo)
	return nil
}

func (f *fakeAgents) DropIntegration(w store.Work, repo string) error {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	f.droppedIn = append(f.droppedIn, repo)
	return nil
}

func (f *fakeAgents) PieceCosts(w store.Work) map[string]int64 {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	return f.costs
}

func (f *fakeAgents) startedPieces() []string {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	var out []string
	for _, s := range f.specs {
		out = append(out, s.Piece)
	}
	return out
}

func (f *fakeAgents) specFor(piece string) (BuilderSpec, bool) {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	for i := len(f.specs) - 1; i >= 0; i-- {
		if f.specs[i].Piece == piece {
			return f.specs[i], true
		}
	}
	return BuilderSpec{}, false
}

// testAvail is every model installed and none limited, but the ones listed.
type testAvail struct{ limited map[string]bool }

func (testAvail) Tool(string) string          { return "claude" }
func (testAvail) Installed(string) bool       { return true }
func (a testAvail) RateLimited(m string) bool { return a.limited[m] }
func newTestEnv(budget factory.Budget, limited ...string) RoutingEnv {
	lim := map[string]bool{}
	for _, m := range limited {
		lim[m] = true
	}
	return RoutingEnv{Config: factory.DefaultConfig(), Avail: testAvail{lim}, Prices: factory.CatalogPrices{}, Budget: budget}
}

// testPick is the builder and effort the routing rubric of these tests chooses for a piece of a grade
// (a routing script's choice, stored on the piece like a submitted plan's): haiku for the easy
// grades, sonnet for the middle ones and opus for the hardest.
func testPick(grade int) *factory.ScriptRoute {
	picks := map[int][2]string{1: {"haiku", "low"}, 2: {"haiku", "medium"}, 3: {"sonnet", "medium"}, 4: {"sonnet", "high"}, 5: {"opus", "high"}}
	m := picks[grade]
	return &factory.ScriptRoute{Builder: m[0], BuilderEffort: m[1], BuilderScript: "test-pick"}
}

// pieceSpec describes one piece of a test graph.
type pieceSpec struct {
	id    string
	grade int
	deps  []string
}

// graphWork installs a handed-off plan with a graph for the fixture's work item w1: the pieces are
// planned, the work is ready, and routing is available.
func (f *orchFixture) graphWork(t *testing.T, pieces ...pieceSpec) {
	t.Helper()
	f.graphWorkIn(t, nil, pieces...)
}

// graphWorkIn is graphWork with the project each piece changes, by piece id (none: the primary one).
func (f *orchFixture) graphWorkIn(t *testing.T, repoOf map[string]string, pieces ...pieceSpec) {
	t.Helper()
	f.readyWork(t)
	var g factory.Graph
	var rows []store.WorkPiece
	for _, p := range pieces {
		g.Pieces = append(g.Pieces, factory.Piece{ID: p.id, Title: "Piece " + p.id, Kind: factory.KindBackend, ScriptRoute: testPick(p.grade), Scope: []string{"pkg/" + p.id + "/**"},
			Acceptance: []string{"tests for " + p.id + " pass"}, DependsOn: p.deps, Risk: factory.RiskLow, EstContext: factory.ContextMedium, Repo: repoOf[p.id]})
		piece, grade := g.Pieces[len(g.Pieces)-1], factory.Grade{Final: p.grade}
		gr, _ := json.Marshal(grade)
		env := newTestEnv(factory.Budget{})
		as := factory.RouteChosen(factory.RequestOf(piece, p.grade), factory.PreferenceOf(piece), f.svc.PieceEstimator(piece, grade, env), env.Avail, env.Budget)
		rows = append(rows, store.WorkPiece{ID: p.id, Repo: repoOf[p.id], Kind: "backend", Grade: p.grade, Tier: p.grade, Model: "x", Status: store.PieceStatusPlanned, EstLowMicros: as.EstLowMicros, EstHighMicros: as.EstHighMicros, GradeJSON: string(gr)})
	}
	raw, _ := json.Marshal(g)
	if err := f.st.SaveGraph(store.WorkGraph{WorkID: "w1", Version: 1, GraphJSON: string(raw), PlanGrade: 3}, rows); err != nil {
		t.Fatal(err)
	}
	f.setEnv(newTestEnv(factory.Budget{}))
}

func (f *orchFixture) setEnv(env RoutingEnv) {
	f.svc.Routing = func(store.Work) RoutingEnv { return env }
}

func (f *orchFixture) piece(t *testing.T, id string) store.WorkPiece {
	t.Helper()
	p, ok, err := f.st.GetPiece("w1", 1, id)
	if err != nil || !ok {
		t.Fatalf("piece %s: %v %v", id, ok, err)
	}
	return p
}

func (f *orchFixture) statuses(t *testing.T) map[string]string {
	t.Helper()
	rows, _ := f.st.Pieces("w1", 1)
	out := map[string]string{}
	for _, r := range rows {
		out[r.ID] = r.Status
	}
	return out
}

func (f *orchFixture) builder(t *testing.T, pieceID, tool string, args map[string]any) any {
	t.Helper()
	out, err := f.svc.CallSession("w1", RoleWorker, f.piece(t, pieceID).SessionID, tool, args, "")
	if err != nil {
		t.Fatalf("%s as the builder of %s: %v", tool, pieceID, err)
	}
	return out
}

func (f *orchFixture) manager(t *testing.T, tool string, args map[string]any) any {
	t.Helper()
	out, err := f.svc.CallSession("w1", RoleManager, "m1", tool, args, "")
	if err != nil {
		t.Fatalf("%s as the manager: %v", tool, err)
	}
	return out
}

// finishPiece takes a started piece through report_done and accept_piece, then reconciles so the
// daemon merges it.
func (f *orchFixture) finishPiece(t *testing.T, id string) {
	t.Helper()
	f.builder(t, id, "report_done", map[string]any{"summary": "built " + id, "verification": "go test"})
	f.review(t, id, true)
	f.manager(t, "accept_piece", map[string]any{"piece": id, "note": "ok"})
	f.orch.Reconcile("w1")
}

func TestScheduledPiecesRunInParallelAndADependentWaitsForBoth(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil}, pieceSpec{"b", 3, nil}, pieceSpec{"c", 3, []string{"a", "b"}})
	f.orch.Reconcile("w1")
	if got := f.agents.startedPieces(); strings.Join(got, ",") != "b,a" {
		t.Fatalf("the two independent pieces start together, the harder first: %v", got)
	}
	sa, _ := f.agents.specFor("a")
	sb, _ := f.agents.specFor("b")
	if sa.Model != "haiku" || sb.Model != "sonnet" || sa.Effort != "low" || sb.Effort != "medium" {
		t.Fatalf("each piece is routed on its own: %+v %+v", sa, sb)
	}
	w, _ := f.st.GetWork("w1")
	if w.Phase != PhaseImplementing || !strings.HasPrefix(w.IntegrationBranch, "agent/") || w.IntegrationWorktree == "" || sa.Base != w.IntegrationBranch {
		t.Fatalf("%+v", w)
	}
	if st := f.statuses(t); st["a"] != "building" || st["b"] != "building" || st["c"] != "planned" {
		t.Fatalf("%v", st)
	}
	f.finishPiece(t, "a")
	if st := f.statuses(t); st["a"] != "merged" || st["c"] != "planned" {
		t.Fatalf("c waits for b: %v", st)
	}
	if len(f.agents.startedPieces()) != 2 {
		t.Fatal("c must not start before both are merged")
	}
	f.finishPiece(t, "b")
	if got := f.agents.startedPieces(); len(got) != 3 || got[2] != "c" {
		t.Fatalf("c starts once both are merged: %v", got)
	}
	// c's builder was told what its dependencies reported, and was cut from the integration branch.
	sc, _ := f.agents.specFor("c")
	if sc.Base != w.IntegrationBranch || sc.Branch != "" || sc.Model != "sonnet" {
		t.Fatalf("%+v", sc)
	}
	for _, p := range f.entriesOfKind(KindPieceStarted) {
		if p.Data["session"] == nil || p.Data["piece"] == nil {
			t.Fatalf("%+v", p)
		}
	}
	f.finishPiece(t, "c")
	w, _ = f.st.GetWork("w1")
	if w.Phase != PhaseVerifying {
		t.Fatalf("every piece merged: the integrated result is verified next, phase %s", w.Phase)
	}
	f.orch.Reconcile("w1")
	f.reviewWhole(t, true)
	f.manager(t, "complete_work", map[string]any{"type": "feature", "report": "All good."})
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	if len(f.agents.prs) != 1 {
		t.Fatalf("exactly one pull request: %v", f.agents.prs)
	}
	for _, want := range []string{"## Objective", "Piece a", "haiku/low", "Acceptance checklist", "All good."} {
		if !strings.Contains(f.agents.prBodies[0], want) {
			t.Errorf("PR body lacks %q:\n%s", want, f.agents.prBodies[0])
		}
	}
	w, _ = f.st.GetWork("w1")
	ds := f.svc.Deliverables("w1")
	if w.Closed || w.Phase != PhasePROpen || len(ds) != 1 || ds[0].Kind != "pr" || ds[0].Number != 1 || f.agents.removed != 1 {
		t.Fatalf("%+v %+v removed=%d", w, ds, f.agents.removed)
	}
	for _, k := range []string{KindPieceStarted, KindPieceDone, KindPieceMerged} {
		if n := len(f.entriesOfKind(k)); n != 3 {
			t.Errorf("%d %s entries, want 3", n, k)
		}
	}
	// A merged piece's builder session was closed.
	if len(f.agents.closed) < 3 {
		t.Fatalf("builders closed: %v", f.agents.closed)
	}
}

func TestMaxBuildersLimitsParallelBuilders(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil}, pieceSpec{"b", 1, nil}, pieceSpec{"c", 1, nil}, pieceSpec{"d", 1, nil})
	f.orch.o.MaxBuilders = func() int { return 2 }
	for i := 0; i < 3; i++ {
		f.orch.Reconcile("w1")
	}
	if got := f.agents.startedPieces(); len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("%v", got)
	}
	f.finishPiece(t, "a")
	if got := f.agents.startedPieces(); len(got) != 3 || got[2] != "c" {
		t.Fatalf("a freed slot starts the next piece: %v", got)
	}
}

func TestEachPieceStartsOnceUnderConcurrentReconciles(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil}, pieceSpec{"b", 2, nil}, pieceSpec{"c", 3, nil})
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); f.orch.Reconcile("w1") }()
	}
	wg.Wait()
	f.orch.Reconcile("w1")
	if got := f.agents.startedPieces(); len(got) != 3 {
		t.Fatalf("%v", got)
	}
	// Claiming a piece twice has one winner.
	_, claimed, _ := f.svc.ClaimPiece("w1", "a", factory.Assignment{Model: "haiku"}, "other")
	if claimed {
		t.Fatal("a building piece cannot be claimed")
	}
}

func TestBuilderToolsAreBoundToTheirPiece(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil}, pieceSpec{"b", 1, nil})
	f.orch.Reconcile("w1")
	plan := f.builder(t, "a", "get_plan", nil).(map[string]any)
	pc := plan["piece"].(map[string]any)
	if pc["id"] != "a" || pc["acceptance"] == nil || plan["body"] == nil {
		t.Fatalf("%+v", plan)
	}
	// A builder cannot name another piece, however it tries.
	out, err := f.svc.CallSession("w1", RoleWorker, f.piece(t, "a").SessionID, "report_done", map[string]any{"summary": "x", "__piece": "b"}, "")
	if err != nil {
		t.Fatal(err)
	}
	_ = out
	if st := f.statuses(t); st["a"] != "reviewing" || st["b"] != "building" {
		t.Fatalf("%v", st)
	}
	// A consult is tagged with its piece.
	f.svc.ConsultWait = 1
	f.builder(t, "b", "consult_manager", map[string]any{"kind": "ambiguity", "question": "which one?"})
	cs := f.entriesOfKind(KindConsult)
	if len(cs) != 1 || cs[0].Data["piece"] != "b" {
		t.Fatalf("%+v", cs)
	}
	// Unknown sessions have no tools in a graph work item.
	if _, err := f.svc.CallSession("w1", RoleWorker, "ghost", "get_plan", nil, ""); err == nil {
		t.Fatal("a session without a piece must be refused")
	}
	// The planner must say which piece it instructs.
	if _, err := f.svc.Call("w1", RoleManager, "instruct_worker", map[string]any{"message": "do more"}, ""); err == nil || !strings.Contains(err.Error(), "piece is required") {
		t.Fatalf("%v", err)
	}
}

func TestMessagesGoOnlyToTheirPiecesBuilder(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil}, pieceSpec{"b", 1, nil})
	f.orch.Reconcile("w1")
	f.manager(t, "instruct_worker", map[string]any{"piece": "a", "message": "use the cache"})
	f.orch.Reconcile("w1")
	sa, sb := f.piece(t, "a").SessionID, f.piece(t, "b").SessionID
	var toA, toB int
	for _, s := range f.agents.sends {
		if s.session == sa && strings.Contains(s.text, "use the cache") {
			toA++
		}
		if s.session == sb && strings.Contains(s.text, "use the cache") {
			toB++
		}
	}
	if toA != 1 || toB != 0 {
		t.Fatalf("a=%d b=%d", toA, toB)
	}
}

// Routing rubrics choose a builder once, so a piece that was sent back too often is not moved to
// another builder by code: it fails with a reason and the owner decides.
func TestRejectedTwiceFailsThePieceForTheOwnerToDecide(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 3, nil})
	f.orch.o.ReviewRounds = func() int { return 2 }
	f.orch.Reconcile("w1")
	old := f.piece(t, "a")
	if old.Model != "sonnet" || old.Effort != "medium" {
		t.Fatalf("%+v", old)
	}
	for i := 0; i < 2; i++ {
		f.builder(t, "a", "report_done", map[string]any{"summary": "done?"})
		f.review(t, "a", false)
		f.manager(t, "instruct_worker", map[string]any{"piece": "a", "message": fmt.Sprintf("not yet, round %d", i)})
	}
	f.orch.Reconcile("w1")
	p := f.piece(t, "a")
	if p.Status != "failed" || p.Escalations != 0 || !strings.Contains(p.FailReason, "you decide") || !strings.Contains(p.FailReason, "2 times") {
		t.Fatalf("%+v", p)
	}
	if es := f.entriesOfKind(KindPieceEscalated); len(es) != 0 {
		t.Fatalf("nothing was escalated: %+v", es)
	}
	items, _ := f.st.OwnerItems("w1")
	found := false
	for _, it := range items {
		found = found || (it.Data["kind"] == "piece_failed" && it.Data["piece"] == "a")
	}
	if !found || len(f.entriesOfKind(KindPieceFailed)) != 1 {
		t.Fatalf("a decision for the owner: %+v", items)
	}
	n := len(f.agents.startedPieces())
	f.orch.Reconcile("w1")
	if len(f.agents.startedPieces()) != n {
		t.Fatal("a failed piece is not restarted")
	}
	// The owner chooses a stronger builder, and the piece runs again on it from a fresh start.
	if _, err := f.svc.RoutePiece("w1", "a", "opus", "high"); err != nil {
		t.Fatal(err)
	}
	f.orch.Reconcile("w1")
	p = f.piece(t, "a")
	if p.Status != "building" || p.Model != "opus" || p.Effort != "high" || !p.Overridden {
		t.Fatalf("%+v", p)
	}
	if items, _ = f.st.OwnerItems("w1"); len(items) != 0 {
		t.Fatalf("choosing a builder withdraws the decision: %+v", items)
	}
}

func TestARetriedPieceIsRoutedAgainFromTheRubrics(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 2, nil})
	f.orch.o.ReviewRounds = func() int { return 1 }
	f.orch.Reconcile("w1")
	f.sendBack(t, "a", 0)
	f.orch.Reconcile("w1")
	if p := f.piece(t, "a"); p.Status != "failed" {
		t.Fatalf("%+v", p)
	}
	if _, err := f.svc.RetryPiece("w1", "a"); err != nil {
		t.Fatal(err)
	}
	f.orch.Reconcile("w1")
	if p := f.piece(t, "a"); p.Status != "building" || p.Escalations != 0 || p.Model != "haiku" || p.Effort != "medium" {
		t.Fatalf("%+v", p)
	}
}

func TestTooManyConsultsFailThePiece(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 3, nil})
	f.orch.o.ConsultLimit = func() int { return 2 }
	f.svc.ConsultWait = 1
	f.orch.Reconcile("w1")
	for i := 0; i < 3; i++ {
		f.builder(t, "a", "consult_manager", map[string]any{"kind": "ambiguity", "question": fmt.Sprintf("q%d", i)})
	}
	f.orch.Reconcile("w1")
	if p := f.piece(t, "a"); p.Status != "failed" || !strings.Contains(p.FailReason, "consult") {
		t.Fatalf("%+v", p)
	}
}

func TestBuilderExitingRepeatedlyFailsThePiece(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 3, nil})
	f.orch.Reconcile("w1")
	sid := f.piece(t, "a").SessionID
	f.agents.set(sid, SessionInfo{Exited: true, Exists: true, ChatID: "dead"})
	f.agents.onResume = func(a *fakeAgents, id string) { a.set(id, SessionInfo{Exists: true, Exited: true, ChatID: "dead2"}) }
	for i := 0; i < 12 && f.piece(t, "a").Status != "failed"; i++ {
		f.orch.Reconcile("w1")
		if cur := f.piece(t, "a").SessionID; cur == sid { // every relaunch dies again
			f.agents.set(sid, SessionInfo{Exists: true, Exited: true, ChatID: fmt.Sprintf("dead-%d", i)})
		}
	}
	if p := f.piece(t, "a"); p.Status != "failed" || !strings.Contains(p.FailReason, "session") {
		t.Fatalf("%+v", p)
	}
}

func TestMergeConflictInstructsTheBuilderThenRetriesThenAsksTheOwner(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil})
	f.agents.mergeQueue = map[string][]MergeOutcome{"a": {{Conflict: true, Files: []string{"x.go"}}, {SHA: "sha-resolved"}}}
	f.orch.Reconcile("w1")
	sid := f.piece(t, "a").SessionID
	f.finishPiece(t, "a")
	p := f.piece(t, "a")
	if p.Status != "building" || !p.Accepted || p.MergeAttempts != 1 {
		t.Fatalf("a conflict sends the accepted piece back to its builder: %+v", p)
	}
	if cs := f.entriesOfKind(KindMergeConflict); len(cs) != 1 || fmt.Sprint(cs[0].Data["files"]) != "[x.go]" {
		t.Fatalf("%+v", cs)
	}
	f.orch.Reconcile("w1")
	var told bool
	for _, s := range f.agents.sendsTo(sid) {
		told = told || (strings.Contains(s.text, "conflicts in: x.go") && strings.Contains(s.text, "git merge "))
	}
	if !told {
		t.Fatalf("the builder is told to merge the integration branch and resolve: %+v", f.agents.sendsTo(sid))
	}
	// It resolves and reports done again: the daemon retries the merge without asking the planner.
	f.builder(t, "a", "report_done", map[string]any{"summary": "resolved"})
	f.orch.Reconcile("w1")
	if p = f.piece(t, "a"); p.Status != "merged" || p.MergedSHA != "sha-resolved" {
		t.Fatalf("%+v", p)
	}
}

func TestSecondConflictBlocksThePieceAndRaisesADecision(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil})
	f.agents.mergeQueue = map[string][]MergeOutcome{"a": {{Conflict: true, Files: []string{"x.go"}}, {Conflict: true, Files: []string{"x.go", "y.go"}}}}
	f.orch.Reconcile("w1")
	f.finishPiece(t, "a")
	f.builder(t, "a", "report_done", map[string]any{"summary": "resolved?"})
	f.orch.Reconcile("w1")
	p := f.piece(t, "a")
	if p.Status != "blocked" || p.MergeAttempts != 2 {
		t.Fatalf("%+v", p)
	}
	items, _ := f.st.OwnerItems("w1")
	if len(items) != 1 || items[0].Data["kind"] != "merge_conflict" || items[0].Data["piece"] != "a" {
		t.Fatalf("%+v", items)
	}
	n := len(f.agents.merges)
	f.orch.Reconcile("w1")
	if len(f.agents.merges) != n {
		t.Fatal("no more merge attempts until the owner decides")
	}
}

func TestMergeAlreadyPresentAfterARestartIsMergedOnce(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil}, pieceSpec{"b", 1, []string{"a"}})
	f.orch.Reconcile("w1")
	f.builder(t, "a", "report_done", map[string]any{"summary": "x"})
	f.review(t, "a", true)
	f.manager(t, "accept_piece", map[string]any{"piece": "a"})
	// The daemon died after the merge commit but before recording it: git already has it.
	f.agents.mergeQueue = map[string][]MergeOutcome{"a": {{SHA: "sha-existing", Already: true}}}
	f.newOrchestrator()
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	if p := f.piece(t, "a"); p.Status != "merged" || p.MergedSHA != "sha-existing" {
		t.Fatalf("%+v", p)
	}
	if n := len(f.entriesOfKind(KindPieceMerged)); n != 1 {
		t.Fatalf("%d merge entries", n)
	}
}

func TestRestartMidBuildResumesWithoutStartingPiecesTwice(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil}, pieceSpec{"b", 3, nil})
	f.orch.Reconcile("w1")
	for _, s := range f.agents.sends {
		f.agents.ack(s.id)
	}
	started := len(f.agents.startedPieces())
	before := len(f.agents.sends)
	f.newOrchestrator() // a daemon restart: memory gone, the database and the sessions stay
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	if got := len(f.agents.startedPieces()); got != started {
		t.Fatalf("started %d, then %d", started, got)
	}
	var resumed int
	for _, s := range f.agents.sends[before:] {
		if strings.Contains(s.text, "daemon restarted") && strings.Contains(s.text, "builder of piece") {
			resumed++
		}
	}
	if resumed != 2 {
		t.Fatalf("each live builder is told once: %d", resumed)
	}
}

func TestBuilderLostAfterRestartIsRelaunchedFreshFromItsPiece(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil})
	f.orch.Reconcile("w1")
	sid := f.piece(t, "a").SessionID
	f.newOrchestrator()
	f.agents.set(sid, SessionInfo{Exists: true, Exited: true, ChatID: "dead"})
	f.agents.resumeErr = errors.New("cannot resume")
	for i := 0; i < 4 && len(f.agents.restarts) == 0; i++ {
		f.orch.Reconcile("w1")
	}
	if len(f.agents.restarts) != 1 || !strings.Contains(f.agents.restarts[0], "taking over piece \"a\"") || len(f.agents.startedPieces()) != 1 {
		t.Fatalf("restarts %v started %v", f.agents.restarts, f.agents.startedPieces())
	}
}

func TestPieceThatCannotBeRoutedBlocksWithADecisionAndStartsNothing(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 3, nil}, pieceSpec{"b", 1, nil})
	f.setEnv(newTestEnv(factory.Budget{Limited: true, RemainingMicros: 1}))
	f.orch.Reconcile("w1")
	if len(f.agents.startedPieces()) != 0 {
		t.Fatalf("no builder starts for a piece nothing can take: %v", f.agents.startedPieces())
	}
	f.orch.Reconcile("w1")
	st := f.statuses(t)
	blocked := 0
	for _, s := range st {
		if s == "blocked" {
			blocked++
		}
	}
	items, _ := f.st.OwnerItems("w1")
	if blocked == 0 || len(items) == 0 || items[0].Data["kind"] != "piece_blocked" {
		t.Fatalf("%v %+v", st, items)
	}
	// Not silently skipped, and not retried in a loop.
	f.orch.Reconcile("w1")
	if items2, _ := f.st.OwnerItems("w1"); len(items2) != len(items) {
		t.Fatalf("one decision per blocked piece: %d then %d", len(items), len(items2))
	}
}

// The chosen builder is final: when its model is rate limited at the moment the piece starts, the
// piece is blocked and the owner decides; nothing else is tried.
func TestLivePathBlocksWhenTheChosenModelIsRateLimited(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 2, nil})
	f.setEnv(newTestEnv(factory.Budget{}, "haiku"))
	f.orch.Reconcile("w1")
	p := f.piece(t, "a")
	if p.Status != "blocked" || !strings.Contains(p.BlockedReason, "rate limited") || !strings.Contains(p.BlockedReason, "you decide") {
		t.Fatalf("at the moment it starts, routing sees haiku limited: %+v", p)
	}
	if got := f.agents.startedPieces(); len(got) != 0 {
		t.Fatalf("nothing started: %v", got)
	}
}

func TestRunningPiecesReserveTheBudgetForThoseAfterThem(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 2, nil}, pieceSpec{"b", 2, nil})
	rows, _ := f.st.Pieces("w1", 1)
	lo := rows[0].EstLowMicros
	// Room for one piece's low estimate and a bit: the second must wait for the first to finish.
	f.setEnv(newTestEnv(factory.Budget{Limited: true, RemainingMicros: lo * 3 / 2}))
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	if got := f.agents.startedPieces(); len(got) != 1 {
		t.Fatalf("%v", got)
	}
	if f.statuses(t)["b"] != "ready" {
		t.Fatalf("%v", f.statuses(t))
	}
}

func TestPausedWorkSchedulesNothingAndInterruptsBuilders(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil}, pieceSpec{"b", 1, []string{"a"}})
	f.orch.Reconcile("w1")
	f.builder(t, "a", "report_done", map[string]any{"summary": "x"})
	f.review(t, "a", true)
	if _, err := f.svc.SetPaused("w1", true); err != nil {
		t.Fatal(err)
	}
	f.manager(t, "accept_piece", map[string]any{"piece": "a"})
	f.orch.Reconcile("w1")
	if st := f.statuses(t); st["a"] != "verifying" || st["b"] != "planned" {
		t.Fatalf("paused: nothing is merged or scheduled: %v", st)
	}
	f.capDefault = 1
	f.agents.cost = CostReading{Micros: 10, Priced: true}
	if _, err := f.svc.SetPaused("w1", false); err != nil {
		t.Fatal(err)
	}
	f.orch.Reconcile("w1") // the cost cap pauses the work and interrupts every builder
	if len(f.agents.interrupted) == 0 {
		t.Fatal("builders are interrupted when the work is paused by a guard")
	}
}

func TestSkippedPieceUnblocksItsDependents(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil}, pieceSpec{"b", 1, []string{"a"}})
	f.orch.Reconcile("w1")
	if _, err := f.svc.SkipPiece("w1", "a", false); err == nil {
		t.Fatal("skipping needs confirm")
	}
	if _, err := f.svc.SkipPiece("w1", "a", true); err != nil {
		t.Fatal(err)
	}
	f.orch.Reconcile("w1")
	if st := f.statuses(t); st["a"] != "skipped" || st["b"] != "building" {
		t.Fatalf("%v", st)
	}
	if len(f.agents.closed) != 1 || len(f.agents.salvaged) != 1 {
		t.Fatalf("the dropped piece's builder is closed: %v", f.agents.closed)
	}
}

func TestPRFailureRaisesADecisionKeepsTheWorkAndRetryOpensIt(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil})
	f.orch.Reconcile("w1")
	f.finishPiece(t, "a")
	f.manager(t, "complete_work", map[string]any{"type": "feature", "report": "done"})
	f.agents.prErr = errors.New("gh: not logged in")
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	w, _ := f.st.GetWork("w1")
	items, _ := f.st.OwnerItems("w1")
	if w.Closed || len(items) != 1 || items[0].Data["kind"] != "pr_failed" || len(f.svc.Deliverables("w1")) != 0 || w.IntegrationBranch == "" {
		t.Fatalf("%+v %+v", w, items)
	}
	if f.agents.removed != 0 {
		t.Fatal("the integration worktree stays until the pull request is open")
	}
	f.agents.prErr = nil
	if _, err := f.svc.RetryPR("w1"); err != nil {
		t.Fatal(err)
	}
	f.orch.Reconcile("w1")
	w, _ = f.st.GetWork("w1")
	if w.Closed || w.Phase != PhasePROpen || len(f.agents.prs) != 1 || len(f.svc.Deliverables("w1")) != 1 {
		t.Fatalf("%+v %v", w, f.agents.prs)
	}
	if _, err := f.svc.RetryPR("w1"); err == nil {
		t.Fatal("nothing to retry once it is open")
	}
}

func TestCompleteWorkNeedsEveryPieceMerged(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil}, pieceSpec{"b", 1, nil})
	f.orch.Reconcile("w1")
	f.finishPiece(t, "a")
	if _, err := f.svc.Call("w1", RoleManager, "complete_work", map[string]any{"type": "feature", "report": "r"}, ""); err == nil || !strings.Contains(err.Error(), "b (building)") {
		t.Fatalf("%v", err)
	}
}

func TestWorkWithoutAGraphKeepsTheSingleWorkerFlow(t *testing.T) {
	f := newOrch(t)
	sid := f.startedWork(t)
	w, _ := f.st.GetWork("w1")
	if w.IntegrationBranch != "" || len(f.agents.startedPieces()) != 0 || len(f.agents.started) != 1 || f.agents.started[0] != sid {
		t.Fatalf("%+v", w)
	}
}

func TestAcceptPieceIsIdempotentAndNeedsAVerifyingPiece(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil})
	f.orch.Reconcile("w1")
	if _, err := f.svc.Call("w1", RoleManager, "accept_piece", map[string]any{"piece": "a"}, ""); err == nil {
		t.Fatal("a piece that is still being built cannot be accepted")
	}
	f.builder(t, "a", "report_done", map[string]any{"summary": "x"})
	f.review(t, "a", true)
	f.manager(t, "accept_piece", map[string]any{"piece": "a"})
	out := f.manager(t, "accept_piece", map[string]any{"piece": "a"}).(map[string]any)
	if out["status"] != "accepted" {
		t.Fatalf("%+v", out)
	}
	if _, err := f.svc.Call("w1", RoleManager, "accept_piece", map[string]any{"piece": "nope"}, ""); err == nil {
		t.Fatal("unknown piece")
	}
}

// A builder that was created but never recorded (the daemon died in between) is repaired: its piece
// gets the branch and worktree its session holds, so it can be reviewed and merged.
func TestBuilderCreatedButNotRecordedIsRepaired(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil})
	f.agents.crashAfterStart = true
	f.orch.Reconcile("w1") // panics inside StartBuilder; the reconcile recovers
	sid := f.piece(t, "a").SessionID
	if sid == "" || f.piece(t, "a").Branch != "" {
		t.Fatalf("setup: the piece is claimed but not recorded: %+v", f.piece(t, "a"))
	}
	f.agents.crashAfterStart = false
	f.newOrchestrator()
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	p := f.piece(t, "a")
	wt, br, _ := f.agents.SessionPlace(sid)
	if p.Branch != br || p.Worktree != wt || p.Branch == "" {
		t.Fatalf("the piece was not repaired: %+v want %s %s", p, wt, br)
	}
	if _, ok, _ := f.st.EntryByIdem("piecestarted:" + sid); !ok {
		t.Fatal("the builder's piece_started entry is missing")
	}
	if got := len(f.agents.startedPieces()); got != 1 {
		t.Fatalf("the builder was started %d times", got)
	}
}
