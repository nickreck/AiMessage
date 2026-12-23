//go:build integration

package daemon

import (
	"sync"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
)

// fakeNamer stands in for the cheap model: it records the prompts it was given and answers
// with name once release is closed (nil release answers at once).
type fakeNamer struct {
	mu      sync.Mutex
	prompts []string
	name    string
	release chan struct{}
}

func (f *fakeNamer) fn(prompt string) string {
	f.mu.Lock()
	f.prompts = append(f.prompts, prompt)
	f.mu.Unlock()
	if f.release != nil {
		<-f.release
	}
	return f.name
}

func (f *fakeNamer) calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.prompts...)
}

func (h *harness) sessionName(id string) string {
	h.t.Helper()
	var row sessions.Row
	h.want(200, "GET", "/v1/sessions/"+id, nil, &row)
	return row.Name
}

func TestUnnamedErrandIsNamedFromItsPrompt(t *testing.T) {
	h := newHarness(t)
	f := &fakeNamer{name: "Add password login"}
	h.srv.namer = f.fn
	var row sessions.Row
	prompt := "let people sign in with a password and remember them for a week"
	h.want(200, "POST", "/v1/sessions", sessions.CreateRequest{NoRepo: true, Tool: "claude", Model: "opus", Prompt: prompt, Role: "quick"}, &row)
	if row.Name != "let people sign in with a" {
		t.Fatalf("placeholder name = %q", row.Name)
	}
	waitFor(t, "the errand to be named", func() bool { return h.sessionName(row.ID) == "Add password login" })
	if got := f.calls(); len(got) != 1 || got[0] != prompt {
		t.Fatalf("namer prompts = %q", got)
	}
}

func TestNamedErrandKeepsItsName(t *testing.T) {
	h := newHarness(t)
	f := &fakeNamer{name: "Model name"}
	h.srv.namer = f.fn
	row := h.newSession("fix the flaky login test") // named "t"
	// Nothing should happen; give a goroutine that wrongly started a moment to show itself.
	time.Sleep(200 * time.Millisecond)
	if got := f.calls(); len(got) != 0 {
		t.Fatalf("namer was called for a named session: %q", got)
	}
	if got := h.sessionName(row.ID); got != "t" {
		t.Fatalf("name = %q, want t", got)
	}
}

func TestOwnerRenameWinsOverModelName(t *testing.T) {
	h := newHarness(t)
	f := &fakeNamer{name: "Model name", release: make(chan struct{})}
	h.srv.namer = f.fn
	var row sessions.Row
	h.want(200, "POST", "/v1/sessions", sessions.CreateRequest{NoRepo: true, Tool: "claude", Model: "opus", Prompt: "do a thing"}, &row)
	waitFor(t, "the namer to be asked", func() bool { return len(f.calls()) == 1 })
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/rename", map[string]string{"name": "Mine"}, nil)
	close(f.release)
	time.Sleep(200 * time.Millisecond)
	if got := h.sessionName(row.ID); got != "Mine" {
		t.Fatalf("name = %q, want the owner's Mine", got)
	}
}

func TestUntitledCommissionIsNamedFromItsObjective(t *testing.T) {
	w := newWorkHarness(t)
	// The namer answers only once the reply has been checked, so the model cannot rename the
	// commission before the reply that must still carry the placeholder.
	f := &fakeNamer{name: "Faster search endpoint", release: make(chan struct{})}
	w.srv.namer = f.fn
	d := w.createWork(func(r *WorkCreateRequest) { r.Title = "" })
	placeholder := firstWordsOf(d.Work.Objective, 8)
	if d.Work.Title != placeholder {
		t.Fatalf("placeholder title = %q, want %q", d.Work.Title, placeholder)
	}
	close(f.release)
	waitFor(t, "the commission to be named", func() bool { return w.detail(d.Work.ID).Work.Title == "Faster search endpoint" })
	waitFor(t, "the master's session to be renamed", func() bool {
		return w.sessionName(d.Work.ManagerSession) == "Plan: Faster search endpoint"
	})
	if got := f.calls(); len(got) != 1 || got[0] != d.Work.Objective {
		t.Fatalf("namer prompts = %q", got)
	}
}

func TestTitledCommissionKeepsItsTitle(t *testing.T) {
	w := newWorkHarness(t)
	f := &fakeNamer{name: "Model name"}
	w.srv.namer = f.fn
	d := w.createWork()
	time.Sleep(200 * time.Millisecond)
	if got := f.calls(); len(got) != 0 {
		t.Fatalf("namer was called for a titled commission: %q", got)
	}
	if got := w.detail(d.Work.ID).Work.Title; got != "Speed up search" {
		t.Fatalf("title = %q", got)
	}
}

