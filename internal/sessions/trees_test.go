package sessions

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/agents"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/events"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/store/storetest"
)

// managerWithRepos is a manager whose settings list the named repositories, at folders that need
// not exist: every refusal below comes before git is asked anything.
func managerWithRepos(t *testing.T, names ...string) *Manager {
	t.Helper()
	t.Setenv("GUILD_HOME", t.TempDir())
	root := t.TempDir()
	cfg := config.Default()
	for _, n := range names {
		cfg.Repos = append(cfg.Repos, config.Repo{Name: n, Path: filepath.Join(root, n)})
	}
	st := storetest.New()
	st.LoadConfigFunc = func() (config.Config, error) { return cfg, nil }
	return New(st, events.New(), "")
}

// Extra projects are refused where the session could not work in them, each with its reason, by
// both the preflight and Create.
func TestExtraReposAreRefused(t *testing.T) {
	m := managerWithRepos(t, "app", "mobile", "cloud", "App")
	extras := func(names ...string) []RepoRef {
		var refs []RepoRef
		for _, n := range names {
			refs = append(refs, RepoRef{Repo: n})
		}
		return refs
	}
	for _, tc := range []struct {
		name string
		req  CreateRequest
		want string
	}{
		{"no repo", CreateRequest{NoRepo: true, Tool: agents.Claude, ExtraRepos: extras("mobile")}, "without a project"},
		{"no worktree", CreateRequest{Repo: "app", NoWorktree: true, Tool: agents.Claude, ExtraRepos: extras("mobile")}, "needs a worktree in each"},
		{"grok", CreateRequest{Repo: "app", Tool: agents.Grok, ExtraRepos: extras("mobile")}, "several projects need Claude"},
		{"primary again", CreateRequest{Repo: "app", Tool: agents.Claude, ExtraRepos: extras("mobile", "app")}, "app is already the session's main project"},
		{"twice", CreateRequest{Repo: "app", Tool: agents.Claude, ExtraRepos: extras("mobile", "cloud", "mobile")}, "mobile is listed twice"},
		{"unknown", CreateRequest{Repo: "app", Tool: agents.Claude, ExtraRepos: extras("nowhere")}, `unknown repo "nowhere"`},
		{"unnamed", CreateRequest{Repo: "app", Tool: agents.Claude, ExtraRepos: []RepoRef{{Base: "main"}}}, "name each extra project"},
		{"same folder name", CreateRequest{Repo: "app", Tool: agents.Claude, ExtraRepos: extras("App")}, "two of the projects are called App"},
		{"read-only primary again", CreateRequest{Repo: "app", Tool: agents.Claude, Policy: PolicyReadOnly, ExtraRepos: extras("app")}, "already the session's main project"},
	} {
		if _, err := m.Preflight(tc.req); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: preflight error %v, want one containing %q", tc.name, err, tc.want)
		}
		if _, err := m.Create(tc.req); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: create error %v, want one containing %q", tc.name, err, tc.want)
		}
	}
}

// The same repository named by its path counts as the primary named again.
func TestExtraRepoNamedByPathIsThePrimary(t *testing.T) {
	m := managerWithRepos(t, "app")
	cfg, _ := m.store.LoadConfig()
	_, err := m.Preflight(CreateRequest{Repo: "app", Tool: agents.Claude, ExtraRepos: []RepoRef{{Repo: cfg.Repos[0].Path}}})
	if err == nil || !strings.Contains(err.Error(), "already the session's main project") {
		t.Fatalf("error %v", err)
	}
}

// A session's trees are its primary folder first, then its extra ones in order; a session in one
// project has just the one.
func TestTreesListThePrimaryFirst(t *testing.T) {
	one := store.Session{Repo: "app", RepoPath: "/r/app", Branch: "b", BaseBranch: "main", Worktree: "/w/app"}
	if got := Trees(one); len(got) != 1 || got[0] != (store.SessionWorktree{Repo: "app", RepoPath: "/r/app", Branch: "b", BaseBranch: "main", Worktree: "/w/app"}) {
		t.Fatalf("trees %+v", got)
	}
	extra := store.SessionWorktree{Repo: "mobile", RepoPath: "/r/mobile", Branch: "b", Worktree: "/w/mobile"}
	two := one
	two.ExtraWorktrees = []store.SessionWorktree{extra}
	if got := Trees(two); len(got) != 2 || got[0].Repo != "app" || got[1] != extra {
		t.Fatalf("trees %+v", got)
	}
	if got := ExtraDirs(two); !reflect.DeepEqual(got, []string{"/w/mobile"}) {
		t.Fatalf("extra dirs %v", got)
	}
	if got := ExtraDirs(one); len(got) != 0 {
		t.Fatalf("a session in one project has no extra dirs: %v", got)
	}
}
