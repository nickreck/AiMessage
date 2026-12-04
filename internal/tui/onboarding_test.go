package tui

import (
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/nickreck/agentctl/internal/config"
	"github.com/nickreck/agentctl/internal/doctor"
)

func TestWizardWelcomeAdvances(t *testing.T) {
	m := newTestModel(t)
	if m.screen != screenSetup || m.setupStep != 0 {
		t.Fatalf("screen %d step %d", m.screen, m.setupStep)
	}
	next, _ := m.Update(enterKey())
	got := next.(Model)
	if got.setupStep != 1 {
		t.Fatalf("step %d", got.setupStep)
	}
	if got.View() == "" {
		t.Fatal("empty view")
	}
}

func TestRepoCheckAdvancesToTools(t *testing.T) {
	m := newTestModel(t)
	m.setupStep = 1
	m.repoSeq = 4
	m.advanceRepo = true
	next, cmd := m.Update(repoCheckMsg{seq: 4, path: m.paths.Root, count: 2})
	got := next.(Model)
	if got.setupStep != 2 || got.settings.ReposDir != m.paths.Root {
		t.Fatalf("step %d dir %s", got.setupStep, got.settings.ReposDir)
	}
	if cmd == nil {
		t.Fatal("expected tool inspection")
	}
}

func TestToolsContinueBlockedUntilReady(t *testing.T) {
	m := newTestModel(t)
	m.setupStep = 2
	m.checks = []doctor.Check{{Name: "tmux", Required: true, Install: []string{"brew", "install", "tmux"}}}
	m.checkCursor = len(m.checks)
	next, _ := m.Update(enterKey())
	got := next.(Model)
	if got.setupStep != 2 || got.err == "" {
		t.Fatalf("step %d err %q", got.setupStep, got.err)
	}
	got.checkCursor = len(got.checks) + 1
	next, cmd := got.Update(enterKey())
	got = next.(Model)
	if got.setupStep != 3 || cmd == nil {
		t.Fatalf("step %d cmd %v", got.setupStep, cmd)
	}
}

func TestWizardHasNoAgentStep(t *testing.T) {
	for _, title := range setupTitles {
		if strings.Contains(strings.ToLower(title), "agent") {
			t.Fatalf("setup still has an agent step: %v", setupTitles)
		}
	}
	m := newTestModel(t)
	m.setupStep = stepLogins
	m.loginCursor = len(m.logins)
	next, _ := m.Update(enterKey())
	if got := next.(Model); got.setupStep != stepControls {
		t.Fatalf("step %d", got.setupStep)
	}
}

func TestWizardSummarySaves(t *testing.T) {
	m := newTestModel(t)
	m.setupStep = stepReview
	m.settings.DefaultProvider = "claude"
	m.settings.DefaultModel = "opus"
	m.reposAbs = m.paths.Root
	m.presetCursor = 1
	next, _ := m.Update(enterKey())
	got := next.(Model)
	if got.screen != screenDash || !got.settings.SetupComplete || got.keys.Preset != "simple" {
		t.Fatalf("screen %d complete %v preset %s", got.screen, got.settings.SetupComplete, got.keys.Preset)
	}
	loaded, err := config.LoadSettings(m.paths)
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.SetupComplete || loaded.DefaultModel != "opus" || loaded.Preset != "simple" || loaded.ReposDir != m.paths.Root {
		t.Fatalf("saved %+v", loaded)
	}
}

func TestHelpAndQuitStayOnDashboard(t *testing.T) {
	m := newTestModel(t)
	m.screen = screenDash
	m.settings.SetupComplete = true
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'?'}})
	got := next.(Model)
	if !got.helpOpen {
		t.Fatal("help did not open")
	}
	view := got.View()
	if !strings.Contains(view, "Dashboard") {
		t.Fatalf("help view = %q", view)
	}
}

func newTestModel(t *testing.T) Model {
	t.Helper()
	root := t.TempDir()
	paths := config.Paths{Root: root, Settings: filepath.Join(root, "settings.json")}
	m := New(nil, paths, config.Settings{}, true)
	m.width = 100
	m.height = 40
	return m
}

func enterKey() tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyEnter} }
