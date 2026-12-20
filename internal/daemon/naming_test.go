package daemon

import (
	"sync"
	"testing"
	"time"

	"github.com/nickreck/aimessage/internal/sessions"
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
	f := &fakeNamer{name: "Faster search endpoint"}
	w.srv.namer = f.fn
	d := w.createWork(func(r *WorkCreateRequest) { r.Title = "" })
	placeholder := firstWordsOf(d.Work.Objective, 8)
	if d.Work.Title != placeholder {
		t.Fatalf("placeholder title = %q, want %q", d.Work.Title, placeholder)
	}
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
