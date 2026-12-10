package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/nickreck/agentctl/internal/session"
	"github.com/nickreck/agentctl/internal/store"
)

func TestDashboardVimMotions(t *testing.T) {
	m := newTestModel(t)
	m.screen = screenDash
	m.views = make([]session.View, 5)
	for i := range m.views {
		m.views[i].Session.Name = fmt.Sprintf("s%d", i)
		m.views[i].Session.Status = store.StatusCompleted
	}
	m = feed(t, m, typeText("j"), typeText("j"))
	if m.cursor != 2 {
		t.Fatalf("cursor %d", m.cursor)
	}
	m = feed(t, m, typeText("G"))
	if m.cursor != 4 {
		t.Fatalf("bottom cursor %d", m.cursor)
	}
	m = feed(t, m, typeText("g"), typeText("g"))
	if m.cursor != 0 {
		t.Fatalf("top cursor %d", m.cursor)
	}
	m = feed(t, m, tea.KeyMsg{Type: tea.KeyCtrlD})
	if m.cursor == 0 {
		t.Fatal("ctrl+d did not move")
	}
	m = feed(t, m, typeText("l"))
	if m.screen != screenDash || !strings.Contains(m.notice, "not running") {
		t.Fatalf("screen %d notice %q", m.screen, m.notice)
	}
}

func TestSimplePresetIgnoresVimLetters(t *testing.T) {
	m := newTestModel(t)
	m.screen = screenDash
	m.keys = NewKeyMap("simple")
	m.views = make([]session.View, 3)
	m = feed(t, m, typeText("j"), typeText("G"))
	if m.cursor != 0 {
		t.Fatalf("cursor %d", m.cursor)
	}
}

func TestRepoListMovesWithJAndSearchesWithG(t *testing.T) {
	m := createModel(t)
	m.form.loadingRepos = false
	m.form.repoDD.items = []ddItem{
		{label: "alpha", value: "/a"},
		{label: "beta", value: "/b"},
		{label: "gamma", value: "/c"},
	}
	m.form.repoDD.clampCursor()
	m = feed(t, m, typeText("j"))
	item, ok := m.form.repoDD.current()
	if !ok || item.label != "beta" || m.form.repoDD.filter != "" {
		t.Fatalf("item %+v ok %v filter %q", item, ok, m.form.repoDD.filter)
	}
	m = feed(t, m, typeText("g"))
	if m.form.repoDD.filter != "g" {
		t.Fatalf("filter %q", m.form.repoDD.filter)
	}
}

func TestSessionNormalScrollsAndInsertTypes(t *testing.T) {
	m := newTestModel(t)
	m.screen = screenSession
	m.stack = []screen{screenDash}
	m.composing = false
	m.vp.Width = 20
	m.vp.Height = 5
	var b strings.Builder
	for i := 0; i < 30; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	m.vp.SetContent(b.String())
	m.vp.GotoTop()
	m.follow = false
	m = feed(t, m, typeText("j"))
	if m.vp.YOffset != 1 {
		t.Fatalf("offset %d", m.vp.YOffset)
	}
	m = feed(t, m, typeText("G"))
	if !m.vp.AtBottom() {
		t.Fatal("G did not reach the bottom")
	}
	m = feed(t, m, typeText("i"), typeText("j"))
	if !m.composing || m.input.Value() != "j" {
		t.Fatalf("composing %v value %q", m.composing, m.input.Value())
	}
	m = feed(t, m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.composing || m.screen != screenSession || m.input.Value() != "j" {
		t.Fatalf("after esc composing %v screen %d value %q", m.composing, m.screen, m.input.Value())
	}
	m = feed(t, m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.screen != screenDash {
		t.Fatalf("screen %d", m.screen)
	}
}

func TestSessionTerminalUsesAppChrome(t *testing.T) {
	m := newTestModel(t)
	m.screen = screenSession
	m.composing = true
	m.current.Session.Name = "login"
	m.current.Session.Status = store.StatusRunning
	m.vp.Width = 40
	m.vp.Height = 5
	m.vp.SetContent("hello from the agent")
	view := m.View()
	for _, want := range []string{"terminal", "INSERT", "live"} {
		if !strings.Contains(view, want) {
			t.Fatalf("missing %q", want)
		}
	}
	m.composing = false
	view = m.View()
	if !strings.Contains(view, "NORMAL") || strings.Contains(view, "INSERT") {
		t.Fatal("normal mode chrome missing")
	}
}
