//go:build integration

package daemon

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/chat"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/work"
)

// buildersHarness is a work harness whose repository has a bare origin, with a stub gh on the PATH
// (no network, no real GitHub) and a git identity for the commits the daemon makes itself.
type buildersHarness struct {
	*workHarness
	origin string
	ghLog  string
}

func newBuildersHarness(t *testing.T) *buildersHarness {
	t.Helper()
	for k, v := range map[string]string{"GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@x", "GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@x"} {
		t.Setenv(k, v)
	}
	w := newWorkHarness(t)
	bin := filepath.Join(w.home, "bin")
	ghLog := filepath.Join(w.home, "gh.log")
	script := "#!/bin/sh\necho \"$@\" >> '" + ghLog + "'\n" +
		"case \"$1 $2\" in\n" +
		"\"pr create\") echo https://github.com/o/r/pull/7;;\n" +
		"\"pr view\") echo '{\"number\":7,\"url\":\"https://github.com/o/r/pull/7\",\"state\":\"OPEN\",\"title\":\"T\",\"baseRefName\":\"main\",\"headRefName\":\"x\"}';;\n" +
		"esac\n"
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	origin := filepath.Join(filepath.Dir(w.repo), "origin.git")
	for _, c := range []struct {
		dir  string
		args []string
	}{{"", []string{"init", "-q", "--bare", "-b", "main", origin}}, {w.repo, []string{"remote", "add", "origin", origin}}, {w.repo, []string{"push", "-q", "-u", "origin", "main"}}} {
		cmd := exec.Command("git", c.args...)
		cmd.Dir = c.dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", c.args, out)
		}
	}
	w.want(200, "POST", "/v1/repos", RepoAddRequest{Path: w.repo}, nil)
	return &buildersHarness{workHarness: w, origin: origin, ghLog: ghLog}
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s: %s", args, dir, out)
	}
	return strings.TrimSpace(string(out))
}

// builderLaunches are the logged launches of builder sessions (told apart by their prompt).
func (w *workHarness) builderLaunches() []string {
	var out []string
	for _, l := range w.roLaunches() {
		if strings.Contains(l, "You are the builder of ONE piece") {
			out = append(out, l)
		}
	}
	return out
}

func (w *workHarness) pieceView(id, piece string) work.PieceView {
	w.t.Helper()
	d := w.detail(id)
	if d.Graph != nil {
		for _, p := range d.Graph.Pieces {
			if p.ID == piece {
				return p
			}
		}
	}
	w.t.Fatalf("no piece %s: %+v", piece, d.Graph)
	return work.PieceView{}
}

func (w *workHarness) waitPiece(id, piece, status string) work.PieceView {
	w.t.Helper()
	var p work.PieceView
	w.pump("piece "+piece+" is "+status, func() bool {
		d := w.detail(id)
		if d.Graph == nil {
			return false
		}
		for _, x := range d.Graph.Pieces {
			if x.ID == piece {
				p = x
			}
		}
		return p.Status == status && (status != "building" || p.Worktree != "")
	})
	return p
}

// reviewerLaunches are the logged launches of reviewer sessions (told apart by their prompt).
func (w *workHarness) reviewerLaunches() []string {
	var out []string
	for _, l := range w.roLaunches() {
		if strings.Contains(l, "independent REVIEWER") {
			out = append(out, l)
		}
	}
	return out
}

// waitReviewerLaunch waits until the fake agent has logged a reviewer launch: the session is recorded
// before the process has written its argv.
func (w *workHarness) waitReviewerLaunch() []string {
	w.t.Helper()
	var rl []string
	w.pump("a reviewer launch is logged", func() bool {
		rl = w.reviewerLaunches()
		return len(rl) > 0
	})
	return rl
}

