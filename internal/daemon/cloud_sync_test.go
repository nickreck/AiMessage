//go:build integration

package daemon

import (
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/nickreck/guild/cloudapi/wire"
	"github.com/nickreck/guild/internal/chat"
	"github.com/nickreck/guild/internal/cloudsync"
	"github.com/nickreck/guild/internal/github"
	"github.com/nickreck/guild/internal/paths"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/usage"
	"github.com/nickreck/guild/internal/work"
)

// cloudApp is the synced repo app as the snapshot tests name it.
func cloudApp(h *harness) cloudsync.Repo {
	return cloudsync.Repo{Name: "app", Path: h.home, Slug: "acme/app"}
}

// addCost records that the session cost micros.
func addCost(t *testing.T, h *harness, session string, micros int64) {
	t.Helper()
	if err := h.srv.store.AddUsage(store.Usage{Tool: "claude", SessionID: session, Model: "sonnet", CostMicros: &micros,
		Classification: "estimated", At: time.Now(), DedupeKey: "k-" + session}); err != nil {
		t.Fatal(err)
	}
}

func addEntry(t *testing.T, h *harness, e store.WorkEntry) store.WorkEntry {
	t.Helper()
	got, _, err := h.srv.store.AppendEntry(e)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func saveSession(t *testing.T, h *harness, s store.Session) {
	t.Helper()
	if s.StartedAt.IsZero() {
		s.StartedAt = time.Now()
	}
	if s.StateAt.IsZero() {
		s.StateAt = s.StartedAt
	}
	if err := h.srv.store.SaveSession(s); err != nil {
		t.Fatal(err)
	}
}

// seedCommissionPage gives h a commission of the repo app with everything its page shows: its dials
// fine-tuned, two pieces (one merged, its builder and reviewer priced, the other depending on it),
// a pull request the watcher read, an overlap, an open consult, a plan and a cost cap waiting for
// approval, and a final report.
func seedCommissionPage(t *testing.T, h *harness) store.Work {
	t.Helper()
	tuned := work.PresetDials(3)
	tuned.Discovery, tuned.Supervision = 4, 5
	wk := store.Work{ID: "w1", Title: "Cloud", Repo: "app", Objective: "Sync it", Phase: work.PhaseDone, Paused: true, ApprovedVersion: 1,
		PlanVersion: 1, CostCapMicros: 5_000_000, ManagerSession: "m1", UpdatedAt: time.Now(), Autonomy: 3,
		PolicyJSON: work.PolicyFor(3, &tuned).Marshal()}
	saveWork(t, h, wk)
	graph := `{"pieces":[{"id":"p1","title":"p1","kind":"backend","scope":["a.go"]},` +
		`{"id":"p2","title":"p2","kind":"backend","scope":["b.go"],"depends_on":["p1"]}]}`
	rows := []store.WorkPiece{{ID: "p1", Kind: "backend", Status: store.PieceStatusMerged, Model: "opus"},
		{ID: "p2", Kind: "backend", Status: store.PieceStatusPlanned}}
	if err := h.srv.store.SaveGraph(store.WorkGraph{WorkID: wk.ID, Version: 1, GraphJSON: graph}, rows); err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.srv.store.ChangePiece(wk.ID, 1, "p1", nil, func(p *store.WorkPiece) bool { p.SessionID = "b1"; return true }); err != nil {
		t.Fatal(err)
	}
	saveSession(t, h, store.Session{ID: "m1", Name: "Master", Repo: "app", Status: "idle", Role: "manager", Model: "opus", WorkID: wk.ID})
	saveSession(t, h, store.Session{ID: "b1", Name: "Builder", Repo: "app", Status: "idle", Role: "worker", Model: "sonnet", WorkID: wk.ID, Closed: true})
	addCost(t, h, "m1", 250_000)
	addCost(t, h, "b1", 1_000_000)
	addCost(t, h, "r1", 500_000)
	addEntry(t, h, store.WorkEntry{WorkID: wk.ID, Kind: "piece_started", Data: map[string]any{"piece": "p1", "session": "b1"}})
	addEntry(t, h, store.WorkEntry{WorkID: wk.ID, Kind: "review_started", Data: map[string]any{"piece": "p1", "session": "r1"}})
	addEntry(t, h, store.WorkEntry{WorkID: wk.ID, Kind: work.KindConsult, FromRole: work.RoleWorker, ToRole: work.RoleManager, Body: "Which table?",
		Data: map[string]any{"kind": "ambiguity", "question": "Which table?"}})
	addEntry(t, h, store.WorkEntry{WorkID: wk.ID, Kind: work.KindApprovalRequest, ToRole: work.RoleOwner, Title: "Approve plan version 1",
		Data: map[string]any{"kind": "handoff", "version": 1}})
	addEntry(t, h, store.WorkEntry{WorkID: wk.ID, Kind: work.KindApprovalRequest, ToRole: work.RoleOwner, Title: "Cost cap reached",
		Data: map[string]any{"kind": "budget", "cost_cap": true, "version": 1, "cap_usd": 5.0}})
	addEntry(t, h, store.WorkEntry{WorkID: wk.ID, Kind: work.KindDeliverable, Title: "Pull request opened: Cloud",
		Data: map[string]any{"kind": "pr", "url": "https://github.com/acme/app/pull/7", "number": 7, "title": "Cloud", "state": "OPEN"}})
	addEntry(t, h, store.WorkEntry{WorkID: wk.ID, Kind: work.KindCheckpoint, FromRole: work.RoleManager, ToRole: work.RoleOwner,
		Title: "Work complete: Cloud", Body: "Shipped the sync.", Data: map[string]any{"completion": true}})
	h.srv.prWatch.record(wk.ID, prPoll{detail: github.Detail{PR: github.PR{Number: 7}, CI: work.CIFailing}, at: time.Now()})
	h.srv.overlaps.set(wk.ID, []work.Overlap{{Kind: "errand", ID: "s9", Title: "Tidy", Paths: []string{"a.go"}}})
	return getWork(t, h, wk.ID)
}

// workBodyOf is the body of the work record the snapshots hold for the id.
func workBodyOf(t *testing.T, snaps []cloudsync.Snapshot, workID string) cloudsync.WorkBody {
	t.Helper()
	for _, s := range snaps {
		if s.Kind == wire.KindWork && s.ID == workID {
			return s.Body.(cloudsync.WorkBody)
		}
	}
	t.Fatalf("no work record %s in %d snapshots", workID, len(snaps))
	return cloudsync.WorkBody{}
}

// The work record shows what GET /v1/work/{id} shows of the commission: both read one overview.
func TestCloudWorkRecordIsTheCommissionPage(t *testing.T) {
	h := newHarness(t)
	wk := seedCommissionPage(t, h)
	snaps, err := cloudLocal{s: h.srv, conversation: func(string) chat.Snapshot { return chat.Snapshot{} }}.Snapshots(cloudApp(h))
	if err != nil {
		t.Fatal(err)
	}
	b, d := workBodyOf(t, snaps, wk.ID), h.srv.workDetail(wk)

	if d.Graph == nil || len(b.Pieces) != len(d.Graph.Pieces) {
		t.Fatalf("pieces %+v, the page's graph %+v", b.Pieces, d.Graph)
	}
	for i, p := range d.Graph.Pieces {
		want := cloudsync.PieceBody{ID: p.ID, Title: p.Title, State: p.Status, Model: p.Model, CostUSD: p.CostUSD, DependsOn: p.DependsOn}
		if !reflect.DeepEqual(b.Pieces[i], want) {
			t.Errorf("piece %d is %+v, the page's %+v", i, b.Pieces[i], want)
		}
	}
	if !slices.Equal(b.Pieces[1].DependsOn, []string{"p1"}) {
		t.Errorf("the second piece depends on %v, want p1", b.Pieces[1].DependsOn)
	}
	if b.Dials != d.Policy.Dials || !d.Policy.Custom || b.Dials.Discovery != 4 {
		t.Errorf("dials %+v, the page's policy %+v", b.Dials, d.Policy)
	}
	if b.Pieces[0].CostUSD != 1.5 || b.Pieces[0].State != store.PieceStatusMerged {
		t.Errorf("the merged piece with its builder and reviewer: %+v", b.Pieces[0])
	}
	if b.PiecesDone != d.PieceCounts.Merged+d.PieceCounts.Skipped || b.PiecesDone != 1 || b.PiecesTotal != 2 {
		t.Errorf("%d of %d pieces done, the page counts %+v", b.PiecesDone, b.PiecesTotal, d.PieceCounts)
	}
	if b.CapUSD != float64(d.Cost.CapMicros)/1e6 || b.CapUSD != 5 || b.SpendUSD != float64(*d.Cost.CostMicros)/1e6 || b.SpendUSD != 1.25 {
		t.Errorf("spend %v of %v, the page's %+v", b.SpendUSD, b.CapUSD, d.Cost)
	}
	pr := d.Deliverables[0]
	if b.PullRequest == nil || *b.PullRequest != (cloudsync.PullRequestBody{URL: pr.URL, Number: pr.Number, State: pr.State, Checks: work.CIFailing}) {
		t.Errorf("pull request %+v, the page's %+v", b.PullRequest, pr)
	}
	if len(b.Overlaps) != len(d.Overlaps) || b.Overlaps[0].Name != d.Overlaps[0].Title || !slices.Equal(b.Overlaps[0].Files, d.Overlaps[0].Paths) {
		t.Errorf("overlaps %+v, the page's %+v", b.Overlaps, d.Overlaps)
	}
	if len(b.Consults) != 1 || b.Consults[0].Entry != d.OpenConsults[0].ID || b.Consults[0].Kind != "ambiguity" || b.Consults[0].Question != "Which table?" {
		t.Errorf("consults %+v, the page's %+v", b.Consults, d.OpenConsults)
	}
	if b.Health != d.Health {
		t.Errorf("health %+v, the page's %+v", b.Health, d.Health)
	}
	var agents, sessions []string
	for _, a := range b.Agents {
		agents = append(agents, a.SessionID+" "+a.Role+" "+a.Name+" "+a.Model)
	}
	for _, s := range d.Sessions {
		sessions = append(sessions, s.ID+" "+s.Role+" "+s.Name+" "+s.Model)
	}
	if !slices.Equal(agents, sessions) || len(agents) != 2 {
		t.Errorf("agents %v, the page's sessions %v", agents, sessions)
	}
	if b.PlanWaiting != 1 || b.BudgetWaiting == nil || *b.BudgetWaiting != (cloudsync.BudgetBody{Version: 1, Kind: cloudsync.BudgetCap, CapUSD: 5}) {
		t.Errorf("waiting: plan %d, budget %+v", b.PlanWaiting, b.BudgetWaiting)
	}
	if b.FinalReport == nil || b.FinalReport.Body != "Shipped the sync." || !b.Paused || b.Status != cloudsync.StatusPaused {
		t.Errorf("report %+v, paused %v, status %q", b.FinalReport, b.Paused, b.Status)
	}
}

// A commission never fine-tuned publishes its preset's dials, as GET /v1/work/{id} resolves them.
func TestCloudWorkRecordOfAPresetCommissionHasThePresetDials(t *testing.T) {
	h := newHarness(t)
	wk := store.Work{ID: "w2", Title: "Plain", Repo: "app", Objective: "Do it", Autonomy: 7, UpdatedAt: time.Now()}
	saveWork(t, h, wk)
	snaps, err := cloudLocal{s: h.srv, conversation: func(string) chat.Snapshot { return chat.Snapshot{} }}.Snapshots(cloudApp(h))
	if err != nil {
		t.Fatal(err)
	}
	b, d := workBodyOf(t, snaps, wk.ID), h.srv.workDetail(getWork(t, h, wk.ID))
	if b.Dials != d.Policy.Dials || d.Policy.Custom || b.Dials != work.PresetDials(7) {
		t.Errorf("dials %+v, the page's policy %+v, the preset's %+v", b.Dials, d.Policy, work.PresetDials(7))
	}
}

// prFlagsOf is the pull request flags of the commission's work record, after checking they are what
// GET /v1/work/{id}/pr shows the Mac's pull request page.
func prFlagsOf(t *testing.T, h *harness, workID string) cloudsync.PullRequestBody {
	t.Helper()
	snaps, err := cloudLocal{s: h.srv, conversation: func(string) chat.Snapshot { return chat.Snapshot{} }}.Snapshots(cloudApp(h))
	if err != nil {
		t.Fatal(err)
	}
	b := workBodyOf(t, snaps, workID).PullRequest
	if b == nil {
		t.Fatal("the work record has no pull request")
	}
	var page WorkPRReply
	h.want(200, "GET", "/v1/work/"+workID+"/pr", nil, &page)
	mending := slices.ContainsFunc(page.MendRuns, func(r work.MendRun) bool { return r.FinishedAt == nil })
	if b.Draft != page.Draft || b.MergeWaiting != (page.Merge != nil) || b.MendRunning != mending {
		t.Errorf("record draft %v, merge waiting %v, Mend running %v; the page's draft %v, merge %+v, Mend runs %+v",
			b.Draft, b.MergeWaiting, b.MendRunning, page.Draft, page.Merge, page.MendRuns)
	}
	return *b
}

// The work record's pull request is a draft, waits on a merge or has a Mend run going exactly when
// the Mac's pull request page says so, without asking GitHub.
func TestCloudWorkRecordFollowsThePullRequestPage(t *testing.T) {
	h := newHarness(t)
	wk := store.Work{ID: "w1", Title: "Cloud", Repo: "app", Objective: "Sync it", Phase: work.PhasePROpen, UpdatedAt: time.Now()}
	saveWork(t, h, wk)
	addEntry(t, h, store.WorkEntry{WorkID: wk.ID, Kind: work.KindDeliverable, Title: "Pull request opened: Cloud",
		Data: map[string]any{"kind": "pr", "url": "https://github.com/acme/app/pull/7", "number": 7, "title": "Cloud", "state": "OPEN"}})
	h.srv.prWatch.record(wk.ID, prPoll{detail: github.Detail{PR: github.PR{Number: 7, State: "OPEN"}, Draft: true}, at: time.Now()})
	if got := prFlagsOf(t, h, wk.ID); !got.Draft || got.MergeWaiting || got.MendRunning {
		t.Errorf("a read draft: %+v", got)
	}

	wk.Phase = work.PhaseInReview
	saveWork(t, h, wk)
	h.srv.prWatch.record(wk.ID, prPoll{detail: github.Detail{PR: github.PR{Number: 7, State: "OPEN"}}, at: time.Now()})
	svc := h.srv.workSvc()
	if _, err := svc.RequestMerge(wk.ID, ""); err != nil {
		t.Fatal(err)
	}
	if got := prFlagsOf(t, h, wk.ID); got.Draft || !got.MergeWaiting || got.MendRunning {
		t.Errorf("a merge asked for on the Mac: %+v", got)
	}

	if err := svc.MendStarted(wk.ID, work.MendRun{Session: "q1", StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if got := prFlagsOf(t, h, wk.ID); !got.MergeWaiting || !got.MendRunning {
		t.Errorf("a Mend run going: %+v", got)
	}

	if err := svc.MendFinished(wk.ID, "q1"); err != nil {
		t.Fatal(err)
	}
	if err := svc.CancelMerge(wk.ID, ""); err != nil {
		t.Fatal(err)
	}
	if got := prFlagsOf(t, h, wk.ID); got.Draft || got.MergeWaiting || got.MendRunning {
		t.Errorf("the Mend run finished and the merge cancelled: %+v", got)
	}
}

func TestPieceCostsFromAgreesWithPieceCosts(t *testing.T) {
	h := newHarness(t)
	wk := seedCommissionPage(t, h)
	events, err := h.srv.store.ListUsage("", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	loaded, from := h.srv.pieceCosts(wk.ID), pieceCostsFrom(h.srv.pieceSessions(wk.ID), groupUsage(events))
	if !maps.Equal(loaded, from) || from["p1"] != 1_500_000 {
		t.Errorf("pieceCosts %v, pieceCostsFrom every event %v", loaded, from)
	}
	if none := h.srv.pieceCosts("nope"); len(none) != 0 {
		t.Errorf("a commission with no pieces started: %v", none)
	}
}

// Each session's cost read from its own group of events is what it is read from all of them.
func TestGroupedUsageCostsWhatTheWholeListCosts(t *testing.T) {
	at := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	price := func(m int64) *int64 { return &m }
	var events []store.Usage
	for i, e := range []struct {
		session, model string
		cost           *int64
	}{
		{"a", "opus", price(100)}, {"b", "sonnet", price(40)}, {"a", "sonnet", price(250)}, {"c", "mystery", nil},
		{"b", "sonnet", price(60)}, {"c", "opus", price(5)}, {"a", "opus", nil},
	} {
		events = append(events, store.Usage{SessionID: e.session, Tool: "claude", Model: e.model, CostMicros: e.cost,
			At: at.Add(time.Duration(len(events)-i) * time.Minute), DedupeKey: fmt.Sprint(i)})
	}
	spent := groupUsage(events)
	var rows []sessions.Row
	var total int64
	for _, id := range []string{"a", "b", "c", "none"} {
		whole := usage.Session(id, events)
		if got := spent.of(id); !reflect.DeepEqual(got, whole) {
			t.Errorf("session %s: grouped %+v, from every event %+v", id, got, whole)
		}
		if whole.CostMicros != nil {
			total += *whole.CostMicros
		}
		rows = append(rows, sessions.Row{Session: store.Session{ID: id}})
	}
	if c := workCostFrom(spent, rows); c.CostMicros == nil || *c.CostMicros != total || total != 455 {
		t.Errorf("the commission's cost %+v, want %d", c, total)
	}
}

// snapshotIDs are the kind and id of each snapshot.
func snapshotIDs(snaps []cloudsync.Snapshot) []string {
	var out []string
	for _, s := range snaps {
		out = append(out, s.Kind+" "+s.ID)
	}
	return out
}

// Closed commissions and errands stay published, marked closed, the newest cloudClosedKept of
// each; a closed session of a commission and a private errand are not.
func TestCloudClosedItemsStayPublishedNewestFirst(t *testing.T) {
	h := newHarness(t)
	base := time.Now().Add(-time.Hour)
	saveWork(t, h, store.Work{ID: "open", Title: "Open", Repo: "app", UpdatedAt: base})
	saveSession(t, h, store.Session{ID: "errand-open", Name: "Open", Repo: "app", Status: "idle"})
	for i := range cloudClosedKept + 2 {
		at := base.Add(time.Duration(i) * time.Minute)
		saveWork(t, h, store.Work{ID: fmt.Sprintf("w%02d", i), Title: "Done", Repo: "app", Closed: true, UpdatedAt: at})
		saveSession(t, h, store.Session{ID: fmt.Sprintf("e%02d", i), Name: "Done", Repo: "app", Status: "exited", Closed: true, StateAt: at})
	}
	newest := base.Add(time.Hour)
	saveWork(t, h, store.Work{ID: "elsewhere", Repo: "site", Closed: true, UpdatedAt: newest})
	saveSession(t, h, store.Session{ID: "builder", Repo: "app", WorkID: "open", Closed: true, StateAt: newest})
	saveSession(t, h, store.Session{ID: "private", Repo: "app", Private: true, Closed: true, StateAt: newest})

	var read []string
	l := cloudLocal{s: h.srv, conversation: func(id string) chat.Snapshot {
		read = append(read, id)
		return chat.Snapshot{}
	}}
	snaps, err := l.Snapshots(cloudApp(h))
	if err != nil {
		t.Fatal(err)
	}
	ids := snapshotIDs(snaps)
	for _, want := range []string{"work open", "session errand-open", "work w51", "work w02", "session e51", "session e02"} {
		if !slices.Contains(ids, want) {
			t.Errorf("no %s in %v", want, ids)
		}
	}
	for _, gone := range []string{"work w01", "work w00", "session e01", "session e00", "work elsewhere", "session builder", "session private"} {
		if slices.Contains(ids, gone) {
			t.Errorf("%s is published", gone)
		}
	}
	if len(ids) != 2+2*cloudClosedKept {
		t.Errorf("%d snapshots, want the 2 open items and %d closed of each kind", len(ids), cloudClosedKept)
	}
	if slices.Contains(read, "private") || slices.Contains(read, "builder") {
		t.Errorf("threads read: %v", read)
	}
	for _, s := range snaps {
		switch b := s.Body.(type) {
		case cloudsync.WorkBody:
			if (b.Status == cloudsync.StatusClosed) != (s.ID != "open") {
				t.Errorf("work %s is %s", s.ID, b.Status)
			}
		case cloudsync.SessionBody:
			if b.Closed != (s.ID != "errand-open") {
				t.Errorf("session %s closed %v", s.ID, b.Closed)
			}
		}
	}
}

// A running session's record says what its one chat snapshot says.
func TestCloudSessionRecordFromTheLiveChat(t *testing.T) {
	h := newHarness(t)
	saveSession(t, h, store.Session{ID: "s1", Name: "Fix", Repo: "app", Status: "working", Branch: "agent/fix", PRURL: "https://github.com/acme/app/pull/3", PRState: "OPEN"})
	addCost(t, h, "s1", 2_000_000)
	l := cloudLocal{s: h.srv, conversation: func(string) chat.Snapshot {
		return chat.Snapshot{Messages: []chat.Message{{Role: chat.RoleUser, Parts: []chat.Part{{Type: chat.PartText, Text: "hi"}}}},
			Permissions: []chat.Permission{{ID: "p1", Tool: "Bash", Summary: "ls"}}, Context: 20_000, ContextWindow: 100_000, PermissionMode: "plan"}
	}}
	snaps, err := l.Snapshots(cloudApp(h))
	if err != nil {
		t.Fatal(err)
	}
	if ids := snapshotIDs(snaps); !slices.Equal(ids, []string{"session s1", "chat s1/0"}) {
		t.Fatalf("snapshots %v", ids)
	}
	b := snaps[0].Body.(cloudsync.SessionBody)
	if b.CostUSD != 2 || b.ContextLeftPct == nil || *b.ContextLeftPct != 80 || b.PermissionMode != "plan" || b.Branch != "agent/fix" ||
		b.PRURL != "https://github.com/acme/app/pull/3" || b.PRState != "OPEN" || b.Closed || len(b.PendingPermissions) != 1 {
		t.Errorf("the session's record %+v (context left %v)", b, b.ContextLeftPct)
	}
}

// A stopped session's record has its saved thread, what it cost and its stored branch; nothing
// running says how full its context is or how it asks.
func TestCloudSessionRecordOfAStoppedSession(t *testing.T) {
	h := newHarness(t)
	saveSession(t, h, store.Session{ID: "idle", Name: "idle", Repo: "app", Status: "exited", Branch: "agent/idle", Closed: true})
	addCost(t, h, "idle", 500_000)
	chat.SaveHistory(filepath.Join(paths.StateDir(), "chat-idle.json"), []chat.Message{
		{Role: chat.RoleUser, Parts: []chat.Part{{Type: chat.PartText, Text: "hello"}}},
		{Role: chat.RoleAssistant, Parts: []chat.Part{{Type: chat.PartText, Text: "hi there"}}},
	}, chat.Totals{})
	snaps, err := cloudLocal{s: h.srv}.Snapshots(cloudApp(h))
	if err != nil {
		t.Fatal(err)
	}
	if ids := snapshotIDs(snaps); !slices.Equal(ids, []string{"session idle", "chat idle/0", "chat idle/1"}) {
		t.Fatalf("snapshots %v", ids)
	}
	b := snaps[0].Body.(cloudsync.SessionBody)
	raw, _ := json.Marshal(b)
	if b.CostUSD != 0.5 || b.Branch != "agent/idle" || !b.Closed || b.ContextLeftPct != nil || b.PermissionMode != "" || len(b.PendingPermissions) != 0 {
		t.Errorf("the stopped session's record: %s", raw)
	}
	if reply := snaps[2].Body.(cloudsync.ChatBody); reply.Parts[0].Text != "hi there" {
		t.Errorf("the saved reply: %+v", reply)
	}
}

// A running session's record names the branch its git status says, which may have moved since
// the session stored its own.
func TestCloudSessionRecordNamesTheLiveBranch(t *testing.T) {
	h := newHarness(t)
	repo := gitRepo(t)
	row := h.create(sessions.CreateRequest{Repo: repo, NoWorktree: true, Tool: "claude", Model: "opus", Prompt: "hi", Name: "live"})
	git(t, repo, "checkout", "-q", "-b", "moved")
	l := cloudLocal{s: h.srv, conversation: func(string) chat.Snapshot { return chat.Snapshot{} }}
	r := cloudsync.Repo{Name: row.Repo, Slug: "acme/app"}
	waitFor(t, "the record to name the branch the session's checkout is on", func() bool {
		h.srv.sess.Tick()
		snaps, err := l.Snapshots(r)
		return err == nil && len(snaps) > 0 && snaps[0].Body.(cloudsync.SessionBody).Branch == "moved"
	})
	if stored, err := h.srv.store.GetSession(row.ID); err != nil || stored.Branch == "moved" {
		t.Fatalf("the stored session already names the new branch, so this proves nothing: %+v %v", stored, err)
	}
}

// A commission's sessions are its own, open ones first, each newest first, as the session manager
// shows them.
func TestWorkSessionsAreTheCommissionsOwn(t *testing.T) {
	h := newHarness(t)
	base := time.Now().Add(-time.Hour)
	for i, s := range []store.Session{
		{ID: "old-open", WorkID: "w1"}, {ID: "new-open", WorkID: "w1"}, {ID: "old-closed", WorkID: "w1", Closed: true},
		{ID: "new-closed", WorkID: "w1", Closed: true}, {ID: "other", WorkID: "w2"}, {ID: "errand"},
	} {
		s.StartedAt = base.Add(time.Duration(i%2) * time.Minute)
		saveSession(t, h, s)
	}
	var ids []string
	for _, row := range h.srv.workSessions("w1") {
		ids = append(ids, row.ID)
	}
	if want := []string{"new-open", "old-open", "new-closed", "old-closed"}; !slices.Equal(ids, want) {
		t.Errorf("the commission's sessions %v, want %v", ids, want)
	}
	if none := h.srv.workSessions("nope"); none == nil || len(none) != 0 {
		t.Errorf("a commission with no sessions: %v", none)
	}
}

// The work record lists the commission's own bugs, newest first.
func TestCloudWorkRecordCarriesItsBugs(t *testing.T) {
	h := newHarness(t)
	wk := seedCommissionPage(t, h)
	saveWork(t, h, store.Work{ID: "w2", Title: "Other", Repo: "app", UpdatedAt: time.Now()})
	found := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	for i, b := range []store.Bug{
		{ID: "b-old", WorkID: wk.ID, Title: "Login loops", Description: "Every time.", FoundAt: found},
		{ID: "b-new", WorkID: wk.ID, Title: "Totals are off", Description: "By one.", FoundAt: found.Add(time.Minute)},
		{ID: "b-other", WorkID: "w2", Title: "Not this one", FoundAt: found},
		{ID: "b-loose", Title: "On its own", FoundAt: found},
	} {
		b.Repo = "app"
		if _, err := h.srv.store.FileBug(b); err != nil {
			t.Fatalf("bug %d: %v", i, err)
		}
	}
	if _, err := h.srv.store.UpdateBug("b-new", func(b *store.Bug) ([]store.BugNote, error) {
		b.Severity, b.Impact, b.TriageKind = store.SeverityHigh, store.ImpactSome, store.BugFixCommission
		return nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	snaps, err := cloudLocal{s: h.srv}.Snapshots(cloudApp(h))
	if err != nil {
		t.Fatal(err)
	}
	bugs := workBodyOf(t, snaps, wk.ID).Bugs
	if len(bugs) != 2 || bugs[0].ID != "b-new" || bugs[1].ID != "b-old" {
		t.Fatalf("the bugs of %s: %+v", wk.ID, bugs)
	}
	if b := bugs[0]; b.Title != "Totals are off" || b.Description != "By one." || b.State != store.BugOpen || b.Severity != store.SeverityHigh ||
		b.Impact != store.ImpactSome || b.FixKindSuggested != store.BugFixCommission || !b.CreatedAt.Equal(found.Add(time.Minute)) || b.DeployedAt != nil {
		t.Errorf("the newest bug %+v", b)
	}
	if other := workBodyOf(t, snaps, "w2").Bugs; len(other) != 1 || other[0].ID != "b-other" {
		t.Errorf("the other commission's bugs: %+v", other)
	}
}