func (h *harness) todoTitle(id string) string {
	h.t.Helper()
	td, ok, err := h.srv.findTodo(id)
	if err != nil || !ok {
		h.t.Fatalf("todo %s: %v %v", id, ok, err)
	}
	return td.Title
}

func TestUntitledTodoIsNamedFromItsDescription(t *testing.T) {
	h := newHarness(t)
	f := &fakeNamer{name: "Dark mode toggle"}
	h.srv.namer = f.fn
	evs, unsub := h.srv.bus.Subscribe()
	t.Cleanup(unsub)
	var td store.Todo
	notes := "add a toggle in settings so people can switch the app to a dark theme"
	h.want(200, "POST", "/v1/todos", store.Todo{Notes: notes}, &td)
	if td.Title != "add a toggle in settings so" {
		t.Fatalf("placeholder title = %q", td.Title)
	}
	waitFor(t, "the to-do to be named", func() bool { return h.todoTitle(td.ID) == "Dark mode toggle" })
	if got := f.calls(); len(got) != 1 || got[0] != notes {
		t.Fatalf("namer prompts = %q", got)
	}
	deadline := time.After(15 * time.Second)
	for {
		select {
		case ev := <-evs:
			if ev.Type == "todos" {
				return
			}
		case <-deadline:
			t.Fatal("no todos event after naming")
		}
	}
}

func TestTodoPromptWinsOverNotesForNaming(t *testing.T) {
	h := newHarness(t)
	f := &fakeNamer{name: "Named"}
	h.srv.namer = f.fn
	var td store.Todo
	h.want(200, "POST", "/v1/todos", store.Todo{Prompt: "the prompt", Notes: "the notes"}, &td)
	waitFor(t, "the to-do to be named", func() bool { return h.todoTitle(td.ID) == "Named" })
	if got := f.calls(); len(got) != 1 || got[0] != "the prompt" {
		t.Fatalf("namer prompts = %q", got)
	}
}

func TestTitledTodoKeepsItsTitle(t *testing.T) {
	h := newHarness(t)
	f := &fakeNamer{name: "Model name"}
	h.srv.namer = f.fn
	var td store.Todo
	h.want(200, "POST", "/v1/todos", store.Todo{Title: "Mine", Notes: "some description"}, &td)
	h.want(200, "POST", "/v1/todos/"+td.ID, map[string]any{"notes": "a new description"}, nil)
	time.Sleep(200 * time.Millisecond)
	if got := f.calls(); len(got) != 0 {
		t.Fatalf("namer was called for a titled to-do: %q", got)
	}
	if got := h.todoTitle(td.ID); got != "Mine" {
		t.Fatalf("title = %q", got)
	}
}

func TestClearingATodoTitleRenamesItFromTheDescription(t *testing.T) {
	h := newHarness(t)
	f := &fakeNamer{name: "Faster search"}
	h.srv.namer = f.fn
	var td store.Todo
	h.want(200, "POST", "/v1/todos", store.Todo{Title: "Old", Notes: "old", Prompt: "old prompt"}, &td)
	// What the app's edit sheet sends when the description changes.
	h.want(200, "POST", "/v1/todos/"+td.ID, map[string]any{"title": "", "prompt": "", "notes": "make search faster"}, nil)
	waitFor(t, "the to-do to be renamed", func() bool { return h.todoTitle(td.ID) == "Faster search" })
	if got := f.calls(); len(got) != 1 || got[0] != "make search faster" {
		t.Fatalf("namer prompts = %q", got)
	}
}

func TestOwnerTodoTitleWinsOverModelName(t *testing.T) {
	h := newHarness(t)
	f := &fakeNamer{name: "Model name", release: make(chan struct{})}
	h.srv.namer = f.fn
	var td store.Todo
	h.want(200, "POST", "/v1/todos", store.Todo{Notes: "do a thing"}, &td)
	waitFor(t, "the namer to be asked", func() bool { return len(f.calls()) == 1 })
	h.want(200, "POST", "/v1/todos/"+td.ID, map[string]any{"title": "Mine"}, nil)
	close(f.release)
	time.Sleep(200 * time.Millisecond)
	if got := h.todoTitle(td.ID); got != "Mine" {
		t.Fatalf("title = %q, want the owner's Mine", got)
	}
}

func TestTodoNeedsATitleOrADescription(t *testing.T) {
	h := newHarness(t)
	h.want(400, "POST", "/v1/todos", store.Todo{}, nil)
	var td store.Todo
	h.want(200, "POST", "/v1/todos", store.Todo{Title: "x"}, &td)
	h.want(400, "POST", "/v1/todos/"+td.ID, map[string]any{"title": " "}, nil)
}