// waitReviewer waits until the piece is under review and its reviewer session exists.
func (w *workHarness) waitReviewer(id, piece string) work.PieceView {
	w.t.Helper()
	var p work.PieceView
	w.pump("piece "+piece+" has a reviewer", func() bool {
		p = w.pieceView(id, piece)
		if p.Status != "reviewing" || p.ReviewerSession == "" {
			return false
		}
		rec, err := w.srv.store.GetSession(p.ReviewerSession)
		return err == nil && rec.Worktree != ""
	})
	return p
}

// reviewPiece has the piece's reviewer submit a review through its tools, as the work MCP server would.
func (w *workHarness) reviewPiece(id, piece string, approve bool) {
	w.t.Helper()
	p := w.waitReviewer(id, piece)
	plan := w.mustTool(p.ReviewerSession, "get_plan", nil, "")
	w.submitReviewWith(p.ReviewerSession, plan["review"].(map[string]any)["items"].([]any), approve)
	w.waitPiece(id, piece, "verifying")
}

func (w *workHarness) submitReviewWith(session string, raw []any, approve bool) {
	w.t.Helper()
	var items []any
	failed := false
	for _, r := range raw {
		it := r.(map[string]any)
		res := "pass"
		if !approve && !failed && it["required"] == true {
			res, failed = "fail", true
		}
		items = append(items, map[string]any{"id": it["id"], "result": res, "evidence": "ran the tests in the checkout"})
	}
	findings := []any{}
	if !approve {
		findings = append(findings, map[string]any{"severity": "major", "what": "the criterion does not hold"})
	}
	w.mustTool(session, "submit_review", map[string]any{"items": items, "findings": findings, "summary": "reviewed"}, "")
}

