package daemon

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"testing"

	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/events"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/store/storetest"
	"github.com/nickreck/guild/internal/work"
)

// overlapPassFixture is a daemon on a store mock with three open commissions in repo app whose
// changed files meet (w1 and w2 on a.go, w2 and w3 on b.go, and w1 changes c.go), one in another
// repo that changes a.go and c.go too, a cancelled one in app, and two running errands that change c.go in
// a worktree of their own: e1 in app and e2 in a repo no commission is in. With sessionsErr set the
// sessions cannot be listed. Commission activities come from a fake that counts how often each was
// gathered; appended entries are kept in order.
type overlapPassFixture struct {
	srv      *Server
	mu       sync.Mutex
	gathered map[string]int
	appended []store.WorkEntry
}

func newOverlapPassFixture(t *testing.T, sessionsErr error) *overlapPassFixture {
	t.Helper()
	t.Setenv("GUILD_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	errands := []store.Session{
		{ID: "e1", Name: "Errand here", Repo: "app", Status: sessions.StatusWorking, BaseBranch: "main", Worktree: errandWorktree(t, "c.go")},
		{ID: "e2", Name: "Errand elsewhere", Repo: "unrelated", Status: sessions.StatusWorking, BaseBranch: "main", Worktree: errandWorktree(t, "c.go")},
	}
	items := []store.Work{
		{ID: "w1", Title: "One", Repo: "app", Phase: work.PhaseImplementing},
		{ID: "w2", Title: "Two", Repo: "app", Phase: work.PhaseImplementing},
		{ID: "w3", Title: "Three", Repo: "app", Phase: work.PhaseImplementing},
		{ID: "w4", Title: "Elsewhere", Repo: "other", Phase: work.PhaseImplementing},
		{ID: "w5", Title: "Cancelled", Repo: "app", Phase: work.PhaseCancelled},
	}
	f := &overlapPassFixture{gathered: map[string]int{}}
	m := storetest.New()
	m.LoadConfigFunc = func() (config.Config, error) { return config.Default(), nil }
	m.ListWorkFunc = func(bool) ([]store.Work, error) { return items, nil }
	m.GetWorkFunc = func(id string) (store.Work, error) {
		if i := slices.IndexFunc(items, func(w store.Work) bool { return w.ID == id }); i >= 0 {
			return items[i], nil
		}
		return store.Work{}, store.ErrNoWork
	}
	m.ListSessionsFunc = func(bool) ([]store.Session, error) {
		if sessionsErr != nil {
			return nil, sessionsErr
		}
		return errands, nil
	}
	m.AppendEntryFunc = func(e store.WorkEntry) (store.WorkEntry, bool, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		e.ID = int64(len(f.appended) + 1)
		f.appended = append(f.appended, e)
		return e, true, nil
	}
	f.srv = &Server{store: m, sess: sessions.New(m, events.New(), "guild"), bus: events.New(), quit: make(chan struct{})}
	return f
}

// errandWorktree is a git worktree on branch main with file committed and then changed, not
// committed, so the errand's activity lists it.
func errandWorktree(t *testing.T, file string) string {
	t.Helper()
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@x", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@x")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, file), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q", "-b", "main")
	write("one\n")
	git("add", ".")
	git("commit", "-q", "-m", "init")
	write("two\n")
	return dir
}

// activityOf is the fake commission activity: the files each commission changes.
func (f *overlapPassFixture) activityOf(w store.Work, _ string) work.Activity {
	f.mu.Lock()
	f.gathered[w.ID]++
	f.mu.Unlock()
	changed := map[string][]string{"w1": {"a.go", "c.go"}, "w2": {"a.go", "b.go"}, "w3": {"b.go"}, "w4": {"a.go", "c.go"}, "w5": {"a.go", "b.go"}}[w.ID]
	return work.Activity{Kind: work.ActivityCommission, ID: w.ID, Title: w.Title, Phase: w.Phase, Changed: changed}
}

// overlapIDs are the five commissions of the fixture, in the order they are scanned.
var overlapIDs = []string{"w1", "w2", "w3", "w4", "w5"}

// scanApart scans each commission of the fixture alone, as ScanOverlaps does after a merge, with
// the fixture's fake commission activities, and returns what each scan found or the error it gave.
func (f *overlapPassFixture) scanApart(t *testing.T) (map[string][]work.Overlap, map[string]error) {
	t.Helper()
	svc := f.srv.workSvc()
	svc.Activity = func(w store.Work) (work.Activity, []work.Activity, error) {
		return f.srv.workActivityBy(w, f.activityOf)
	}
	found, errs := map[string][]work.Overlap{}, map[string]error{}
	for _, id := range overlapIDs {
		found[id], errs[id] = svc.ScanOverlaps(id)
	}
	return found, errs
}

