package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/nickreck/agentctl/internal/gitx"
	"github.com/nickreck/agentctl/internal/provider"
)

func createModel(t *testing.T) Model {
	m := newTestModel(t)
	m.screen = screenCreate
	m.settings.SetupComplete = true
	m.form = form{focus: fieldRepo, loadingRepos: true, loadingModels: true, errs: map[fieldID]string{}}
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

func TestCatalogListsEveryAgentsModels(t *testing.T) {
	m := createModel(t)
	m.settings.DefaultProvider = "grok"
	m.settings.DefaultModel = "grok-4.5"
	m = feed(t, m, catalogMsg{groups: []modelGroup{
		{id: "claude", name: "Claude Code", found: provider.Discovery{Models: []string{"fable", "opus"}, Manual: true}},
		{id: "grok", name: "Grok Build", found: provider.Discovery{Models: []string{"grok-4.7", "grok-4.5"}, Default: "grok-4.7"}},
	}})
	if m.form.provider != "grok" || m.form.model != "grok-4.5" {
		t.Fatalf("preselected %s/%s", m.form.provider, m.form.model)
	}
	var labels []string
	for _, item := range m.form.modelDD.items {
		labels = append(labels, item.label)
	}
	joined := strings.Join(labels, ",")
	for _, want := range []string{"Claude Code", "fable", "opus", "Other Claude Code model…", "Grok Build", "grok-4.7", "grok-4.5"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in %s", want, joined)
		}
	}
}

func TestMissingAgentShowsNoModels(t *testing.T) {
	dd := buildCatalog([]modelGroup{{id: "grok", name: "Grok Build", found: provider.Discovery{Missing: true}}})
	if len(dd.items) != 1 || dd.items[0].kind != itemHeader || !strings.Contains(dd.items[0].detail, "not installed") {
		t.Fatalf("items = %+v", dd.items)
	}
}

func TestPickingModelFromDropdown(t *testing.T) {
	m := createModel(t)
	m = feed(t, m, catalogMsg{groups: []modelGroup{
		{id: "claude", name: "Claude Code", found: provider.Discovery{Models: []string{"fable", "opus"}, Manual: true}},
	}})
	m.form.focus = fieldModel
	m = feed(t, m, enterKey())
	if !m.form.modelDD.open {
		t.Fatal("dropdown did not open")
	}
	m = feed(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("op")}, enterKey())
	if m.form.model != "opus" || m.form.provider != "claude" || m.form.modelDD.open {
		t.Fatalf("picked %s/%s open=%v", m.form.provider, m.form.model, m.form.modelDD.open)
	}
	if !strings.Contains(m.View(), "opus") {
		t.Fatal("view does not show the chosen model")
	}
}

func TestBranchesPreselectDefault(t *testing.T) {
	m := createModel(t)
	m = feed(t, m, branchesMsg{path: "/tmp/repo", branches: []gitx.Branch{{Name: "feature"}, {Name: "main", IsDefault: true}}})
	if m.form.branch.Name != "main" || m.form.repoPath != "/tmp/repo" {
		t.Fatalf("branch %+v path %s", m.form.branch, m.form.repoPath)
	}
	for _, id := range (&m.form).fields() {
		if id == fieldMode {
			t.Fatal("default branch should not ask how to use it")
		}
	}
}

func TestSubmitValidatesFields(t *testing.T) {
	m := createModel(t)
	m.form.focus = fieldSubmit
	m = feed(t, m, enterKey())
	if m.form.errs[fieldRepo] == "" || m.form.focus != fieldRepo {
		t.Fatalf("errs %+v focus %d", m.form.errs, m.form.focus)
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
