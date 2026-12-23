//go:build integration

package daemon

import (
	"fmt"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/work"
)

// runningWork is a work item at free rein whose worker has started: its ids.
func (w *workHarness) runningWork() (id, mgr, wid string) {
	w.t.Helper()
	id, mgr = w.handOff(1)
	return id, mgr, w.waitWorker(id).ID
}

// openItem finds an open owner item of the given data.kind.
func (w *workHarness) openItem(id, kind string) (store.WorkEntry, bool) {
	w.t.Helper()
	for _, it := range w.detail(id).OpenItems {
		if it.Data["kind"] == kind {
			return it, true
		}
	}
	return store.WorkEntry{}, false
}

// tripLoop adds finished rounds to the ledger until the loop guard pauses the work.
func (w *workHarness) tripLoop(id string) {
	w.t.Helper()
	w.pump("the loop guard pauses the work", func() bool {
		_, _, _ = w.srv.store.AppendEntry(store.WorkEntry{WorkID: id, Kind: work.KindWorkerIdle, FromRole: work.RoleSystem, ToRole: work.RoleManager,
			Title: "The worker stopped", Body: "idle", IdemKey: fmt.Sprintf("hround-%s-%d", id, time.Now().UnixNano())})
		return w.detail(id).Work.Paused
	})
}

func TestLoopGuardPausesAndTheOwnerContinuesRedirectsOrCancels(t *testing.T) {
	w := newWorkHarness(t)
	w.want(200, "POST", "/v1/settings", SettingRequest{Key: "work_loop_rounds", Value: "2"}, nil)
	id, mgr, wid := w.runningWork()

	// Continue: resumes, and counting starts again.
	w.tripLoop(id)
	var stalled *store.WorkEntry
	for _, e := range w.entriesOf(id) {
		if e.Kind == work.KindStalled && e.Data["cause"] == "loop" {
			e := e
			stalled = &e
		}
	}
	if stalled == nil || stalled.Data["rounds"] == nil {
		t.Fatalf("a stalled entry with cause loop: %+v", w.entriesOf(id))
	}
	q, ok := w.openItem(id, "loop_guard")
	if !ok {
		t.Fatal("the owner has a question")
	}
	var d WorkDetail
	w.want(200, "POST", "/v1/work/"+id+"/answer", WorkAnswerRequest{Entry: q.ID, Text: "Continue"}, &d)
	if d.Work.Paused {
		t.Fatal("continue resumes")
	}
	if _, ok := w.openItem(id, "loop_guard"); ok {
		t.Fatal("answered")
	}
	w.want(409, "POST", "/v1/work/"+id+"/answer", WorkAnswerRequest{Entry: q.ID, Text: "Continue"}, nil) // answering twice

	// Redirect: the manager receives the words as the owner's directive.
	w.tripLoop(id)
	q, _ = w.openItem(id, "loop_guard")
	w.want(200, "POST", "/v1/work/"+id+"/answer", WorkAnswerRequest{Entry: q.ID, Text: "Redirect: ship the parser before the cache"}, &d)
	if d.Work.Paused {
		t.Fatal("redirect resumes")
	}
	w.pump("the manager hears the redirection", func() bool { return w.delivered("ship the parser before the cache") >= 1 })

	// Cancel the work.
	w.tripLoop(id)
	q, _ = w.openItem(id, "loop_guard")
	w.want(200, "POST", "/v1/work/"+id+"/answer", WorkAnswerRequest{Entry: q.ID, Text: "Cancel the work"}, &d)
	if d.Work.Phase != "cancelled" || !d.Work.Closed {
		t.Fatalf("%+v", d.Work)
	}
	for _, sid := range []string{mgr, wid} {
		if row, err := w.srv.sess.Get(sid); err != nil || !row.Closed {
			t.Fatalf("session %s closed: %+v %v", sid, row.Closed, err)
		}
	}
}
