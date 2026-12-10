package session

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/agentctl/internal/provider"
	"github.com/nickreck/agentctl/internal/store"
	"github.com/nickreck/agentctl/internal/supervisor"
	"github.com/nickreck/agentctl/internal/usage"
)

func TestCreateFromMainKeepsWorktreeAndSurvivesRestart(t *testing.T) {
	root := initRepo(t)
	sup := &memSupervisor{running: map[string]bool{}}
	svc := testService(t, sup)
	sess, err := svc.Create(context.Background(), CreateRequest{
		RepoPath: root, StartBranch: "main", Provider: "fake", Model: "test-model", Name: "implement memory",
	})
	if err != nil {
		t.Fatal(err)
	}
	if sess.Branch != "agent/implement-memory" || !sess.BranchCreated || sess.Status != store.StatusRunning {
		t.Fatalf("session = %+v", sess)
	}
	if _, err := os.Stat(filepath.Join(sess.WorktreePath, "README.md")); err != nil {
		t.Fatal(err)
	}
	reopened, err := store.Open(svc.StorePath)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	again, err := reopened.Session(sess.ID)
	if err != nil || again.WorktreePath != sess.WorktreePath {
		t.Fatalf("reopen = %+v err=%v", again, err)
	}
	if err := os.WriteFile(filepath.Join(sess.WorktreePath, "dirty.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := svc.Stop(context.Background(), sess.ID); err != nil {
		t.Fatal(err)
	}
	if err := svc.Delete(context.Background(), sess.ID); err == nil || !strings.Contains(err.Error(), "uncommitted") {
		t.Fatalf("delete dirty = %v", err)
	}
	if err := os.Remove(filepath.Join(sess.WorktreePath, "dirty.txt")); err != nil {
		t.Fatal(err)
	}
	if err := svc.Delete(context.Background(), sess.ID); err != nil {
		t.Fatal(err)
	}
}

func TestExistingBranchDoesNotForkAndReportsConflict(t *testing.T) {
	root := initRepo(t)
	git(t, root, "branch", "feature")
	svc := testService(t, &memSupervisor{running: map[string]bool{}})
	sess, err := svc.Create(context.Background(), CreateRequest{
		RepoPath: root, StartBranch: "feature", UseExisting: true, Provider: "fake", Model: "m", Name: "review",
	})
	if err != nil {
		t.Fatal(err)
	}
	if sess.Branch != "feature" || sess.BranchCreated {
		t.Fatalf("session = %+v", sess)
	}
	_, err = svc.Create(context.Background(), CreateRequest{
		RepoPath: root, StartBranch: "feature", UseExisting: true, Provider: "fake", Model: "m", Name: "other",
	})
	conflict, ok := IsConflict(err)
	if !ok || conflict.Branch != "feature" {
		t.Fatalf("err = %v", err)
	}
	forked, err := svc.Create(context.Background(), CreateRequest{
		RepoPath: root, StartBranch: "feature", Provider: "fake", Model: "m", Name: "other",
	})
	if err != nil || forked.Branch != "agent/other" {
		t.Fatalf("fork = %+v err=%v", forked, err)
	}
}

type memSupervisor struct {
	running map[string]bool
	sent    []string
}

func (m *memSupervisor) Start(_ context.Context, spec supervisor.Spec) error {
	if err := os.WriteFile(spec.ScriptPath, []byte(spec.Script), 0o755); err != nil {
		return err
	}
	m.running[spec.Name] = true
	return nil
}
func (m *memSupervisor) Running(_ context.Context, name string) (bool, error) {
	return m.running[name], nil
}
func (m *memSupervisor) Stop(_ context.Context, name string) error {
	delete(m.running, name)
	return nil
}
func (m *memSupervisor) Send(_ context.Context, _, text string) error {
	m.sent = append(m.sent, text)
	return nil
}
func (m *memSupervisor) Capture(context.Context, string) (string, error) { return "", nil }
func (m *memSupervisor) Resize(context.Context, string, int, int) error  { return nil }
func (m *memSupervisor) Title(context.Context, string) (string, error)   { return "", nil }

type fakeProvider struct{}

func (fakeProvider) ID() string   { return "fake" }
func (fakeProvider) Name() string { return "Fake" }
func (fakeProvider) Discover(context.Context) (provider.Discovery, error) {
	return provider.Discovery{Models: []string{"test-model"}}, nil
}
func (fakeProvider) Command(_, worktree, _, _ string) (provider.Command, error) {
	return provider.Command{Args: []string{"/usr/bin/true"}, Dir: worktree}, nil
}
func (fakeProvider) Auth(context.Context) (provider.AuthResult, error) {
	return provider.AuthResult{Status: provider.AuthUnknown}, nil
}
func (fakeProvider) ParseLine(line, _ string) []provider.Event {
	return []provider.Event{{Kind: "text", Text: line}}
}
func (fakeProvider) CollectUsage(context.Context, provider.UsageInput) (provider.UsageResult, error) {
	return provider.UsageResult{}, nil
}

type serviceFixture struct {
	*Service
	StorePath string
}

func testService(t *testing.T, sup supervisor.Supervisor) serviceFixture {
	t.Helper()
	home := t.TempDir()
	dbPath := filepath.Join(home, "agentctl.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	work := filepath.Join(home, "worktrees")
	sessions := filepath.Join(home, "sessions")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	return serviceFixture{StorePath: dbPath, Service: &Service{
		Store: st, Providers: provider.NewRegistry(fakeProvider{}), Supervisor: sup,
		Prices: usage.Table{Version: "test"}, Now: func() time.Time { return time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC) },
		Paths: struct{ Worktrees, Sessions string }{Worktrees: work, Sessions: sessions},
	}}
}

func initRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	git(t, dir, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("repo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "add", "README.md")
	git(t, dir, "commit", "-m", "init")
	return dir
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=agentctl", "GIT_AUTHOR_EMAIL=agentctl@example.com",
		"GIT_COMMITTER_NAME=agentctl", "GIT_COMMITTER_EMAIL=agentctl@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}
