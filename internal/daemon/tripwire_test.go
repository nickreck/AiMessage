//go:build integration

package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/gitx"
	"github.com/nickreck/guild/internal/readonly"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
)

type twRecorder struct {
	mu        sync.Mutex
	events    []string
	announced []string
}

func (r *twRecorder) record(id, kind, detail string) {
	r.mu.Lock()
	r.events = append(r.events, id+" "+kind+" "+detail)
	r.mu.Unlock()
}

func (r *twRecorder) announce(sess store.Session, detail string) {
	r.mu.Lock()
	r.announced = append(r.announced, sess.ID+" "+detail)
	r.mu.Unlock()
}

func (r *twRecorder) counts() (int, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.events), len(r.announced)
}

// twFixture is a repo with a scratch worktree, a saved baseline and a tripwire wired to a recorder.
func twFixture(t *testing.T) (*tripwire, *twRecorder, store.Session, string) {
	t.Helper()
	h := newHarness(t) // an isolated GUILD_HOME and HOME
	repo := gitRepo(t)
	dest := readonly.ScratchPath("proj", "tw1")
	if err := readonly.CreateScratch(repo, dest, "main"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = readonly.RemoveScratch(repo, dest) })
	base, err := readonly.TakeBaseline(dest)
	if err != nil {
		t.Fatal(err)
	}
	if err := readonly.SaveBaseline("tw1", base); err != nil {
		t.Fatal(err)
	}
	sess := store.Session{ID: "tw1", Name: "ro", Policy: sessions.PolicyReadOnly, RepoPath: repo, Worktree: dest,
		BaseBranch: "main", Status: sessions.StatusWaiting}
	rec := &twRecorder{}
	tw := newTripwire()
	tw.list = func() ([]store.Session, error) { return []store.Session{sess}, nil }
	tw.record, tw.announce = rec.record, rec.announce
	_ = h
	return tw, rec, sess, dest
}

func TestTripwireResetsATrackedEdit(t *testing.T) {
	tw, rec, sess, dest := twFixture(t)
	if err := os.WriteFile(filepath.Join(dest, "build.out"), []byte("artifact"), 0o644); err != nil {
		t.Fatal(err)
	}
	tw.maybeCheck(sess, true)
	if n, _ := rec.counts(); n != 0 {
		t.Fatalf("a build artifact is not a violation: %v", rec.events)
	}
	if _, err := os.Stat(filepath.Join(dest, "build.out")); err != nil {
		t.Fatal("artifact removed without a violation")
	}
	if err := os.WriteFile(filepath.Join(dest, "a.txt"), []byte("edited"), 0o644); err != nil {
		t.Fatal(err)
	}
	tw.maybeCheck(sess, true)
	if n, a := rec.counts(); n != 1 || a != 1 {
		t.Fatalf("events %v announced %v", rec.events, rec.announced)
	}
	if !strings.Contains(rec.events[0], "violation") || !strings.Contains(rec.events[0], "a.txt") || !strings.Contains(rec.events[0], "reset") {
		t.Errorf("event %q", rec.events[0])
	}
	if b, _ := os.ReadFile(filepath.Join(dest, "a.txt")); string(b) != "a" {
		t.Errorf("a.txt = %q, want it restored", b)
	}
	if st, _ := gitx.Status(dest); st.Dirty {
		t.Errorf("tree still dirty: %+v", st.Files)
	}
}

func TestTripwireResetsAMovedHead(t *testing.T) {
	tw, rec, sess, dest := twFixture(t)
	before, _ := gitx.Head(dest)
	runGit(t, dest, "commit", "--allow-empty", "-q", "-m", "sneaky")
	tw.maybeCheck(sess, true)
	if n, _ := rec.counts(); n != 1 || !strings.Contains(rec.events[0], "HEAD moved") {
		t.Fatalf("events %v", rec.events)
	}
	if after, _ := gitx.Head(dest); after != before {
		t.Errorf("HEAD %s, want %s", after, before)
	}
}