// commitBuilder writes a file in the piece's worktree and commits it, as the builder would.
func (w *workHarness) commitBuilder(t *testing.T, p work.PieceView, name, text string) {
	t.Helper()
	path := filepath.Join(p.Worktree, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	gitOut(t, p.Worktree, "add", "-A")
	gitOut(t, p.Worktree, "commit", "-q", "-m", "work on "+p.ID)
}

// buildersGraph hands a three-piece graph off: a and b are independent (and graded differently),
// c depends on both.
func (w *workHarness) buildersGraph() (id, mgr string) {
	w.t.Helper()
	id, mgr = w.plannedWork(1)
	w.mustTool(mgr, "submit_plan_graph", graphArg(w.t, testPiece("a", 1, "pkg/a/**"), testPiece("b", 3, "pkg/b/**"), testPiece("c", 3, "pkg/c/**", "a", "b")), "")
	w.mustTool(mgr, "submit_plan", nil, "")
	return id, mgr
}

func TestThreePieceGraphBuildsInParallelMergesAndOpensOnePR(t *testing.T) {
	w := newBuildersHarness(t)
	id, mgr := w.buildersGraph()
	w.pump("two builders start", func() bool { return len(w.builderLaunches()) >= 2 })
	a, b := w.waitPiece(id, "a", "building"), w.waitPiece(id, "b", "building")
	if a.Model != "haiku" || b.Model != "sonnet" || a.Session == b.Session || a.Branch == b.Branch || a.Worktree == b.Worktree {
		t.Fatalf("each piece has its own routed builder, branch and worktree: %+v %+v", a, b)
	}
	if c := w.pieceView(id, "c"); c.Status != "planned" {
		t.Fatalf("c waits for both: %+v", c)
	}
	var haiku, sonnet bool
	for _, l := range w.builderLaunches() {
		haiku = haiku || (strings.Contains(l, `Piece "a": Piece a`) && strings.Contains(l, "--model haiku"))
		sonnet = sonnet || (strings.Contains(l, `Piece "b": Piece b`) && strings.Contains(l, "--model sonnet"))
	}
	if !haiku || !sonnet {
		t.Fatalf("the launch argv carries each piece's routed model: haiku=%v sonnet=%v\n%v", haiku, sonnet, w.builderLaunches())
	}
	d := w.detail(id)
	if d.Work.Phase != "implementing" || d.Integration == nil || !strings.HasPrefix(d.Integration.Branch, "agent/") || d.Integration.Tip == "" {
		t.Fatalf("%+v %+v", d.Work, d.Integration)
	}
	integration := d.Integration.Branch
	// What each builder cost is attributed to its piece.
	for _, x := range []struct {
		sess  string
		micro int64
	}{{a.Session, 1500}, {b.Session, 2500}} {
		m := x.micro
		if err := w.srv.store.AddUsage(store.Usage{Tool: "claude", SessionID: x.sess, Model: "sonnet", CostMicros: &m, Classification: "estimated", At: time.Now(), DedupeKey: "k-" + x.sess}); err != nil {
			t.Fatal(err)
		}
	}

	w.commitBuilder(t, a, "pkg/a/a.txt", "a\n")
	w.mustTool(a.Session, "report_done", map[string]any{"summary": "built a", "verification": "ok"}, "")
	ra := w.waitReviewer(id, "a")
	// The reviewer is a read-only Claude chat session with the work server for its role, at the piece tip.
	rl := w.waitReviewerLaunch()
	if len(rl) != 1 || !strings.Contains(rl[0], "--model sonnet") || !strings.Contains(rl[0], "--disallowedTools Edit,Write,MultiEdit,NotebookEdit,AskUserQuestion") ||
		!strings.Contains(rl[0], "mcp__guild-work__*") || !strings.Contains(rl[0], `Piece "a": Piece a`) {
		t.Fatalf("one read-only reviewer launch: %v", rl)
	}
	rm := int64(500) // what the reviewer cost counts in the piece's cost
	if err := w.srv.store.AddUsage(store.Usage{Tool: "claude", SessionID: ra.ReviewerSession, Model: "sonnet", CostMicros: &rm, Classification: "estimated", At: time.Now(), DedupeKey: "k-rev-a"}); err != nil {
		t.Fatal(err)
	}
	rec, err := w.srv.store.GetSession(ra.ReviewerSession)
	if err != nil || rec.Role != "reviewer" || rec.Policy != "readonly" || rec.Branch != "" {
		t.Fatalf("%+v %v", rec, err)
	}
	if got, err := os.ReadFile(filepath.Join(rec.Worktree, "pkg/a/a.txt")); err != nil || string(got) != "a\n" {
		t.Fatalf("the reviewer's scratch checkout holds the piece branch tip: %q %v", got, err)
	}
	if code, _ := w.tool(ra.ReviewerSession, "report_done", map[string]any{"summary": "x"}, ""); code == 200 {
		t.Fatal("a reviewer has no builder tools")
	}
	if code, _ := w.tool(mgr, "accept_piece", map[string]any{"piece": "a"}, ""); code == 200 {
		t.Fatal("accept before the review")
	}
	w.reviewPiece(id, "a", true)
	if p := w.pieceView(id, "a"); p.Review == nil || p.Review.Verdict != "approved" || p.Review.Round != 1 || p.ReviewRound != 1 {
		t.Fatalf("%+v", p)
	}
	var rr WorkPieceReviewsReply
	w.want(200, "GET", "/v1/work/"+id+"/pieces/a/reviews", nil, &rr)
	if rr.Piece != "a" || len(rr.Reviews) != 1 || rr.Reviews[0].Verdict != "approved" || len(rr.Reviews[0].Items) == 0 || rr.Reviews[0].Reviewer != ra.ReviewerSession {
		t.Fatalf("%+v", rr)
	}
	w.want(404, "GET", "/v1/work/"+id+"/pieces/zzz/reviews", nil, nil)
	w.mustTool(mgr, "accept_piece", map[string]any{"piece": "a", "note": "fine"}, "")
	merged := w.waitPiece(id, "a", "merged")
	if merged.MergedSHA == "" {
		t.Fatalf("%+v", merged)
	}
	if c := w.pieceView(id, "c"); c.Status != "planned" || len(w.builderLaunches()) != 2 {
		t.Fatalf("c must not start until both are merged: %+v", c)
	}

	w.commitBuilder(t, b, "pkg/b/b.txt", "b\n")
	w.mustTool(b.Session, "report_done", map[string]any{"summary": "built b"}, "")
	w.reviewPiece(id, "b", true)
	w.mustTool(mgr, "accept_piece", map[string]any{"piece": "b"}, "")
	w.waitPiece(id, "b", "merged")
	c := w.waitPiece(id, "c", "building")
	waitFor(t, "c is launched", func() bool { return len(w.builderLaunches()) >= 3 })
	if len(w.builderLaunches()) != 3 {
		t.Fatalf("c starts once: %d launches", len(w.builderLaunches()))
	}
	// c's builder sees both dependencies already merged: its branch was cut from the integration tip.
	for _, f := range []string{"pkg/a/a.txt", "pkg/b/b.txt"} {
		if _, err := os.Stat(filepath.Join(c.Worktree, f)); err != nil {
			t.Fatalf("c's worktree lacks %s: %v", f, err)
		}
	}
	if plan := w.mustTool(c.Session, "get_plan", nil, ""); plan["piece"].(map[string]any)["id"] != "c" {
		t.Fatalf("%+v", plan)
	}

	w.commitBuilder(t, c, "pkg/c/c.txt", "c\n")
	w.mustTool(c.Session, "report_done", map[string]any{"summary": "built c"}, "")
	w.reviewPiece(id, "c", true)
	w.mustTool(mgr, "accept_piece", map[string]any{"piece": "c"}, "")
	w.pump("integration verification", func() bool { return w.detail(id).Work.Phase == "verifying" })
	// With three pieces the whole integrated change is reviewed too, and complete_work waits for it.
	w.pump("the whole-change reviewer", func() bool {
		wk, _ := w.srv.store.GetWork(id)
		if wk.IntegrationReviewer == "" {
			return false
		}
		rec, err := w.srv.store.GetSession(wk.IntegrationReviewer)
		return err == nil && rec.Worktree != ""
	})
	if code, _ := w.tool(mgr, "complete_work", map[string]any{"type": "feature", "report": "too early"}, ""); code == 200 {
		t.Fatal("complete_work before the whole-change review")
	}
	wk, _ := w.srv.store.GetWork(id)
	iplan := w.mustTool(wk.IntegrationReviewer, "get_plan", nil, "")
	w.submitReviewWith(wk.IntegrationReviewer, iplan["items"].([]any), true)
	d = w.detail(id)
	if d.PieceCounts.Merged != 3 {
		t.Fatalf("%+v", d.PieceCounts)
	}
	if got := w.pieceView(id, "a").CostMicros; got != 2000 {
		t.Fatalf("a's builder and reviewer cost %d", got)
	}
	if got := w.pieceView(id, "b").CostMicros; got != 2500 {
		t.Fatalf("b's builder cost %d", got)
	}
	// The manager checks the integrated branch out into its scratch folder (no ref: the integration tip).
	ref := w.mustTool(mgr, "refresh_workspace", nil, "")
	if ref["status"] != "refreshed" || ref["sha"] != gitOut(t, w.repo, "rev-parse", integration) {
		t.Fatalf("%+v", ref)
	}
	w.mustTool(mgr, "complete_work", map[string]any{"type": "feature", "report": "Everything verified on the integrated branch."}, "")
	w.pump("the pull request is open", func() bool { return len(w.detail(id).Deliverables) == 1 })
	w.pump("the work waits on its pull request", func() bool { d := w.detail(id); return d.Work.Phase == "pr_open" && !d.Work.Closed })
	for i := 0; i < 3; i++ {
		w.pump("tick", func() bool { return true })
	}
	d = w.detail(id)
	if d.Work.Phase != "pr_open" || d.Work.Closed {
		t.Fatalf("the work stays open until its pull request ends: %+v", d.Work)
	}
	for _, r := range d.Sessions {
		if (r.ID == mgr) == r.Closed {
			t.Fatalf("only the master stays open: session %s (%s) closed=%v", r.ID, r.Role, r.Closed)
		}
	}
	if len(d.Deliverables) != 1 || d.Deliverables[0].Kind != "pr" || d.Deliverables[0].Number != 7 || !strings.HasSuffix(d.Deliverables[0].URL, "/pull/7") {
		t.Fatalf("%+v", d.Deliverables)
	}
	log, _ := os.ReadFile(w.ghLog)
	if n := strings.Count(string(log), "pr create"); n != 1 || !strings.Contains(string(log), "--draft") || !strings.Contains(string(log), "Everything verified on the integrated branch.") {
		t.Fatalf("exactly one draft PR with the report in its body: %s", log)
	}
	for _, f := range []string{"pkg/a/a.txt", "pkg/b/b.txt", "pkg/c/c.txt"} {
		if gitOut(t, w.origin, "show", integration+":"+f) == "" {
			t.Fatalf("the pushed integration branch lacks %s", f)
		}
	}
	if gitOut(t, w.repo, "rev-list", "--count", "--merges", "main.."+integration) != "3" {
		t.Fatalf("three --no-ff merges")
	}
	if _, err := os.Stat(d.Integration.Worktree); err == nil {
		t.Fatal("the integration worktree is removed once the pull request is open")
	}
}

// Too many send-backs do not move a piece to another builder by themselves: it fails, the old builder
// is closed with its work saved on the branch, and the owner's choice of a builder starts a new one.
func TestTooManySendBacksFailThePieceAndTheOwnersChoiceStartsANewBuilder(t *testing.T) {
	w := newBuildersHarness(t)
	id, mgr := w.plannedWork(1)
	w.mustTool(mgr, "submit_plan_graph", graphArg(t, testPiece("a", 3, "pkg/a/**")), "")
	w.mustTool(mgr, "submit_plan", nil, "")
	a := w.waitPiece(id, "a", "building")
	waitFor(t, "the builder's launch", func() bool { return len(w.builderLaunches()) >= 1 })
	w.commitBuilder(t, a, "pkg/a/a.txt", "half done\n")
	if err := os.WriteFile(filepath.Join(a.Worktree, "pkg/a/wip.txt"), []byte("uncommitted\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	before := len(w.builderLaunches())
	for i := 0; i < 3; i++ { // the default is three send-backs
		w.mustTool(a.Session, "report_done", map[string]any{"summary": "done?"}, "")
		w.reviewPiece(id, "a", false)
		w.mustTool(mgr, "instruct_worker", map[string]any{"piece": "a", "message": "not good enough"}, "")
	}
	var failed work.PieceView
	w.pump("the piece fails", func() bool {
		failed = w.pieceView(id, "a")
		return failed.Status == "failed"
	})
	if !strings.Contains(failed.FailReason, "you decide") || failed.Escalations != 0 {
		t.Fatalf("%+v", failed)
	}
	if es := entriesOfKind(w.entriesOf(id), work.KindPieceEscalated); len(es) != 0 {
		t.Fatalf("nothing was escalated: %+v", es)
	}
	if len(w.builderLaunches()) != before {
		t.Fatal("no new builder starts by itself")
	}
	var old *store.Session
	for _, r := range w.detail(id).Sessions {
		if r.ID == a.Session {
			s := r.Session
			old = &s
		}
	}
	if old == nil || !old.Closed {
		t.Fatalf("the old builder is closed by the normal path: %+v", old)
	}
	// The uncommitted work was saved on the branch before the old worktree was removed.
	if got := gitOut(t, w.repo, "show", a.Branch+":pkg/a/wip.txt"); got != "uncommitted" {
		t.Fatalf("salvaged work: %q", got)
	}
	if code, _ := w.tool(a.Session, "get_plan", nil, ""); code == 200 {
		t.Fatal("the replaced builder has no tools")
	}
	// The owner chooses a stronger builder and a new one starts.
	w.want(200, "POST", "/v1/work/"+id+"/pieces/a/route", WorkPieceRouteRequest{Model: "opus", Effort: "high"}, nil)
	var b work.PieceView
	w.pump("a new builder", func() bool {
		b = w.pieceView(id, "a")
		return b.Status == "building" && b.Session != a.Session
	})
	waitFor(t, "the new builder's launch", func() bool { return len(w.builderLaunches()) > before })
	if b.Model != "opus" || b.Effort != "high" || !b.Overridden {
		t.Fatalf("the owner's choice: %+v", b)
	}
}

func TestCancelRemovesBuilderAndIntegrationWorktreesButKeepsBranchesWithCommits(t *testing.T) {
	w := newBuildersHarness(t)
	id, _ := w.buildersGraph()
	a, b := w.waitPiece(id, "a", "building"), w.waitPiece(id, "b", "building")
	integ := w.detail(id).Integration
	w.commitBuilder(t, a, "pkg/a/a.txt", "a\n")
	w.mustTool(a.Session, "report_done", map[string]any{"summary": "built a"}, "")
	ra := w.waitReviewer(id, "a")
	rrec, _ := w.srv.store.GetSession(ra.ReviewerSession)
	wk, _ := w.srv.store.GetWork(id)
	listed := false
	for _, sid := range w.srv.workSessionIDs(wk) { // pausing interrupts, resuming reopens: reviewers are among them
		listed = listed || sid == ra.ReviewerSession
	}
	if !listed {
		t.Errorf("the reviewer is one of the work's sessions: %v", w.srv.workSessionIDs(wk))
	}
	w.want(200, "POST", "/v1/work/"+id+"/cancel", nil, nil)
	if rec, err := w.srv.store.GetSession(ra.ReviewerSession); err != nil || !rec.Closed {
		t.Errorf("cancel closes the reviewer: %+v %v", rec, err)
	}
	if _, err := os.Stat(rrec.Worktree); err == nil {
		t.Errorf("the reviewer's scratch checkout %s should be removed", rrec.Worktree)
	}
	for _, dir := range []string{a.Worktree, b.Worktree, integ.Worktree} {
		if _, err := os.Stat(dir); err == nil {
			t.Errorf("%s should be removed", dir)
		}
	}
	if gitOut(t, w.repo, "branch", "--list", a.Branch) == "" {
		t.Error("a branch with commits is never deleted")
	}
	if gitOut(t, w.repo, "branch", "--list", b.Branch) != "" || gitOut(t, w.repo, "branch", "--list", integ.Branch) != "" {
		t.Error("branches without commits are removed")
	}
}

func TestRestartMidBuildResumesBuildersWithoutStartingPiecesTwice(t *testing.T) {
	w := newBuildersHarness(t)
	id, mgr := w.buildersGraph()
	a, b := w.waitPiece(id, "a", "building"), w.waitPiece(id, "b", "building")
	waitFor(t, "two launches", func() bool { return len(w.builderLaunches()) >= 2 })
	before := len(w.builderLaunches())
	w.restart(t, mgr, a.Session, b.Session)
	waitFor(t, "both builders resumed", func() bool { return len(w.builderLaunches()) >= before+2 })
	for i := 0; i < 3; i++ {
		w.pump("tick", func() bool { return true })
	}
	if n := len(w.builderLaunches()) - before; n != 2 {
		t.Fatalf("each builder is restored once, not duplicated: %d launches after the restart", n)
	}
	for _, l := range w.builderLaunches()[before:] {
		if !strings.Contains(l, "--resume") {
			t.Errorf("restore should resume: %s", l)
		}
	}
	d := w.detail(id)
	if d.PieceCounts.Building != 2 || d.PieceCounts.Planned != 1 {
		t.Fatalf("%+v", d.PieceCounts)
	}
	// An accepted piece whose merge was interrupted is merged exactly once after the restart.
	w.commitBuilder(t, a, "pkg/a/a.txt", "a\n")
	w.mustTool(a.Session, "report_done", map[string]any{"summary": "built a"}, "")
	w.reviewPiece(id, "a", true)
	w.mustTool(mgr, "accept_piece", map[string]any{"piece": "a"}, "")
	w.waitPiece(id, "a", "merged")
	if n := len(entriesOfKind(w.entriesOf(id), work.KindPieceMerged)); n != 1 {
		t.Fatalf("%d merge entries", n)
	}
}

func TestListWorkSummariesCarryPiecesCostAndDeliverables(t *testing.T) {
	w := newBuildersHarness(t)
	id, _ := w.buildersGraph()
	a := w.waitPiece(id, "a", "building")
	m := int64(4200)
	if err := w.srv.store.AddUsage(store.Usage{Tool: "claude", SessionID: a.Session, Model: "haiku", CostMicros: &m, Classification: "estimated", At: time.Now(), DedupeKey: "k-list"}); err != nil {
		t.Fatal(err)
	}
	var list WorkList
	w.want(200, "GET", "/v1/work", nil, &list)
	if len(list.Work) != 1 {
		t.Fatalf("%+v", list)
	}
	s := list.Work[0]
	if s.PiecesTotal != 3 || s.PiecesDone != 0 || s.PieceCounts.Building != 2 || s.CostMicros != 4200 || s.PlanGrade == 0 || s.PlannerModel == "" || s.Deliverables == nil {
		t.Fatalf("%+v", s)
	}
	w.want(200, "GET", "/v1/work?limit=1", nil, &list)
	if len(list.Work) != 1 {
		t.Fatal("limit")
	}
	w.want(400, "GET", "/v1/work?limit=0", nil, nil)
	w.want(400, "GET", "/v1/work?limit=1001", nil, nil)
}

func TestPieceRetrySkipAndPRRetryRoutes(t *testing.T) {
	w := newBuildersHarness(t)
	id, _ := w.buildersGraph()
	w.waitPiece(id, "a", "building")
	w.want(409, "POST", "/v1/work/"+id+"/pieces/a/retry", nil, nil) // only failed or blocked pieces
	w.want(409, "POST", "/v1/work/"+id+"/pieces/a/skip", WorkPieceSkipRequest{}, nil)
	w.want(409, "POST", "/v1/work/"+id+"/pr/retry", nil, nil) // not done yet
	w.want(400, "POST", "/v1/work/"+id+"/pieces/zzz/retry", nil, nil)
	w.want(200, "POST", "/v1/work/"+id+"/pieces/a/skip", WorkPieceSkipRequest{Confirm: true}, nil)
	if p := w.pieceView(id, "a"); p.Status != "skipped" {
		t.Fatalf("%+v", p)
	}
}

// The verdict a reviewer submits must reach the planner's conversation through the real session
// and chat path (not a fake Agents.Send), tagged "[from reviewer]", and the piece moves on once
// the planner accepts it.
func TestReviewVerdictReachesThePlannerThroughTheRealChat(t *testing.T) {
	w := newBuildersHarness(t)
	id, mgr := w.buildersGraph()
	a := w.waitPiece(id, "a", "building")
	w.commitBuilder(t, a, "pkg/a/a.txt", "a\n")
	w.mustTool(a.Session, "report_done", map[string]any{"summary": "built a"}, "")
	w.reviewPiece(id, "a", true)
	ch, err := w.srv.sess.Chat(mgr)
	if err != nil {
		t.Fatal(err)
	}
	w.pump("the planner's conversation holds the reviewer's message", func() bool {
		for _, m := range ch.Snapshot().Messages {
			if m.Source == chat.SourceReviewer && len(m.Parts) > 0 && strings.Contains(m.Parts[0].Text, "[from reviewer]") {
				return true
			}
		}
		return false
	})
	w.mustTool(mgr, "accept_piece", map[string]any{"piece": "a", "note": "fine"}, "")
	w.waitPiece(id, "a", "merged")
}

// An item the reviewer could not check does not ask for changes, but the planner is told which, and
// accepting over a required one needs a note saying how the planner covered it.
func TestUnverifiedRequiredItemsNeedAnAcceptNote(t *testing.T) {
	w := newBuildersHarness(t)
	id, mgr := w.buildersGraph()
	a := w.waitPiece(id, "a", "building")
	w.commitBuilder(t, a, "pkg/a/a.txt", "a\n")
	w.mustTool(a.Session, "report_done", map[string]any{"summary": "built a"}, "")
	p := w.waitReviewer(id, "a")
	plan := w.mustTool(p.ReviewerSession, "get_plan", nil, "")
	var items []any
	first := ""
	for _, r := range plan["review"].(map[string]any)["items"].([]any) {
		it := r.(map[string]any)
		res, ev := "pass", "ran the tests in the checkout"
		if it["required"] == true && first == "" {
			first, res, ev = it["id"].(string), "unverified", "ran scripts/demo-env.sh up: the read-only guard refused it"
		}
		items = append(items, map[string]any{"id": it["id"], "result": res, "evidence": ev})
	}
	if first == "" {
		t.Fatal("no required item")
	}
	got := w.mustTool(p.ReviewerSession, "submit_review", map[string]any{"items": items, "findings": []any{}, "summary": "reviewed"}, "")
	if got["verdict"] != "approved" {
		t.Fatalf("unverified alone must not ask for changes: %+v", got)
	}
	w.waitPiece(id, "a", "verifying")
	var rr WorkPieceReviewsReply
	w.want(200, "GET", "/v1/work/"+id+"/pieces/a/reviews", nil, &rr)
	if len(rr.Reviews) != 1 || len(rr.Reviews[0].Unverified) != 1 || rr.Reviews[0].Unverified[0] != first || len(rr.Reviews[0].UnverifiedRequired) != 1 {
		t.Fatalf("%+v", rr)
	}
	waitFor(t, "the review entry says what could not be checked", func() bool {
		for _, e := range w.entriesOf(id) {
			if e.Kind == "review" && strings.Contains(e.Body, "The reviewer could not check:") && strings.Contains(e.Body, first) {
				return true
			}
		}
		return false
	})
	if code, _ := w.tool(mgr, "accept_piece", map[string]any{"piece": "a"}, ""); code == 200 {
		t.Fatal("accept over an unverified required item needs a note")
	}
	w.mustTool(mgr, "accept_piece", map[string]any{"piece": "a", "note": "relying on the builder's reported output"}, "")
	waitFor(t, "the acceptance records the note", func() bool {
		for _, e := range w.entriesOf(id) {
			if e.Kind == "piece_accepted" && e.Data["unverified_note"] == "relying on the builder's reported output" && e.Data["unverified"] != nil {
				return true
			}
		}
		return false
	})
	w.waitPiece(id, "a", "merged")
}

// Every source the orchestrator can deliver an entry under must be accepted by the chat layer,
// so a new role cannot silently break delivery.
func TestEveryWorkSourceIsAcceptedByChatSendAs(t *testing.T) {
	h := newHarness(t)
	useChatAgent(t, h)
	mgr := h.create(sessions.CreateRequest{NoRepo: true, Tool: "claude", Model: "opus", Role: "manager", Name: "m"})
	ch, err := h.srv.sess.Chat(mgr.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []string{work.RoleOwner, work.RoleManager, work.RoleWorker, work.RoleReviewer, work.RoleSystem, "", "something-else"} {
		src := work.SourceOf(store.WorkEntry{FromRole: r})
		if _, err := ch.SendAs("hello", src); err != nil {
			t.Errorf("role %q -> source %q is rejected: %v", r, src, err)
		}
	}
}
