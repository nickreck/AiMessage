package sessions

import (
	"testing"

	"github.com/nickreck/aimessage/internal/store"
)

func TestEffectiveFollowsHookState(t *testing.T) {
	for _, tc := range []struct{ hook, want string }{
		{StatusWorking, StatusWorking},
		{StatusWaiting, StatusWaiting},
		{StatusApproval, StatusApproval},
	} {
		lv := &live{rec: store.Session{HookState: tc.hook}}
		if got, src := effective(lv); got != tc.want || src != "hook" {
			t.Errorf("%s: got %s/%s", tc.hook, got, src)
		}
	}
	lv := &live{rec: store.Session{Status: StatusWaiting, StatusSource: "x"}}
	if got, _ := effective(lv); got != StatusWaiting {
		t.Errorf("no hook state should keep the current status, got %s", got)
	}
}

func TestSetStateTransitions(t *testing.T) {
	st, err := store.Open(t.TempDir() + "/a.db")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.SaveSession(store.Session{ID: "s1", Status: StatusWaiting}); err != nil {
		t.Fatal(err)
	}
	m := &Manager{store: st, live: map[string]*live{}}
	for _, state := range []string{StatusWorking, StatusWaiting} {
		if err := m.SetState("s1", state); err != nil {
			t.Fatal(err)
		}
		rec, _ := st.GetSession("s1")
		if rec.Status != state || rec.HookState != state || rec.StatusSource != "hook" {
			t.Fatalf("after %s: %+v", state, rec)
		}
	}
	if err := m.SetState("s1", "bogus"); err == nil {
		t.Fatal("expected error for unknown state")
	}
}

func TestWorkingHoldsBackWaitingUntilSettled(t *testing.T) {
	lv := &live{rec: store.Session{Status: StatusWorking, HookState: StatusWaiting}}
	m := &Manager{live: map[string]*live{"s": lv}}
	st, err := store.Open(t.TempDir() + "/a.db")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	m.store = st
	if err := m.SetState("s", StatusWaiting); err != nil {
		t.Fatal(err)
	}
	if lv.rec.Status != StatusWorking {
		t.Fatalf("hook must not flip working to waiting at once, got %s", lv.rec.Status)
	}
}