func TestTripwireOnlyChecksSettledOpenReadonlySessions(t *testing.T) {
	tw, rec, sess, dest := twFixture(t)
	if err := os.WriteFile(filepath.Join(dest, "a.txt"), []byte("edited"), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, mut := range map[string]func(*store.Session){
		"working":   func(s *store.Session) { s.Status = sessions.StatusWorking },
		"approval":  func(s *store.Session) { s.Status = sessions.StatusApproval },
		"closed":    func(s *store.Session) { s.Closed = true },
		"ordinary":  func(s *store.Session) { s.Policy = "" },
		"no repo":   func(s *store.Session) { s.RepoPath = "" },
		"no folder": func(s *store.Session) { s.Worktree, s.RepoPath = "", "" },
	} {
		s := sess
		mut(&s)
		tw.maybeCheck(s, true)
		if n, _ := rec.counts(); n != 0 {
			t.Fatalf("%s: checked: %v", name, rec.events)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dest, "a.txt")); string(b) != "edited" {
		t.Fatal("a session that is not settled must be left alone")
	}
	// A session with no baseline (started before this existed) is not judged.
	readonly.RemoveBaseline(sess.ID)
	tw.maybeCheck(sess, true)
	if n, _ := rec.counts(); n != 0 {
		t.Fatalf("checked without a baseline: %v", rec.events)
	}
}

func TestTripwireSweepIsRateLimitedAndRechecks(t *testing.T) {
	tw, rec, _, dest := twFixture(t)
	now := time.Now()
	tw.now = func() time.Time { return now }
	tw.sweep() // clean
	if err := os.WriteFile(filepath.Join(dest, "a.txt"), []byte("late edit"), 0o644); err != nil {
		t.Fatal(err)
	}
	tw.sweep() // too soon: skipped
	if n, _ := rec.counts(); n != 0 {
		t.Fatalf("checked inside the rate limit: %v", rec.events)
	}
	now = now.Add(tripwireEvery + time.Second) // a background subagent wrote after the settle
	tw.sweep()
	if n, _ := rec.counts(); n != 1 {
		t.Fatalf("the periodic sweep must catch a late write: %v", rec.events)
	}
	// The same state is not announced again.
	now = now.Add(tripwireEvery + time.Second)
	tw.sweep()
	if n, _ := rec.counts(); n != 1 {
		t.Fatalf("the same state was announced again: %v", rec.events)
	}
}

func TestTripwireAnnouncesAnUnresettableTreeOnce(t *testing.T) {
	tw, rec, sess, dest := twFixture(t)
	// A session on its own branch is reported, never reset.
	sess.Branch = "feature"
	sess.Worktree = dest // not a .ro- folder name check: IsScratch needs Branch == ""
	if err := os.WriteFile(filepath.Join(dest, "a.txt"), []byte("edited"), 0o644); err != nil {
		t.Fatal(err)
	}
	tw.maybeCheck(sess, true)
	tw.maybeCheck(sess, true)
	if n, a := rec.counts(); n != 1 || a != 1 {
		t.Fatalf("want one report, got events %v announced %v", rec.events, rec.announced)
	}
	if !strings.Contains(rec.events[0], "not reset") {
		t.Errorf("event %q", rec.events[0])
	}
	if b, _ := os.ReadFile(filepath.Join(dest, "a.txt")); string(b) != "edited" {
		t.Errorf("a branch checkout must not be reset: %q", b)
	}
}

// TestTripwireEndToEnd runs the real daemon wiring: the session settles through the manager, the
// tripwire sees the status transition on the bus and resets the tree, and the violation lands in
// the session's events.
func TestTripwireEndToEnd(t *testing.T) {
	h, repo := readonlyHarness(t)
	h.srv.watchTripwire()
	t.Cleanup(func() { close(h.srv.quit) }) // stops the subscriber
	row := h.createReadonly(repo)
	h.waitRoLaunches(1)
	var skew atomic.Int64 // seconds the manager's clock is ahead; the manager reads it from several goroutines
	h.srv.sess.SetClock(func() time.Time { return time.Now().Add(time.Duration(skew.Load()) * time.Second) })

	if err := os.WriteFile(filepath.Join(row.Worktree, "a.txt"), []byte("sneaky"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Let the manager settle the session: an idle chat past the settle delay becomes waiting.
	waitFor(t, "the session to settle and the tree to be reset", func() bool {
		skew.Add(10)
		h.srv.sess.Tick()
		b, _ := os.ReadFile(filepath.Join(row.Worktree, "a.txt"))
		return string(b) == "a"
	})
	var found bool
	waitFor(t, "a violation event", func() bool {
		evs, _ := h.srv.store.ListSessionEvents(time.Time{})
		for _, e := range evs {
			found = found || (e.SessionID == row.ID && e.Kind == "violation")
		}
		return found
	})
}

// twExtraTree gives the fixture's session a second project with its own scratch tree and baseline,
// and returns that tree's folder.
func twExtraTree(t *testing.T, sess *store.Session) string {
	t.Helper()
	repo := gitRepo(t)
	dest := readonly.ScratchPath("mobile", sess.ID)
	if err := readonly.CreateScratch(repo, dest, "main"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = readonly.RemoveScratch(repo, dest) })
	base, err := readonly.TakeBaseline(dest)
	if err != nil {
		t.Fatal(err)
	}
	if err := readonly.SaveBaseline(readonly.TreeKey(sess.ID, 1), base); err != nil {
		t.Fatal(err)
	}
	sess.ExtraWorktrees = []store.SessionWorktree{{Repo: "mobile", RepoPath: repo, BaseBranch: "main", Worktree: dest}}
	return dest
}

// An edit in the scratch tree of a session's other project is a violation too: it is reported
// once, naming the project, and that tree is reset while the primary one is left as it is.
func TestTripwireChecksAndResetsAnExtraTree(t *testing.T) {
	tw, rec, sess, primary := twFixture(t)
	extra := twExtraTree(t, &sess)
	if err := os.WriteFile(filepath.Join(primary, "build.out"), []byte("artifact"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(extra, "a.txt"), []byte("edited"), 0o644); err != nil {
		t.Fatal(err)
	}
	tw.maybeCheck(sess, true)
	if n, a := rec.counts(); n != 1 || a != 1 {
		t.Fatalf("events %v announced %v", rec.events, rec.announced)
	}
	if e := rec.events[0]; !strings.Contains(e, "violation in mobile: tracked files changed: ") || !strings.Contains(e, "a.txt") || !strings.Contains(e, "(scratch tree reset)") {
		t.Errorf("event %q", e)
	}
	if b, _ := os.ReadFile(filepath.Join(extra, "a.txt")); string(b) != "a" {
		t.Errorf("extra a.txt = %q, want it restored", b)
	}
	if _, err := os.Stat(filepath.Join(primary, "build.out")); err != nil {
		t.Error("the primary tree, which did not change, was reset")
	}
	tw.maybeCheck(sess, true)
	if n, _ := rec.counts(); n != 1 {
		t.Fatalf("a reset tree is reported again: %v", rec.events)
	}
}

// An extra tree on a branch of its own is reported but never reset.
func TestTripwireReportsButKeepsAnExtraBranchTree(t *testing.T) {
	tw, rec, sess, _ := twFixture(t)
	extra := twExtraTree(t, &sess)
	sess.ExtraWorktrees[0].Branch = "feature"
	if err := os.WriteFile(filepath.Join(extra, "a.txt"), []byte("edited"), 0o644); err != nil {
		t.Fatal(err)
	}
	tw.maybeCheck(sess, true)
	if n, _ := rec.counts(); n != 1 || !strings.Contains(rec.events[0], "is not reset") {
		t.Fatalf("events %v", rec.events)
	}
	if b, _ := os.ReadFile(filepath.Join(extra, "a.txt")); string(b) != "edited" {
		t.Errorf("a tree on its own branch was reset: %q", b)
	}
}
