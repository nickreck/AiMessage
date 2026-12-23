//go:build integration

package cloud

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/cloud/cloudtest"
	"github.com/nickreck/guild/internal/cloud/wire"
)

// fakePusher records the notifications it is given, and says a token is gone when told to.
type fakePusher struct {
	mu   sync.Mutex
	sent []Notification
	gone map[string]bool
}

func (p *fakePusher) Push(_ context.Context, n Notification) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sent = append(p.sent, n)
	if p.gone[n.Token] {
		return fmt.Errorf("apns said 410: %w", ErrDeviceGone)
	}
	return nil
}

func (p *fakePusher) setGone(token string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.gone[token] = true
}

func (p *fakePusher) notifications() []Notification {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.sent)
}

// Device tokens: 64 hex characters each.
var (
	aliceToken = strings.Repeat("a1", 32)
	bobToken   = strings.Repeat("b2", 32)
	carolToken = strings.Repeat("c3", 32)
)

// pushEnv is a service whose notifications go to a fakePusher, with Alice's Mac m1 syncing the
// repo. Alice's phone is registered, Bob's with teammates' work on, Carol's (read only) with it
// off.
func pushEnv(t *testing.T) (*testEnv, *fakePusher) {
	t.Helper()
	p := &fakePusher{gone: map[string]bool{}}
	e := newEnvWith(t, func(o *Options) { o.Pusher = p })
	e.bind(alice, "m1", repo)
	e.register(alice, "alice-phone", aliceToken, false)
	e.register(bob, "bob-phone", bobToken, true)
	e.register(carol, "carol-phone", carolToken, false)
	return e, p
}

func pushPath(device string) string { return "/v1/repos/" + repo + "/push/" + device }

func (e *testEnv) register(token, device, apnsToken string, teammates bool) {
	e.t.Helper()
	e.do(http.MethodPut, pushPath(device), token, wire.PushDevice{DeviceID: device, Token: apnsToken,
		Environment: wire.PushSandbox, Teammates: teammates}).ok(e.t, http.StatusNoContent, nil)
}

// tokensOf lists the device tokens of the notifications.
func tokensOf(ns []Notification) []string {
	out := []string{}
	for _, n := range ns {
		out = append(out, n.Token)
	}
	slices.Sort(out)
	return out
}

// marker writes a session that starts waiting for permission, and waits for its notifications,
// so that every change written before it has been handled: the notifier handles changes in
// order. It returns the notifications sent before the marker's.
func (e *testEnv) marker(p *fakePusher, id string) []Notification {
	e.t.Helper()
	before := len(p.notifications())
	e.mustPut(alice, "m1", wire.KindSession, id, 1, `{"name":"marker","pending_permissions":[]}`)
	e.mustPut(alice, "m1", wire.KindSession, id, 2, `{"name":"marker","pending_permissions":[{"id":"p"}]}`)
	cloudtest.WaitUntil(e.t, "the marker is pushed", func() bool {
		for _, n := range p.notifications()[before:] {
			if n.ID == id {
				return true
			}
		}
		return false
	})
	var out []Notification
	for _, n := range p.notifications() {
		if n.ID != id {
			out = append(out, n)
		}
	}
	return out
}

// A plan that starts waiting tells the owner's phones and the teammates who asked, with the
// title and plain words only; the record goes out to the feed as ever.
func TestAPlanWaitingIsPushed(t *testing.T) {
	e, p := pushEnv(t)
	e.mustPut(alice, "m1", wire.KindWork, "w1", 1, `{"title":"Ship it","phase":"planning"}`)
	e.mustPut(alice, "m1", wire.KindWork, "w1", 2, `{"title":"Ship it","phase":"awaiting_approval",`+
		`"plan":{"version":1,"body":"secret plan text"},"plan_waiting":1,"questions":[]}`)
	sent := e.marker(p, "s-mark")
	if got, want := tokensOf(sent), []string{aliceToken, bobToken}; !slices.Equal(got, want) {
		t.Fatalf("sent to %v, want Alice and Bob (Carol has teammates' work off)", got)
	}
	for _, n := range sent {
		want := Notification{Token: n.Token, Environment: wire.PushSandbox, Title: "Ship it", Body: "Plan ready for your approval",
			Repo: repo, Kind: wire.KindWork, ID: "w1"}
		if n != want {
			t.Errorf("notification %+v, want %+v", n, want)
		}
	}
}