// One overlap pass gathers each open commission's activity once, where scanning the items one by
// one gathers every commission's again for each item in its repo, and both find the same overlaps,
// the errand in the commission's repo included and the one elsewhere not, and tell the masters the
// same.
func TestOverlapPassGathersEachActivityOnce(t *testing.T) {
	pass := newOverlapPassFixture(t, nil)
	pass.srv.scanOverlapPass(pass.activityOf)
	if want := map[string]int{"w1": 1, "w2": 1, "w3": 1, "w4": 1}; !reflect.DeepEqual(pass.gathered, want) {
		t.Errorf("one pass gathered %v, want each open commission once: %v", pass.gathered, want)
	}

	apart := newOverlapPassFixture(t, nil)
	alone, errs := apart.scanApart(t)
	found := 0
	for _, id := range overlapIDs {
		if errs[id] != nil {
			t.Fatal(errs[id])
		}
		found += len(alone[id])
		if got := pass.srv.overlaps.get(id); !sameOverlaps(got, alone[id]) {
			t.Errorf("%s: the pass found %+v, scanning it alone found %+v", id, got, alone[id])
		}
	}
	if found != 5 {
		t.Fatalf("the fixture should give 5 overlaps (w1-w2, w1-e1, w2-w1, w2-w3, w3-w2), found %d", found)
	}
	with := func(id string) []string {
		var ids []string
		for _, ov := range pass.srv.overlaps.get(id) {
			ids = append(ids, ov.Kind+" "+ov.ID)
		}
		return ids
	}
	if got := with("w1"); !reflect.DeepEqual(got, []string{work.ActivityCommission + " w2", work.ActivityErrand + " e1"}) {
		t.Errorf("w1 overlaps %v, want w2 and the errand e1 in its repo, not e2 elsewhere", got)
	}
	if got := with("w4"); len(got) != 0 {
		t.Errorf("w4 overlaps %v, want none: no errand or commission in its repo meets it", got)
	}
	if apart.gathered["w2"] != 3 {
		t.Errorf("scanning apart gathered w2 %d times; the fixture expects 3, once per commission in app", apart.gathered["w2"])
	}
	if !reflect.DeepEqual(entryKeys(pass.appended), entryKeys(apart.appended)) {
		t.Errorf("the pass told the masters %v, scanning apart %v", entryKeys(pass.appended), entryKeys(apart.appended))
	}
}

// A pass gathers the errands only in a repo an open commission is in, so e2 costs no git runs.
func TestOverlapPassGathersErrandsOnlyInCommissionRepos(t *testing.T) {
	f := newOverlapPassFixture(t, nil)
	items, err := f.srv.store.ListWork(false)
	if err != nil {
		t.Fatal(err)
	}
	p, err := f.srv.gatherPass(items, f.activityOf)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, e := range p.errands {
		ids = append(ids, e.activity.ID)
	}
	if !reflect.DeepEqual(ids, []string{"e1"}) {
		t.Errorf("the pass gathered errands %v, want only e1, the one in a commission's repo", ids)
	}
}

// When the sessions cannot be listed, the pass fails every scan as scanning alone does: each open
// commission keeps the overlaps found before, the cancelled one is cleared as a closed item always
// is, and no master is told anything.
func TestOverlapPassKeepsEarlierOverlapsWhenSessionsCannotBeRead(t *testing.T) {
	broken := errors.New("sessions unreadable")
	pass := newOverlapPassFixture(t, broken)
	earlier := map[string][]work.Overlap{}
	for _, id := range overlapIDs {
		earlier[id] = []work.Overlap{{Kind: work.ActivityCommission, ID: "before-" + id, Title: "Before", Basis: []string{work.BasisChangedChanged}, Paths: []string{"x.go"}}}
		pass.srv.overlaps.set(id, earlier[id])
	}
	pass.srv.scanOverlapPass(pass.activityOf)
	apart := newOverlapPassFixture(t, broken)
	alone, errs := apart.scanApart(t)
	for _, id := range []string{"w1", "w2", "w3", "w4"} {
		if got := pass.srv.overlaps.get(id); !sameOverlaps(got, earlier[id]) {
			t.Errorf("%s: the pass replaced the earlier overlaps %+v with %+v", id, earlier[id], got)
		}
		if !errors.Is(errs[id], broken) {
			t.Errorf("%s: scanning alone gave %v, want the sessions error", id, errs[id])
		}
	}
	if got := pass.srv.overlaps.get("w5"); errs["w5"] != nil || len(alone["w5"]) != 0 || len(got) != 0 {
		t.Errorf("cancelled w5: the pass kept %+v, scanning alone gave %+v, %v; want none from both", got, alone["w5"], errs["w5"])
	}
	if len(pass.appended) != 0 {
		t.Errorf("the pass told the masters %v, want nothing", entryKeys(pass.appended))
	}
	if len(apart.appended) != 0 {
		t.Errorf("scanning alone told the masters %v, want nothing", entryKeys(apart.appended))
	}
}

// entryKeys are the work item and idempotency key of each entry, which name the overlap announced.
func entryKeys(es []store.WorkEntry) []string {
	out := []string{}
	for _, e := range es {
		out = append(out, e.WorkID+" "+e.IdemKey)
	}
	return out
}
