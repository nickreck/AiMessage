//go:build integration

package daemon

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/cloud/wire"
	"github.com/nickreck/guild/internal/cloudsync"
	"github.com/nickreck/guild/internal/store"
)

func TestCloudPresenceAnnouncesOnlyPushedItemsOfTheRepo(t *testing.T) {
	h := newHarness(t)
	clk := &fakeClock{t: time.Now()}
	h.srv.sess.SetClock(clk.Now)
	app := cloudsync.Repo{Name: "app", Slug: "acme/app"}
	for _, p := range []struct {
		slug string
		p    store.CloudPushed
	}{
		{"acme/app", store.CloudPushed{Kind: wire.KindSession, ID: "shared", Version: 1}},
		{"acme/app", store.CloudPushed{Kind: wire.KindSession, ID: "made-private", Version: 1}},
		{"acme/app", store.CloudPushed{Kind: wire.KindSession, ID: "vanished", Version: 1}},
		{"acme/app", store.CloudPushed{Kind: wire.KindSession, ID: "gone", Version: 2, Deleted: true}},
		{"acme/site", store.CloudPushed{Kind: wire.KindSession, ID: "other-repo", Version: 1}},
		{"acme/app", store.CloudPushed{Kind: wire.KindWork, ID: "w1", Version: 1}},
	} {
		if err := h.srv.store.SetCloudPushed(p.slug, p.p); err != nil {
			t.Fatal(err)
		}
	}
	for _, sess := range []store.Session{
		{ID: "shared", Name: "shared", Repo: "app", StartedAt: clk.Now()},
		{ID: "made-private", Name: "made private", Repo: "app", StartedAt: clk.Now()},
		{ID: "w1-builder", Name: "builder", Repo: "app", WorkID: "w1", StartedAt: clk.Now()},
	} {
		if err := h.srv.store.SaveSession(sess); err != nil {
			t.Fatal(err)
		}
	}
	// Marked private after it was pushed: the cloud still has it until the next pass deletes it.
	h.want(http.StatusOK, "POST", "/v1/sessions/made-private/private", PrivateRequest{Private: true}, nil)
	show := func() {
		t.Helper()
		h.want(http.StatusOK, "POST", "/v1/viewing", ViewingRequest{
			IDs:     []string{"shared", "private", "gone", "other-repo", "made-private", "vanished"},
			WorkIDs: []string{"w1", "never-pushed"},
			Cloud: []CloudViewItem{{Repo: "Acme/App", Kind: wire.KindSession, ID: "teammate-s"},
				{Repo: "acme/app", Kind: wire.KindSession, ID: "teammate-s"}, {Repo: "acme/site", Kind: wire.KindWork, ID: "site-w"}},
		}, nil)
	}
	presence := func() []wire.PresenceItem { return cloudLocal{s: h.srv}.Presence(app) }

	show()
	want := []wire.PresenceItem{{Kind: wire.KindSession, ID: "shared"}, {Kind: wire.KindSession, ID: "teammate-s"}, {Kind: wire.KindWork, ID: "w1"}}
	if got := presence(); !slices.Equal(got, want) {
		t.Fatalf("presence %+v, want %+v", got, want)
	}

	h.srv.sess.NoteInput("shared")
	h.srv.sess.NoteInput("w1-builder")
	clk.Advance(59 * time.Second)
	show()
	want = []wire.PresenceItem{{Kind: wire.KindSession, ID: "shared", Active: true}, {Kind: wire.KindSession, ID: "teammate-s"},
		{Kind: wire.KindWork, ID: "w1", Active: true}}
	if got := presence(); !slices.Equal(got, want) {
		t.Fatalf("59s after typing: %+v, want %+v", got, want)
	}
	clk.Advance(time.Second)
	show()
	want = []wire.PresenceItem{{Kind: wire.KindSession, ID: "shared"}, {Kind: wire.KindSession, ID: "teammate-s"}, {Kind: wire.KindWork, ID: "w1"}}
	if got := presence(); !slices.Equal(got, want) {
		t.Fatalf("a minute after typing: %+v, want %+v", got, want)
	}

	clk.Advance(3 * time.Second)
	if got := presence(); len(got) != 3 {
		t.Fatalf("3s after the last report: %+v", got)
	}
	clk.Advance(time.Second)
	if got := presence(); len(got) != 0 {
		t.Fatalf("4s after the last report, still announced: %+v", got)
	}
}

func TestCloudPresenceHoldsAtMostTheCloudsLimit(t *testing.T) {
	h := newHarness(t)
	var items []CloudViewItem
	for i := range wire.MaxPresenceItems + 4 {
		items = append(items, CloudViewItem{Repo: "acme/app", Kind: wire.KindSession, ID: "s" + string(rune('a'+i))})
	}
	h.want(http.StatusOK, "POST", "/v1/viewing", ViewingRequest{Cloud: items}, nil)
	got := cloudLocal{s: h.srv}.Presence(cloudsync.Repo{Name: "app", Slug: "acme/app"})
	if err := wire.CheckPresence(wire.PresencePut{MachineID: "m1", Items: got}); err != nil || len(got) != wire.MaxPresenceItems {
		t.Fatalf("%d items: %v", len(got), err)
	}
}