// A body seen for the first time tells nobody: a Mac publishing what it had says nothing new.
func TestAFirstBodyIsNotPushed(t *testing.T) {
	e, p := pushEnv(t)
	e.mustPut(alice, "m1", wire.KindWork, "w1", 1, `{"title":"Old","phase":"done","plan_waiting":3,"questions":[{"entry":1}]}`)
	if before := e.marker(p, "s-mark"); len(before) != 0 {
		t.Errorf("a first body pushed %+v", before)
	}
}

// A record back from a deletion (a session made private, then shared again) is seen anew, so it
// tells nobody either.
func TestARecordBackFromDeletionIsNotPushed(t *testing.T) {
	e, p := pushEnv(t)
	e.mustPut(alice, "m1", wire.KindSession, "s1", 1, `{"name":"E","pending_permissions":[]}`)
	e.do(http.MethodPut, recordPath(repo, wire.KindSession, "s1"), alice, wire.RecordPut{MachineID: "m1", Version: 2, Deleted: true}).
		ok(t, http.StatusOK, nil)
	e.mustPut(alice, "m1", wire.KindSession, "s1", 3, `{"name":"E","pending_permissions":[{"id":"p1"}]}`)
	if before := e.marker(p, "s-mark"); len(before) != 0 {
		t.Errorf("a body after a deletion pushed %+v", before)
	}
}

// Each event is pushed once: re-sending the record, or the plan going back to waiting, pushes
// nothing more.
func TestEachEventIsPushedOnce(t *testing.T) {
	e, p := pushEnv(t)
	waiting := `{"title":"T","phase":"awaiting_approval","plan_waiting":1,"questions":[{"entry":5}]}`
	e.mustPut(alice, "m1", wire.KindWork, "w1", 1, `{"title":"T","phase":"planning"}`)
	e.mustPut(alice, "m1", wire.KindWork, "w1", 2, waiting)
	e.mustPut(alice, "m1", wire.KindWork, "w1", 3, waiting) // the same body again
	e.mustPut(alice, "m1", wire.KindWork, "w1", 4, `{"title":"T","phase":"ready","plan_waiting":0}`)
	e.mustPut(alice, "m1", wire.KindWork, "w1", 5, waiting) // the same plan and question back
	var got []string
	for _, n := range e.marker(p, "s-mark") {
		got = append(got, n.Token[:2]+" "+n.Body)
	}
	slices.Sort(got)
	want := []string{"a1 Needs your decision", "a1 Plan ready for your approval", "b2 Needs your decision", "b2 Plan ready for your approval"}
	if !slices.Equal(got, want) {
		t.Errorf("pushed %v, want %v", got, want)
	}
}

// A commission is delivered once in its life: going on to its pull request, or coming back to
// review after a tweak, pushes nothing more.
func TestDeliveredIsPushedOnce(t *testing.T) {
	e, p := pushEnv(t)
	for i, phase := range []string{"verifying", "done", "pr_open", "draft_ready", "in_review", "tweaking", "in_review"} {
		e.mustPut(alice, "m1", wire.KindWork, "w1", int64(i+1), `{"title":"T","phase":"`+phase+`"}`)
	}
	var got []string
	for _, n := range e.marker(p, "s-mark") {
		got = append(got, n.Token[:2]+" "+n.Body)
	}
	if want := []string{"a1 Delivered", "b2 Delivered"}; !slices.Equal(got, want) {
		t.Errorf("pushed %v, want %v", got, want)
	}
}

