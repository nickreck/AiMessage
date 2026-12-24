package daemon

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/events"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/store/storetest"
)

// A piece whose repo is not a project of the commission adds nothing to the main project's
// activity: neither its scope nor the files its branch changes.
func TestOverlapSkipsAPieceOfAnUnknownProject(t *testing.T) {
	t.Setenv("GUILD_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@x", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@x")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	git("init", "-q", "-b", "main")
	git("commit", "-q", "--allow-empty", "-m", "init")
	git("checkout", "-q", "-b", "agent/lost")
	if err := os.MkdirAll(filepath.Join(repo, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "x", "lost.go"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", ".")
	git("commit", "-q", "-m", "lost")
	git("checkout", "-q", "main")

	w := store.Work{ID: "w", Title: "W", Repo: repo, Base: "main", ApprovedVersion: 1, PlanVersion: 1}
	m := storetest.New()
	m.LoadConfigFunc = func() (config.Config, error) { return config.Default(), nil }
	m.LatestGraphFunc = func(string, int) (store.WorkGraph, bool, error) {
		return store.WorkGraph{WorkID: "w", Version: 1, GraphJSON: `{"pieces":[` +
			`{"id":"main","title":"main","kind":"backend","scope":["pkg/**"]},` +
			`{"id":"lost","title":"lost","kind":"backend","repo":"cloud","scope":["x/**"]}]}`}, true, nil
	}
	m.PiecesFunc = func(string, int) ([]store.WorkPiece, error) {
		return []store.WorkPiece{
			{WorkID: "w", Version: 1, ID: "main", Kind: "backend", Status: store.PieceStatusPlanned},
			{WorkID: "w", Version: 1, ID: "lost", Repo: "cloud", Kind: "backend", Status: store.PieceStatusBuilding, Branch: "agent/lost"},
		}, nil
	}
	srv := &Server{store: m, sess: sessions.New(m, events.New(), "guild"), bus: events.New(), quit: make(chan struct{})}

	a := srv.commissionActivity(w, "")
	if len(a.Scopes) != 1 || a.Scopes[0] != "pkg/**" {
		t.Errorf("main scopes %v, want only pkg/**", a.Scopes)
	}
	if len(a.Changed) != 0 || len(a.Branches) != 0 {
		t.Errorf("the lost piece's branch counts in the main project: changed %v, branches %v", a.Changed, a.Branches)
	}
	if lost := srv.commissionActivity(w, "cloud"); len(lost.Scopes) != 0 || len(lost.Changed) != 0 {
		t.Errorf("an unknown project has an activity: %+v", lost)
	}
}
