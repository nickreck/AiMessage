package tui

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/nickreck/agentctl/internal/gitx"
	"github.com/nickreck/agentctl/internal/provider"
	"github.com/nickreck/agentctl/internal/session"
	"github.com/nickreck/agentctl/internal/store"
)

func createModel(t *testing.T) Model {
	m := newTestModel(t)
	m.screen = screenCreate
	m.settings.SetupComplete = true
	m.form = form{step: stepRepo, loadingRepos: true, loadingModels: true, errs: map[fieldID]string{}}
	return m
}

func feed(t *testing.T, m Model, msgs ...tea.Msg) Model {
	t.Helper()
	for _, msg := range msgs {
		next, _ := m.Update(msg)
		m = next.(Model)
	}
	return m
}

func typeText(s string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)} }

var signedIn = provider.AuthResult{Status: provider.AuthLoggedIn}

func TestCatalogListsSignedInAgents(t *testing.T) {
	m := createModel(t)
	m.settings.DefaultProvider = "grok"
	m.settings.DefaultModel = "grok-4.5"
	m = feed(t, m, catalogMsg{groups: []modelGroup{
		{id: "claude", name: "Claude Code", auth: signedIn, found: provider.Discovery{Models: []string{"opus"}, Manual: true}},
		{id: "grok", name: "Grok Build", auth: signedIn, found: provider.Discovery{
			Models: []string{"grok-4.7", "grok-4.5"}, Default: "grok-4.7",
			Labels: map[string]string{"grok-4.7": "Grok 4.7"}, Details: map[string]string{"grok-4.7": "frontier"},
		}},
	}})
	if m.form.provider != "grok" || m.form.model != "grok-4.5" {
		t.Fatalf("preselected %s/%s", m.form.provider, m.form.model)
	}
	var lines []string
	for _, item := range m.form.modelDD.items {
		lines = append(lines, item.label+" "+item.detail)
	}
	joined := strings.Join(lines, "\n")
	for _, want := range []string{"Claude Code", "opus", "Other Claude Code model…", "Grok 4.7 grok-4.7  ·  default  ·  frontier", "grok-4.5"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in\n%s", want, joined)
		}
	}
}

func TestSignedOutAndMissingAgentsAreHidden(t *testing.T) {
	dd, hidden := buildCatalog([]modelGroup{
		{id: "claude", name: "Claude Code", auth: provider.AuthResult{Status: provider.AuthLoggedOut}, found: provider.Discovery{Models: []string{"opus"}, Manual: true}},
		{id: "other", name: "Other CLI", found: provider.Discovery{Missing: true}},
		{id: "grok", name: "Grok Build", auth: signedIn, found: provider.Discovery{Models: []string{"grok-4.7"}}},
	})
	for _, item := range dd.items {
		if item.group == "claude" || item.group == "other" {
			t.Fatalf("hidden agent listed: %+v", item)
		}
	}
	if strings.Join(hidden, ", ") != "Claude Code is not signed in, Other CLI is not installed" {
		t.Fatalf("hidden = %v", hidden)
	}
}

type idOnly struct{ id string }

func (p idOnly) ID() string   { return p.id }
func (p idOnly) Name() string { return p.id }
func (idOnly) Discover(context.Context) (provider.Discovery, error) {
	return provider.Discovery{}, nil
}
func (idOnly) Auth(context.Context) (provider.AuthResult, error) { return provider.AuthResult{}, nil }
func (idOnly) Command(string, string, string, string) (provider.Command, error) {
	return provider.Command{}, nil
}
func (idOnly) ParseLine(string, string) []provider.Event { return nil }
func (idOnly) CollectUsage(context.Context, provider.UsageInput) (provider.UsageResult, error) {
	return provider.UsageResult{}, nil
}

func TestModelListSkipsGrok(t *testing.T) {
	got := selectableProviders([]provider.Provider{idOnly{"cursor"}, idOnly{"grok"}, idOnly{"claude"}})
	var ids []string
	for _, p := range got {
		ids = append(ids, p.ID())
	}
	if strings.Join(ids, ",") != "cursor,claude" {
		t.Fatalf("providers = %v", ids)
	}
}

func TestSignedOutAgentOffersSignIn(t *testing.T) {
	dd, _ := buildCatalog([]modelGroup{
		{id: "cursor", name: "Cursor Agent", auth: provider.AuthResult{Status: provider.AuthLoggedOut, Login: []string{"cursor-agent", "login"}}},
	})
	var found ddItem
	for _, item := range dd.items {
		if strings.HasPrefix(item.value, loginPrefix) {
			found = item
		}
	}
	if found.label != "Sign in to Cursor Agent…" || found.value != loginValue([]string{"cursor-agent", "login"}) {
		t.Fatalf("items = %+v", dd.items)
	}
}

