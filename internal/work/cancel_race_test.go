//go:build integration

package work

import (
	"sync"
	"testing"
	"time"
)

// cancelDuringStart runs one reconcile and cancels the work item while a session of the given kind
// (builder, reviewer or worker) is being created, then lets the creation finish.
func (f *orchFixture) cancelDuringStart(t *testing.T, kind string) {
	t.Helper()
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	f.agents.gmu.Lock()
	f.agents.onStart = func(k string) {
		if k != kind {
			return
		}
		once.Do(func() {
			close(entered)
			<-release
		})
	}
	f.agents.gmu.Unlock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.orch.Reconcile("w1")
	}()
	select {
	case <-entered:
	case <-time.After(15 * time.Second):
		t.Fatalf("no %s was started", kind)
	}
	if _, err := f.svc.Finish("w1", true); err != nil {
		t.Fatal(err)
	}
	close(release)
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("the reconcile did not finish")
	}
}

func (f *orchFixture) closedSessions() []string {
	f.agents.mu.Lock()
	defer f.agents.mu.Unlock()
	return append([]string(nil), f.agents.closed...)
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// A builder created after the work was cancelled is closed at once: nothing else would ever find it.
func TestBuilderStartedWhileTheWorkIsCancelledIsClosed(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil})
	f.cancelDuringStart(t, "builder")
	sid := f.piece(t, "a").SessionID
	if sid == "" {
		t.Fatal("setup: the piece was claimed")
	}
	if !contains(f.closedSessions(), sid) {
		t.Fatalf("the builder %s that started during the cancel keeps running (closed: %v)", sid, f.closedSessions())
	}
}

func TestReviewerStartedWhileTheWorkIsCancelledIsClosed(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil})
	f.orch.Reconcile("w1")
	f.builder(t, "a", "report_done", map[string]any{"summary": "x"})
	f.cancelDuringStart(t, "reviewer")
	sid := f.piece(t, "a").ReviewerSession
	if sid == "" {
		t.Fatal("setup: the reviewer was claimed")
	}
	if !contains(f.closedSessions(), sid) {
		t.Fatalf("the reviewer %s that started during the cancel keeps running (closed: %v)", sid, f.closedSessions())
	}
}

func TestWorkerStartedWhileTheWorkIsCancelledIsClosed(t *testing.T) {
	f := newOrch(t)
	f.readyWork(t)
	f.cancelDuringStart(t, "worker")
	w, _ := f.st.GetWork("w1")
	if w.WorkerSession == "" {
		t.Fatal("setup: the worker was claimed")
	}
	if !contains(f.closedSessions(), w.WorkerSession) {
		t.Fatalf("the worker %s that started during the cancel keeps running (closed: %v)", w.WorkerSession, f.closedSessions())
	}
}