func TestViewingRefusesABadCloudItem(t *testing.T) {
	h := newHarness(t)
	for name, it := range map[string]CloudViewItem{
		"no slug":   {Repo: "app", Kind: wire.KindSession, ID: "s1"},
		"a todo":    {Repo: "acme/app", Kind: wire.KindTodo, ID: "t1"},
		"no id":     {Repo: "acme/app", Kind: wire.KindWork, ID: ""},
		"spaced id": {Repo: "acme/app", Kind: wire.KindWork, ID: " w1"},
	} {
		if code := h.call("POST", "/v1/viewing", ViewingRequest{Cloud: []CloudViewItem{it}}, nil); code != http.StatusBadRequest {
			t.Errorf("%s: %d", name, code)
		}
	}
}

func TestCloudViewsActiveForAMinuteAfterASend(t *testing.T) {
	var v cloudViews
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	sent := CloudViewItem{Repo: "acme/app", Kind: wire.KindWork, ID: "w1"}
	other := CloudViewItem{Repo: "acme/app", Kind: wire.KindWork, ID: "w2"}
	v.noteSent(sent, now)
	v.show([]CloudViewItem{sent, other}, now.Add(59*time.Second))
	want := []wire.PresenceItem{{Kind: wire.KindWork, ID: "w1", Active: true}, {Kind: wire.KindWork, ID: "w2"}}
	got := v.onScreen("acme/app", now.Add(59*time.Second))
	slices.SortFunc(got, byItem)
	if !slices.Equal(got, want) {
		t.Fatalf("59s after the send: %+v", got)
	}
	v.show([]CloudViewItem{sent}, now.Add(time.Minute))
	if got := v.onScreen("acme/app", now.Add(time.Minute)); len(got) != 1 || got[0].Active {
		t.Fatalf("a minute after the send: %+v", got)
	}
	v.noteSent(other, now.Add(time.Minute))
	if _, kept := v.sent[sent]; kept {
		t.Fatal("a send too old to count is kept")
	}
}

func TestCloudPresenceBetweenTwoDaemons(t *testing.T) {
	w := newCloudWorld(t)
	often := func(o *cloudsync.Options) { o.PresenceEvery = 20 * time.Millisecond }
	a := w.newCloudDaemon("alice", often)
	wk, _ := a.seedQuestion("app")
	b := w.newCloudDaemon("bob", often)
	waitFor(t, "alice's work item on bob's daemon", func() bool {
		return slices.ContainsFunc(b.records("acme/app", wire.KindWork), func(r cloudsync.MirroredRecord) bool { return r.ID == wk.ID })
	})
	clk := &fakeClock{t: time.Now()}
	b.srv.sess.SetClock(clk.Now)
	onScreen := ViewingRequest{Cloud: []CloudViewItem{{Repo: "acme/app", Kind: wire.KindWork, ID: wk.ID}}}
	b.want(http.StatusOK, "POST", "/v1/cloud/commands", CloudCommandRequest{Repo: "acme/app",
		CommandPost: wire.CommandPost{Kind: wire.KindWork, ID: wk.ID, Action: wire.ActionWorkMessage, Args: []byte(`{"text":"On it"}`)}}, nil)
	b.want(http.StatusOK, "POST", "/v1/viewing", onScreen, nil)

	var seen CloudPresence
	waitFor(t, "alice's daemon sees bob active on her commission", func() bool {
		a.want(http.StatusOK, "GET", "/v1/cloud/presence", nil, &seen)
		return len(seen.Viewers) == 1 && seen.Viewers[0].Active
	})
	if v := seen.Viewers[0]; v.Repo != "acme/app" || v.Login != "bob" || v.Kind != wire.KindWork || v.ID != wk.ID || !v.Active ||
		v.MachineID != b.status().MachineID || v.Since.IsZero() {
		t.Fatalf("alice sees %+v", v)
	}
	var own CloudPresence
	b.want(http.StatusOK, "GET", "/v1/cloud/presence", nil, &own)
	if len(own.Viewers) != 0 {
		t.Fatalf("bob's daemon lists itself: %+v", own.Viewers)
	}

	clk.Advance(time.Minute)
	b.want(http.StatusOK, "POST", "/v1/viewing", onScreen, nil)
	waitFor(t, "a minute later bob only watches", func() bool {
		a.want(http.StatusOK, "GET", "/v1/cloud/presence", nil, &seen)
		return len(seen.Viewers) == 1 && !seen.Viewers[0].Active
	})
	b.want(http.StatusOK, "POST", "/v1/viewing", ViewingRequest{}, nil)
	waitFor(t, "bob leaving the page reaches alice", func() bool {
		a.want(http.StatusOK, "GET", "/v1/cloud/presence", nil, &seen)
		return len(seen.Viewers) == 0
	})
}
