//go:build integration

package daemon

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCancelClosesBothSessionsKeepsTheWorkersUnmergedWork(t *testing.T) {
	w := newWorkHarness(t)
	id, mgr, wid := w.runningWork()
	wrow, _ := w.srv.sess.Get(wid)
	mrow, _ := w.srv.sess.Get(mgr)
	if err := os.WriteFile(filepath.Join(wrow.Worktree, "wip.txt"), []byte("unfinished"), 0o644); err != nil {
		t.Fatal(err)
	}
	w.mustTool(mgr, "ask_owner", map[string]any{"questions": []any{"Which?"}, "context": "c"}, "")
	var d WorkDetail
	w.want(200, "POST", "/v1/work/"+id+"/cancel", nil, &d)
	if d.Work.Phase != "cancelled" || !d.Work.Closed || d.NeedsYou != 0 {
		t.Fatalf("every open item is resolved: %+v", d)
	}
	for _, sid := range []string{mgr, wid} {
		if row, err := w.srv.sess.Get(sid); err != nil || !row.Closed {
			t.Fatalf("%s closed: %v", sid, err)
		}
	}
	if _, err := os.Stat(mrow.Worktree); !os.IsNotExist(err) {
		t.Fatal("the manager's scratch tree is force-removed")
	}
	if _, err := os.Stat(filepath.Join(wrow.Worktree, "wip.txt")); err != nil {
		t.Fatalf("the ordinary close keeps a worktree that holds uncommitted work: %v", err)
	}
	w.want(409, "POST", "/v1/work/"+id+"/pause", nil, nil)
	w.want(409, "POST", "/v1/work/"+id+"/cap", WorkCapRequest{USD: 3}, nil)
	w.want(200, "POST", "/v1/work/"+id+"/cancel", nil, nil)
}

func TestPausedWorkStaysPausedAcrossADaemonRestart(t *testing.T) {
	w := newWorkHarness(t)
	id, mgr, wid := w.runningWork()
	w.want(200, "POST", "/v1/work/"+id+"/pause", nil, nil)
	w.want(200, "POST", "/v1/work/"+id+"/pause", nil, nil) // idempotent
	w.restart(t, mgr, wid)
	for i := 0; i < 3; i++ {
		w.pump("tick", func() bool { return true })
	}
	if d := w.detail(id); !d.Work.Paused {
		t.Fatal("restoring sessions does not resume a paused work item")
	}
	w.want(200, "POST", "/v1/work/"+id+"/resume", nil, nil)
	w.want(200, "POST", "/v1/work/"+id+"/resume", nil, nil)
	if d := w.detail(id); d.Work.Paused {
		t.Fatal("resumed")
	}
}