func TestRepoStepFiltersAndAdvances(t *testing.T) {
	m := createModel(t)
	m = feed(t, m, reposMsg{repos: []gitx.Repository{{Root: "/r/alpha", Name: "alpha"}, {Root: "/r/beta", Name: "beta"}}})
	m = feed(t, m, typeText("bet"))
	if item, _ := m.form.repoDD.current(); item.value != "/r/beta" {
		t.Fatalf("cursor on %+v", item)
	}
	m = feed(t, m, enterKey())
	if m.form.step != stepDetails || m.form.focus != fieldName || m.form.repoName != "beta" {
		t.Fatalf("step %d focus %d repo %q", m.form.step, m.form.focus, m.form.repoName)
	}
	m = feed(t, m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.form.step != stepRepo || m.screen != screenCreate {
		t.Fatalf("esc should return to the repository step, got step %d screen %d", m.form.step, m.screen)
	}
}

func TestPickingModelFromList(t *testing.T) {
	m := createModel(t)
	m.form.step = stepDetails
	m = feed(t, m, catalogMsg{groups: []modelGroup{
		{id: "claude", name: "Claude Code", auth: signedIn, found: provider.Discovery{Models: []string{"fable", "opus"}, Manual: true}},
	}})
	m.form.focus = fieldModel
	m = feed(t, m, enterKey())
	if !m.form.picking {
		t.Fatal("model list did not open")
	}
	m = feed(t, m, typeText("op"), enterKey())
	if m.form.model != "opus" || m.form.provider != "claude" || m.form.picking {
		t.Fatalf("picked %s/%s picking=%v", m.form.provider, m.form.model, m.form.picking)
	}
	if !strings.Contains(m.View(), "opus") {
		t.Fatal("view does not show the chosen model")
	}
}

func TestBranchesDefaultToNewBranchFromDefault(t *testing.T) {
	m := createModel(t)
	m.form.step = stepDetails
	m = feed(t, m, branchesMsg{path: "/tmp/repo", branches: []gitx.Branch{{Name: "feature"}, {Name: "main", IsDefault: true}}})
	if m.form.branch.Name != "main" || m.form.useExist || m.form.repoPath != "/tmp/repo" {
		t.Fatalf("branch %+v existing %v path %s", m.form.branch, m.form.useExist, m.form.repoPath)
	}
	m.chooseBranch(branchValue(true, "feature"))
	if m.form.branch.Name != "feature" || !m.form.useExist {
		t.Fatalf("branch %+v existing %v", m.form.branch, m.form.useExist)
	}
}

func TestEnterOnNameValidates(t *testing.T) {
	m := createModel(t)
	m.form.step = stepDetails
	m.form.focus = fieldName
	m.form.repoPath = "/tmp/repo"
	m.form.loadingModels = false
	m = feed(t, m, enterKey())
	if m.form.errs[fieldName] == "" || m.form.submitting {
		t.Fatalf("errs %+v submitting %v", m.form.errs, m.form.submitting)
	}
}

func TestCloseWorkingAsksFirst(t *testing.T) {
	m := createModel(t)
	m.screen = screenDash
	m.views = []session.View{{Session: store.Session{ID: "a", Name: "login", Status: store.StatusRunning}}}
	m = feed(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})
	if m.confirm == nil || !strings.Contains(m.confirm.prompt, "still working") {
		t.Fatalf("confirm = %+v", m.confirm)
	}
}

func TestCloseStoppedDoesNothing(t *testing.T) {
	m := createModel(t)
	m.screen = screenDash
	m.views = []session.View{{Session: store.Session{Name: "old", Status: store.StatusCompleted}}}
	m = feed(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})
	if m.confirm != nil || !strings.Contains(m.notice, "not running") {
		t.Fatalf("confirm %+v notice %q", m.confirm, m.notice)
	}
}

func TestSummarizeGit(t *testing.T) {
	got := summarizeGit("## agent/x...origin/agent/x [ahead 2]\n M a.go\n?? b.go")
	if got != "2 changed files, 2 commits not pushed" {
		t.Fatalf("got %q", got)
	}
	if summarizeGit("clean") != "no changes" {
		t.Fatal("clean")
	}
}
