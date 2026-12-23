//go:build integration

package daemon

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/work"
)

// commitOnBranch makes branch from main in repo with one commit that writes files, then checks main
// out again.
func commitOnBranch(t *testing.T, repo, branch string, files map[string]string) {
	t.Helper()
	gitIn(t, repo, "checkout", "-q", "-b", branch, "main")
	for name, body := range files {
		path := filepath.Join(repo, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitIn(t, repo, "add", ".")
	gitIn(t, repo, "commit", "-q", "-m", "change on "+branch)
	gitIn(t, repo, "checkout", "-q", "main")
}

func saveWork(t *testing.T, h *harness, w store.Work) {
	t.Helper()
	if w.Phase == "" {
		w.Phase = work.PhaseImplementing
	}
	if w.Autonomy == 0 {
		w.Autonomy = 3
	}
	if w.CreatedAt.IsZero() {
		w.CreatedAt = time.Now()
	}
	if err := h.srv.store.SaveWork(w); err != nil {
		t.Fatal(err)
	}
}

// saveGraph stores an approved graph of the work item whose pieces have these scopes, and sets each
// piece's lifecycle with life (nil: leave it planned).
func saveGraph(t *testing.T, h *harness, workID string, scopes map[string][]string, life func(*store.WorkPiece)) {
	t.Helper()
	var parts []string
	var rows []store.WorkPiece
	ids := make([]string, 0, len(scopes))
	for id := range scopes {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		parts = append(parts, `{"id":"`+id+`","title":"`+id+`","kind":"backend","scope":["`+strings.Join(scopes[id], `","`)+`"]}`)
		rows = append(rows, store.WorkPiece{ID: id, Kind: "backend", Status: store.PieceStatusPlanned})
	}
	if err := h.srv.store.SaveGraph(store.WorkGraph{WorkID: workID, Version: 1, GraphJSON: `{"pieces":[` + strings.Join(parts, ",") + `]}`}, rows); err != nil {
		t.Fatal(err)
	}
	if life == nil {
		return
	}
	for _, id := range ids {
		if _, _, err := h.srv.store.ChangePiece(workID, 1, id, nil, func(p *store.WorkPiece) bool { life(p); return true }); err != nil {
			t.Fatal(err)
		}
	}
}

func findActivity(as []work.Activity, id string) (work.Activity, bool) {
	for _, a := range as {
		if a.ID == id {
			return a, true
		}
	}
	return work.Activity{}, false
}

func findOverlap(ovs []work.Overlap, id string) (work.Overlap, bool) {
	for _, o := range ovs {
		if o.ID == id {
			return o, true
		}
	}
	return work.Overlap{}, false
}

// TestWorkActivityFindsCommissionsChangingTheSameFile: one commission built by pieces (its
// integration branch and an unmerged piece branch count, a merged piece's branch does not) and one
// single-worker commission (its branch and the uncommitted changes in its worktree) both change
// shared.go, so they overlap; a commission in another repo is not compared.
func TestWorkActivityFindsCommissionsChangingTheSameFile(t *testing.T) {
	h := newHarness(t)
	repo := gitRepo(t)
	other := gitRepo(t)

	commitOnBranch(t, repo, "agent/wa", map[string]string{"shared.go": "a"})
	commitOnBranch(t, repo, "agent/wa-p1", map[string]string{"p1/x.go": "x"})
	commitOnBranch(t, repo, "agent/wa-old", map[string]string{"old.go": "o"})
	saveWork(t, h, store.Work{ID: "wa", Title: "Pieces", Repo: repo, Base: "main", Objective: "Build it in pieces.",
		IntegrationBranch: "agent/wa", ApprovedVersion: 1, PlanVersion: 1})
	saveGraph(t, h, "wa", map[string][]string{"p1": {"p1/"}, "p2": {"old.go"}}, func(p *store.WorkPiece) {
		if p.ID == "p1" {
			p.Status, p.Branch = store.PieceStatusBuilding, "agent/wa-p1"
		} else {
			p.Status, p.Branch = store.PieceStatusMerged, "agent/wa-old"
		}
	})
	if _, err := h.srv.store.SavePlan("wa", "Change shared.go and add p1.", "", "", store.PlanCurrent); err != nil {
		t.Fatal(err)
	}

	commitOnBranch(t, repo, "feat-b", map[string]string{"shared.go": "b"})
	wtB := filepath.Join(t.TempDir(), "wt-b")
	gitIn(t, repo, "worktree", "add", "-q", wtB, "feat-b")
	if err := os.WriteFile(filepath.Join(wtB, "a.txt"), []byte("edited"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := h.srv.store.SaveSession(store.Session{ID: "s-b", Name: "Implement: B", Repo: "proj", RepoPath: repo, Branch: "feat-b", BaseBranch: "main",
		Worktree: wtB, Role: "worker", WorkID: "wb", Status: "idle", StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	saveWork(t, h, store.Work{ID: "wb", Title: "Single worker", Repo: repo, Base: "main", Objective: "Change shared.go.", WorkerSession: "s-b"})

	commitOnBranch(t, other, "agent/wx", map[string]string{"shared.go": "x"})
	saveWork(t, h, store.Work{ID: "wx", Title: "Elsewhere", Repo: other, Base: "main", IntegrationBranch: "agent/wx"})

	wa, _ := h.srv.store.GetWork("wa")
	self, others, err := h.srv.workActivity(wa)
	if err != nil {
		t.Fatal(err)
	}
	if self.Kind != work.ActivityCommission || self.ID != "wa" || self.Objective != "Build it in pieces." || self.PlanExcerpt != "Change shared.go and add p1." {
		t.Fatalf("self = %+v", self)
	}
	if !slices.Equal(self.Changed, []string{"p1/x.go", "shared.go"}) {
		t.Fatalf("self changed = %v, want the integration and unmerged piece branches only", self.Changed)
	}
	if !slices.Equal(self.Branches, []string{"agent/wa", "agent/wa-p1"}) {
		t.Fatalf("self branches = %v", self.Branches)
	}
	if !slices.Equal(self.Scopes, []string{"old.go", "p1/"}) {
		t.Fatalf("self scopes = %v", self.Scopes)
	}
	if _, ok := findActivity(others, "wx"); ok {
		t.Fatalf("a commission in another repo is compared: %+v", others)
	}
	b, ok := findActivity(others, "wb")
	if !ok || len(others) != 1 {
		t.Fatalf("others = %+v, want only wb", others)
	}
	if !slices.Equal(b.Changed, []string{"a.txt", "shared.go"}) || !slices.Equal(b.Branches, []string{"feat-b"}) {
		t.Fatalf("wb = %+v, want its branch and its uncommitted change", b)
	}
	ovs := work.FindOverlaps(self, others)
	if ov, ok := findOverlap(ovs, "wb"); !ok || !slices.Contains(ov.Paths, "shared.go") || !slices.Contains(ov.Basis, work.BasisChangedChanged) {
		t.Fatalf("overlaps = %+v, want wb on shared.go", ovs)
	}

	wx, _ := h.srv.store.GetWork("wx")
	if _, others, err := h.srv.workActivity(wx); err != nil || len(others) != 0 {
		t.Fatalf("the other repo's commission sees %+v (err %v)", others, err)
	}
}

// TestOverlapLoopReportsOverlapsInTheWorkDetail: after a scan the loop runs on request, both
// commissions' masters are told and GET /v1/work/{id} lists the overlap; the loop stops on quit.
func TestOverlapLoopReportsOverlapsInTheWorkDetail(t *testing.T) {
	h := newHarness(t)
	repo := gitRepo(t)
	commitOnBranch(t, repo, "agent/w1", map[string]string{"shared.go": "1"})
	commitOnBranch(t, repo, "agent/w2", map[string]string{"shared.go": "2"})
	saveWork(t, h, store.Work{ID: "w1", Title: "One", Repo: repo, Base: "main", IntegrationBranch: "agent/w1"})
	saveWork(t, h, store.Work{ID: "w2", Title: "Two", Repo: repo, Base: "main", IntegrationBranch: "agent/w2"})

	var before WorkDetail
	h.want(200, "GET", "/v1/work/w1", nil, &before)
	if before.Overlaps == nil || len(before.Overlaps) != 0 {
		t.Fatalf("before a scan overlaps = %#v, want an empty list", before.Overlaps)
	}
	if !strings.Contains(h.lastBody, `"overlaps":[]`) {
		t.Fatalf("overlaps is not an empty list in %s", h.lastBody)
	}

	done := make(chan struct{})
	go func() {
		h.srv.overlapLoop(time.Hour, 10*time.Millisecond)
		close(done)
	}()
	stopped := false
	stop := func() {
		if !stopped {
			stopped = true
			close(h.srv.quit)
		}
	}
	t.Cleanup(func() { stop(); <-done })

	var got WorkDetail
	waitFor(t, "the overlap in GET /v1/work/w1", func() bool {
		got = WorkDetail{}
		h.want(200, "GET", "/v1/work/w1", nil, &got)
		return len(got.Overlaps) == 1
	})
	ov := got.Overlaps[0]
	if ov.ID != "w2" || ov.Kind != work.ActivityCommission || ov.Title != "Two" || !slices.Equal(ov.Paths, []string{"shared.go"}) {
		t.Fatalf("overlap = %+v", ov)
	}
	for _, id := range []string{"w1", "w2"} {
		waitFor(t, "the overlap notice of "+id, func() bool {
			entries, _ := h.srv.store.EntriesOfKind(id, work.KindOverlap)
			for _, e := range entries {
				if e.Kind == work.KindOverlap && e.ToRole == work.RoleManager {
					return true
				}
			}
			return false
		})
	}

	// A new overlap appears: an errand edits a file in w1's declared scope without committing it.
	saveGraph(t, h, "w1", map[string][]string{"p": {"docs/"}}, nil)
	wt := filepath.Join(t.TempDir(), "errand")
	gitIn(t, repo, "worktree", "add", "-q", "-b", "errand", wt, "main")
	if err := os.MkdirAll(filepath.Join(wt, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt, "docs", "x.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, wt, "add", "docs/x.md") // tracked, not committed
	if err := h.srv.store.SaveSession(store.Session{ID: "e1", Name: "Write docs", Repo: "proj", RepoPath: repo, Branch: "errand", BaseBranch: "main",
		Worktree: wt, Status: "working", StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	h.srv.overlapScanSoon("w1")
	waitFor(t, "the errand's overlap in GET /v1/work/w1", func() bool {
		got = WorkDetail{}
		h.want(200, "GET", "/v1/work/w1", nil, &got)
		return len(got.Overlaps) == 2
	})
	e, ok := findOverlap(got.Overlaps, "e1")
	if !ok || e.Kind != work.ActivityErrand || !slices.Equal(e.Paths, []string{"docs/x.md"}) || !slices.Equal(e.Basis, []string{work.BasisScopeChanged}) {
		t.Fatalf("errand overlap = %+v (all %+v)", e, got.Overlaps)
	}

	stop()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("the overlap loop did not stop on quit")
	}
}

// TestOverlapScanSkipsMissingWorktrees: an errand and a worker whose worktrees are gone do not fail
// the scan; what can be read is still compared.
func TestOverlapScanSkipsMissingWorktrees(t *testing.T) {
	h := newHarness(t)
	repo := gitRepo(t)
	gone := filepath.Join(t.TempDir(), "gone")
	commitOnBranch(t, repo, "agent/w1", map[string]string{"shared.go": "1"})
	commitOnBranch(t, repo, "feat-2", map[string]string{"shared.go": "2"})
	saveWork(t, h, store.Work{ID: "w1", Title: "One", Repo: repo, Base: "main", IntegrationBranch: "agent/w1"})
	if err := h.srv.store.SaveSession(store.Session{ID: "s-2", Name: "Implement: Two", RepoPath: repo, Branch: "feat-2", BaseBranch: "main",
		Worktree: gone, Role: "worker", WorkID: "w2", Status: "idle", StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	saveWork(t, h, store.Work{ID: "w2", Title: "Two", Repo: repo, Base: "main", WorkerSession: "s-2"})
	if err := h.srv.store.SaveSession(store.Session{ID: "e-gone", Name: "Lost errand", RepoPath: repo, Branch: "x", BaseBranch: "main",
		Worktree: gone, Status: "idle", StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}

	w1, _ := h.srv.store.GetWork("w1")
	_, others, err := h.srv.workActivity(w1)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := findActivity(others, "e-gone"); ok {
		t.Fatalf("an errand without its worktree is compared: %+v", others)
	}
	ovs, err := h.srv.workSvc().ScanOverlaps("w1")
	if err != nil {
		t.Fatal(err)
	}
	if ov, ok := findOverlap(ovs, "w2"); !ok || !slices.Equal(ov.Paths, []string{"shared.go"}) {
		t.Fatalf("overlaps = %+v, want w2 on shared.go from its branch", ovs)
	}
	h.srv.scanAllOverlaps()
	if len(h.srv.overlaps.get("w1")) != 1 || len(h.srv.overlaps.get("w2")) != 1 {
		t.Fatalf("cache = %+v / %+v", h.srv.overlaps.get("w1"), h.srv.overlaps.get("w2"))
	}

	// A closed work item drops out of the cache and is no longer compared.
	w2, _ := h.srv.store.GetWork("w2")
	w2.Closed = true
	saveWork(t, h, w2)
	h.srv.scanAllOverlaps()
	if got := h.srv.overlaps.get("w2"); len(got) != 0 {
		t.Fatalf("closed item still cached: %+v", got)
	}
	if got := h.srv.overlaps.get("w1"); len(got) != 0 {
		t.Fatalf("w1 still overlaps a closed item: %+v", got)
	}
}

func TestPorcelainPathsCountsBothSidesOfARename(t *testing.T) {
	got := porcelainPaths([]string{" M a.go", "R  old.go -> new.go", `M  "sp ace.go"`, "", "??"})
	want := []string{"a.go", "old.go", "new.go", "sp ace.go"}
	if !slices.Equal(got, want) {
		t.Fatalf("porcelainPaths = %v, want %v", got, want)
	}
}

func TestOverlapScannerSetReportsChanges(t *testing.T) {
	var o overlapScanner
	ov := work.Overlap{Kind: "commission", ID: "b", Title: "B", Basis: []string{work.BasisChangedChanged}, Paths: []string{"x"}}
	if o.set("a", []work.Overlap{}) {
		t.Fatal("no overlaps on first scan reported as a change")
	}
	if !o.set("a", []work.Overlap{ov}) {
		t.Fatal("a new overlap is not a change")
	}
	if o.set("a", []work.Overlap{ov}) {
		t.Fatal("the same overlap is a change")
	}
	grown := ov
	grown.Paths = []string{"x", "y"}
	if !o.set("a", []work.Overlap{grown}) {
		t.Fatal("a grown overlap is not a change")
	}
	if !o.set("a", []work.Overlap{}) {
		t.Fatal("an overlap that went away is not a change")
	}
	o.retain(map[string]bool{})
	if got := o.get("a"); got == nil || len(got) != 0 {
		t.Fatalf("get after retain = %#v", got)
	}
}