// An errand that starts waiting for permission tells its people.
func TestAnErrandWaitingForPermissionIsPushed(t *testing.T) {
	e, p := pushEnv(t)
	e.mustPut(alice, "m1", wire.KindSession, "s1", 1, `{"name":"Fix the build","work_id":"","pending_permissions":[]}`)
	e.mustPut(alice, "m1", wire.KindSession, "s1", 2,
		`{"name":"Fix the build","work_id":"","pending_permissions":[{"id":"p1","tool":"Bash","summary":"rm -rf /tmp/x"}]}`)
	sent := e.marker(p, "s-mark")
	if got, want := tokensOf(sent), []string{aliceToken, bobToken}; !slices.Equal(got, want) {
		t.Fatalf("sent to %v, want Alice and Bob", got)
	}
	for _, n := range sent {
		if n.Title != "Fix the build" || n.Body != "Needs your approval" || n.Kind != wire.KindSession || n.ID != "s1" {
			t.Errorf("notification %+v", n)
		}
	}
}

// Whoever finished a command on the record within pushCauseWindow of its delivery is not told
// about it; after the window, they are.
func TestTheSenderOfTheCausingCommandIsNotTold(t *testing.T) {
	for _, c := range []struct {
		after time.Duration
		want  []string
	}{
		{pushCauseWindow - time.Second, []string{aliceToken}},
		{pushCauseWindow + time.Second, []string{aliceToken, bobToken}},
	} {
		t.Run(c.after.String(), func(t *testing.T) {
			e, p := pushEnv(t)
			e.mustPut(alice, "m1", wire.KindWork, "w1", 1, `{"title":"T","phase":"in_review"}`)
			cmd := e.mustSend(bob, message("w1", "k1"))
			e.result(alice, cmd.ID, wire.CommandResult{Status: wire.StatusDone}).ok(t, http.StatusOK, nil)
			e.mustPut(alice, "m1", wire.KindWork, "w1", 2, `{"title":"T","phase":"tweaking"}`)
			e.clock.Add(c.after)
			e.mustPut(alice, "m1", wire.KindWork, "w1", 3, `{"title":"T","phase":"in_review"}`)
			if got := tokensOf(e.marker(p, "s-mark")); !slices.Equal(got, c.want) {
				t.Errorf("sent to %v, want %v", got, c.want)
			}
		})
	}
}

// A command that was rejected changed nothing, so its sender is still told.
func TestARejectedCommandCausesNothing(t *testing.T) {
	e, p := pushEnv(t)
	e.mustPut(alice, "m1", wire.KindWork, "w1", 1, `{"title":"T","phase":"verifying"}`)
	cmd := e.mustSend(bob, message("w1", "k1"))
	e.result(alice, cmd.ID, wire.CommandResult{Status: wire.StatusRejected}).ok(t, http.StatusOK, nil)
	e.mustPut(alice, "m1", wire.KindWork, "w1", 2, `{"title":"T","phase":"done"}`)
	if got := tokensOf(e.marker(p, "s-mark")); !slices.Equal(got, []string{aliceToken, bobToken}) {
		t.Errorf("sent to %v, want Alice and Bob", got)
	}
}

// Teammates' work reaches only those who asked for it, and turning it off stops it.
func TestTeammatesWorkFollowsTheSetting(t *testing.T) {
	e, p := pushEnv(t)
	e.register(bob, "bob-phone", bobToken, false)
	e.register(carol, "carol-phone", carolToken, true)
	e.mustPut(alice, "m1", wire.KindWork, "w1", 1, `{"title":"T","phase":"verifying"}`)
	e.mustPut(alice, "m1", wire.KindWork, "w1", 2, `{"title":"T","phase":"done"}`)
	if got := tokensOf(e.marker(p, "s-mark")); !slices.Equal(got, []string{aliceToken, carolToken}) {
		t.Errorf("sent to %v, want Alice and Carol", got)
	}
}

