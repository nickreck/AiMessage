//go:build integration

package daemon

import (
	"testing"

	"github.com/nickreck/guild/internal/agents"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
)

// A session that was created as the work was cancelled has no ledger entry, so the cancel finds it
// through the work item's id on the session record.
func TestCancelClosesASessionTheLedgerNeverHeardOf(t *testing.T) {
	w := newWorkHarness(t)
	id, _, _ := w.runningWork()
	stray, err := w.srv.startSession(sessions.CreateRequest{Name: "stray", Repo: w.repo, Tool: agents.Claude, Role: sessions.RoleWorker,
		WorkID: id, Mode: sessions.ModeChat, Prompt: "x"})
	if err != nil {
		t.Fatal(err)
	}
	w.want(200, "POST", "/v1/work/"+id+"/cancel", nil, nil)
	if row, err := w.srv.sess.Get(stray.ID); err != nil || !row.Closed {
		t.Fatalf("the stray session keeps running after the cancel: %+v %v", row.Session, err)
	}
}

// On boot, sessions of a work item that is closed are closed again: Restore brought them back, and
// the orchestrator no longer looks after a closed item.
func TestBootClosesSessionsOfAClosedWorkItem(t *testing.T) {
	w := newWorkHarness(t)
	id, mgr, wid := w.runningWork()
	w.waitWorkerLaunches(1) // the row exists before its launch is logged; closing first can race the launch
	if _, err := w.srv.store.UpdateWork(id, func(x *store.Work) error { x.Closed = true; x.Phase = "cancelled"; return nil }); err != nil {
		t.Fatal(err)
	}
	w.srv.sweepClosedWorkSessions()
	for _, sid := range []string{mgr, wid} {
		if row, err := w.srv.sess.Get(sid); err != nil || !row.Closed {
			t.Fatalf("session %s of the closed work item is still open: %+v %v", sid, row.Session, err)
		}
	}
}