// The owner's own phone is told whatever its teammates setting.
func TestTheOwnerIsToldWhateverTheSetting(t *testing.T) {
	e, p := pushEnv(t)
	e.bind(bob, "m2", repo)
	e.mustPut(bob, "m2", wire.KindWork, "w2", 1, `{"title":"Bob's","phase":"verifying"}`)
	e.mustPut(bob, "m2", wire.KindWork, "w2", 2, `{"title":"Bob's","phase":"done"}`)
	// Bob's phone has teammates' work on, Alice's off: only Bob's own phone hears about it.
	if got := tokensOf(e.marker(p, "s-mark")); !slices.Equal(got, []string{bobToken}) {
		t.Errorf("sent to %v, want Bob", got)
	}
}

// A token Apple no longer knows is forgotten, in every repo.
func TestAGoneTokenIsForgotten(t *testing.T) {
	e, p := pushEnv(t)
	e.do(http.MethodPut, "/v1/repos/acme/other/push/alice-phone", alice, wire.PushDevice{DeviceID: "alice-phone",
		Token: aliceToken, Environment: wire.PushSandbox}).ok(t, http.StatusNoContent, nil)
	p.setGone(aliceToken)
	e.mustPut(alice, "m1", wire.KindWork, "w1", 1, `{"title":"T","phase":"verifying"}`)
	e.mustPut(alice, "m1", wire.KindWork, "w1", 2, `{"title":"T","phase":"done"}`)
	e.marker(p, "s-mark")
	for _, slug := range []string{repo, "acme/other"} {
		to, err := e.srv.store.pushRecipients(context.Background(), slug, 1, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range to {
			if d.token == aliceToken {
				t.Errorf("%s still has the gone token", slug)
			}
		}
	}
}

// With no pusher, push is off: phones still register and records still write.
func TestPushOffStillRegisters(t *testing.T) {
	e := newEnv(t)
	if _, ok := e.srv.notifier.pusher.(noPush); !ok {
		t.Fatalf("pusher = %T, want noPush", e.srv.notifier.pusher)
	}
	e.bind(alice, "m1", repo)
	e.register(alice, "alice-phone", aliceToken, true)
	e.mustPut(alice, "m1", wire.KindWork, "w1", 1, `{"phase":"verifying"}`)
	e.mustPut(alice, "m1", wire.KindWork, "w1", 2, `{"phase":"done"}`)
	to, err := e.srv.store.pushRecipients(context.Background(), repo, 1, 0)
	if err != nil || len(to) != 1 {
		t.Errorf("recipients %v, %v; want Alice's phone", to, err)
	}
}

func TestRegisterRefusesBadBodies(t *testing.T) {
	e := newEnv(t)
	good := wire.PushDevice{DeviceID: "phone1", Token: aliceToken, Environment: wire.PushProduction}
	for name, c := range map[string]struct {
		path string
		body any
	}{
		"short token":       {pushPath("phone1"), wire.PushDevice{DeviceID: "phone1", Token: "abcd", Environment: wire.PushSandbox}},
		"token not hex":     {pushPath("phone1"), wire.PushDevice{DeviceID: "phone1", Token: strings.Repeat("zz", 32), Environment: wire.PushSandbox}},
		"bad environment":   {pushPath("phone1"), wire.PushDevice{DeviceID: "phone1", Token: aliceToken, Environment: "staging"}},
		"bad device id":     {pushPath("phone%201"), wire.PushDevice{DeviceID: "phone 1", Token: aliceToken, Environment: wire.PushSandbox}},
		"another device":    {pushPath("phone2"), good},
		"not json":          {pushPath("phone1"), []byte(`{`)},
		"two json values":   {pushPath("phone1"), []byte(`{} {}`)},
		"device id missing": {pushPath("phone1"), wire.PushDevice{Token: aliceToken, Environment: wire.PushSandbox}},
	} {
		t.Run(name, func(t *testing.T) {
			e.do(http.MethodPut, c.path, alice, c.body).refused(t, http.StatusBadRequest, wire.CodeBadRequest)
		})
	}
	e.do(http.MethodPut, pushPath("phone1"), dave, good).refused(t, http.StatusForbidden, wire.CodeRepo)
	e.do(http.MethodDelete, pushPath("phone1"), dave, nil).refused(t, http.StatusForbidden, wire.CodeRepo)
	e.do(http.MethodDelete, pushPath("bad%20id"), alice, nil).refused(t, http.StatusBadRequest, wire.CodeBadRequest)
	to, err := e.srv.store.pushRecipients(context.Background(), repo, 1, 0)
	if err != nil || len(to) != 0 {
		t.Errorf("refused registrations stored %v, %v", to, err)
	}
}

func TestUnregister(t *testing.T) {
	e, p := pushEnv(t)
	e.do(http.MethodDelete, pushPath("bob-phone"), bob, nil).ok(t, http.StatusNoContent, nil)
	e.do(http.MethodDelete, pushPath("bob-phone"), bob, nil).ok(t, http.StatusNoContent, nil)     // again: no error
	e.do(http.MethodDelete, pushPath("alice-phone"), carol, nil).ok(t, http.StatusNoContent, nil) // not Carol's: nothing
	e.mustPut(alice, "m1", wire.KindWork, "w1", 1, `{"phase":"verifying"}`)
	e.mustPut(alice, "m1", wire.KindWork, "w1", 2, `{"phase":"done"}`)
	if got := tokensOf(e.marker(p, "s-mark")); !slices.Equal(got, []string{aliceToken}) {
		t.Errorf("sent to %v, want only Alice", got)
	}
}

// A token is one phone's, signed in to one account: registering it under another account or
// phone id takes it from the first.
func TestATokenMovesWithItsPhone(t *testing.T) {
	e, p := pushEnv(t)
	e.register(bob, "bob-phone", aliceToken, true) // Alice's phone, now signed in as Bob
	e.mustPut(alice, "m1", wire.KindWork, "w1", 1, `{"phase":"verifying"}`)
	e.mustPut(alice, "m1", wire.KindWork, "w1", 2, `{"phase":"done"}`)
	if got := tokensOf(e.marker(p, "s-mark")); !slices.Equal(got, []string{aliceToken}) {
		t.Errorf("sent to %v, want the token once, as Bob's", got)
	}
	to, err := e.srv.store.pushRecipients(context.Background(), repo, 1, 2)
	if err != nil || len(to) != 0 {
		t.Errorf("Alice still has phones %v, %v", to, err)
	}
}

func TestTheNinthPushDeviceIsRefused(t *testing.T) {
	e := newEnv(t)
	for i := range wire.MaxPhones {
		e.register(alice, fmt.Sprintf("p%d", i), fmt.Sprintf("%064x", i), false)
	}
	e.do(http.MethodPut, pushPath("p9"), alice, wire.PushDevice{DeviceID: "p9", Token: fmt.Sprintf("%064x", 9),
		Environment: wire.PushSandbox}).refused(t, http.StatusTooManyRequests, wire.CodeTooManyDevices)
	e.register(alice, "p0", fmt.Sprintf("%064x", 100), true) // a known phone may change
	e.register(bob, "p9", fmt.Sprintf("%064x", 9), false)    // another account has its own limit
	e.do(http.MethodDelete, pushPath("p1"), alice, nil).ok(t, http.StatusNoContent, nil)
	e.register(alice, "p9", fmt.Sprintf("%064x", 10), false) // and room is made by unregistering
}

func TestFirstPushForgetsAfterAWeek(t *testing.T) {
	st, err := openStore(filepath.Join(t.TempDir(), "cloud.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.close() })
	ctx, at := context.Background(), time.Unix(1_700_000_000, 0)
	if _, _, _, err := st.putRecord(ctx, repo, wire.Record{Kind: wire.KindWork, ID: "w1", MachineID: "m1", Login: "Alice",
		Version: 1, Body: []byte(`{}`)}, at); err != nil {
		t.Fatal(err) // a lifelong push lasts as long as its record
	}
	keys := map[string]pushKey{}
	for _, event := range []string{eventPlan, eventQuestion, eventPermission, eventDelivered} {
		keys[event] = pushKey{repo, wire.KindWork, "w1", event, "1"}
	}
	firstAt := func(when time.Time) map[string]bool {
		t.Helper()
		if err := st.pruneStale(ctx, when); err != nil {
			t.Fatal(err)
		}
		out := map[string]bool{}
		for event, k := range keys {
			first, err := st.firstPush(ctx, k, when)
			if err != nil {
				t.Fatal(err)
			}
			out[event] = first
		}
		return out
	}
	all := func(v bool) map[string]bool {
		return map[string]bool{eventPlan: v, eventQuestion: v, eventPermission: v, eventDelivered: v}
	}
	for _, c := range []struct {
		after time.Duration
		want  map[string]bool
	}{
		{0, all(true)},
		{time.Hour, all(false)},
		{pushMemory, all(false)},
		// A week on, what can happen again is new; a delivery happens once in a life.
		{pushMemory + time.Second, map[string]bool{eventPlan: true, eventQuestion: true, eventPermission: true, eventDelivered: false}},
		{10 * pushMemory, map[string]bool{eventPlan: true, eventQuestion: true, eventPermission: true, eventDelivered: false}},
	} {
		if got := firstAt(at.Add(c.after)); !maps.Equal(got, c.want) {
			t.Errorf("first at +%v = %v, want %v", c.after, got, c.want)
		}
	}
	if got, err := st.firstPush(ctx, pushKey{repo, wire.KindWork, "w1", eventDelivered, "x"}, at); err != nil || !got {
		t.Errorf("another ref: %v, %v", got, err)
	}
}

// A delivery stays remembered while its record lives, and is forgotten once the record is
// deleted.
func TestALifelongPushGoesWithItsRecord(t *testing.T) {
	e := newEnv(t)
	e.bind(alice, "m1", repo)
	ctx := context.Background()
	e.mustPut(alice, "m1", wire.KindWork, "w1", 1, `{"phase":"done"}`)
	delivered := pushKey{repo, wire.KindWork, "w1", eventDelivered, ""}
	orphan := pushKey{repo, wire.KindWork, "never-written", eventDelivered, ""}
	for _, k := range []pushKey{delivered, orphan} {
		if first, err := e.srv.store.firstPush(ctx, k, e.clock.Now()); err != nil || !first {
			t.Fatalf("%v: %v, %v", k, first, err)
		}
	}
	firstAgain := func(k pushKey) bool {
		t.Helper()
		if err := e.srv.store.pruneStale(ctx, e.clock.Now()); err != nil {
			t.Fatal(err)
		}
		first, err := e.srv.store.firstPush(ctx, k, e.clock.Now())
		if err != nil {
			t.Fatal(err)
		}
		return first
	}
	if firstAgain(delivered) {
		t.Error("the delivery was forgotten while its record lives")
	}
	if !firstAgain(orphan) {
		t.Error("a delivery whose record does not exist was kept")
	}
	e.do(http.MethodPut, recordPath(repo, wire.KindWork, "w1"), alice, wire.RecordPut{MachineID: "m1", Version: 2, Deleted: true}).
		ok(t, http.StatusOK, nil)
	if !firstAgain(delivered) {
		t.Error("the delivery was kept after its record was deleted")
	}
}

// A phone that has not registered again within pushDeviceLife is forgotten, so a teammate who
// lost read access, and so cannot register again, stops being told.
func TestAStaleRegistrationIsForgotten(t *testing.T) {
	e, p := pushEnv(t)
	e.mustPut(alice, "m1", wire.KindWork, "w1", 1, `{"title":"T","phase":"verifying"}`)
	e.clock.Add(pushDeviceLife)
	e.register(alice, "alice-phone", aliceToken, false) // Alice's phone started again; Bob's did not
	e.mustPut(alice, "m1", wire.KindWork, "w1", 2, `{"title":"T","phase":"done"}`)
	if got := tokensOf(e.marker(p, "s-mark")); !slices.Equal(got, []string{aliceToken, bobToken}) {
		t.Fatalf("at pushDeviceLife sent to %v, want Alice and Bob", got)
	}
	e.clock.Add(time.Second)
	e.mustPut(alice, "m1", wire.KindWork, "w2", 1, `{"title":"T","phase":"verifying"}`)
	e.mustPut(alice, "m1", wire.KindWork, "w2", 2, `{"title":"T","phase":"done"}`)
	var got []string
	for _, n := range e.marker(p, "s-mark2") {
		if n.ID == "w2" {
			got = append(got, n.Token)
		}
	}
	if !slices.Equal(got, []string{aliceToken}) {
		t.Errorf("after pushDeviceLife sent to %v, want only Alice", got)
	}
	to, err := e.srv.store.pushRecipients(context.Background(), repo, 1, 0)
	if err != nil || len(to) != 1 {
		t.Errorf("recipients %v, %v; want Bob's and Carol's phones deleted", to, err)
	}
}

// blockingPusher waits for its context to end, as a send to an unanswering APNs would.
type blockingPusher struct{ started chan struct{} }

func (p blockingPusher) Push(ctx context.Context, _ Notification) error {
	select {
	case p.started <- struct{}{}:
	default:
	}
	<-ctx.Done()
	return ctx.Err()
}

func newTestNotifier(t *testing.T, p Pusher, grace time.Duration) (*notifier, *store) {
	t.Helper()
	st, err := openStore(filepath.Join(t.TempDir(), "cloud.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.close() })
	ctx := context.Background()
	if err := st.putPushDevice(ctx, 1, repo, wire.PushDevice{DeviceID: "d", Token: aliceToken, Environment: wire.PushSandbox}, time.Now()); err != nil {
		t.Fatal(err)
	}
	return newNotifier(st, p, grace), st
}

func deliveredJob(id string) pushJob {
	return pushJob{repo: repo, kind: wire.KindWork, id: id, ownerID: 1, title: id,
		events: []pushEvent{{name: "delivered", body: "Delivered"}}, at: time.Now()}
}

// Closing the notifier lets what is queued go out, and takes nothing after.
func TestNotifierDrainsOnClose(t *testing.T) {
	p := &fakePusher{gone: map[string]bool{}}
	n, _ := newTestNotifier(t, p, time.Minute)
	for i := range 5 {
		n.enqueue(deliveredJob(fmt.Sprint("w", i)))
	}
	n.close()
	if got := len(p.notifications()); got != 5 {
		t.Errorf("%d notifications sent before close returned, want 5", got)
	}
	n.enqueue(deliveredJob("late"))
	n.close() // again: harmless
	if got := len(p.notifications()); got != 5 {
		t.Errorf("a job queued after close was sent")
	}
}

// A send that hangs does not hold the service's stop past the grace.
func TestNotifierCloseCancelsAHangingSend(t *testing.T) {
	p := blockingPusher{started: make(chan struct{}, 1)}
	n, _ := newTestNotifier(t, p, 10*time.Millisecond)
	n.enqueue(deliveredJob("w1"))
	select {
	case <-p.started:
	case <-time.After(15 * time.Second):
		t.Fatal("the send never started")
	}
	closed := make(chan struct{})
	go func() {
		n.close()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(15 * time.Second):
		t.Fatal("close waited on the hanging send")
	}
}

// A full queue drops the change rather than holding up the record write.
func TestAFullQueueDrops(t *testing.T) {
	p := blockingPusher{started: make(chan struct{}, 1)}
	n, _ := newTestNotifier(t, p, 10*time.Millisecond)
	t.Cleanup(n.close)
	n.enqueue(deliveredJob("w0"))
	<-p.started // the worker holds w0, so the queue is empty
	for i := range pushQueueSize + 3 {
		n.enqueue(deliveredJob(fmt.Sprint("w", i+1))) // never blocks
	}
	if got := len(n.jobs); got != pushQueueSize {
		t.Errorf("%d jobs queued, want %d", got, pushQueueSize)
	}
}
