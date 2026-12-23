//go:build integration

package cloudsync

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/cloud/wire"
)

// presencePuts records the presence PUTs an agent sends, on their way to the cloud.
type presencePuts struct {
	mu      sync.Mutex
	puts    [][]wire.PresenceItem
	devices []string
}

func (p *presencePuts) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method == http.MethodPut && strings.HasSuffix(req.URL.Path, "/presence") {
		raw, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		req.Body = io.NopCloser(bytes.NewReader(raw))
		var put wire.PresencePut
		if err := json.Unmarshal(raw, &put); err != nil {
			return nil, err
		}
		p.mu.Lock()
		p.puts = append(p.puts, put.Items)
		p.devices = append(p.devices, put.Device)
		p.mu.Unlock()
	}
	return http.DefaultTransport.RoundTrip(req)
}

// sentAs is the device each PUT named.
func (p *presencePuts) sentAs() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.devices)
}

func (p *presencePuts) sent() [][]wire.PresenceItem {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.puts)
}

// watchPresence makes the Mac read what it shows every 20ms, and records what it PUTs.
func watchPresence(m *mac) *presencePuts {
	p := &presencePuts{}
	m.Agent.o.HTTP = &http.Client{Transport: p}
	m.Agent.o.PresenceEvery = 20 * time.Millisecond
	return p
}

// fewReads is long enough for several presence reads at 20ms, to show something does not happen.
const fewReads = 200 * time.Millisecond

func TestPresenceIsPutOnChangeRepeatedAndEmptiedOnce(t *testing.T) {
	w := newWorld(t)
	a := w.newMac("alice")
	puts := watchPresence(a)
	a.Start()
	waitUntil(t, "the feed connects", func() bool {
		st, _ := a.Status()
		return st.Repos[0].Connected
	})
	time.Sleep(fewReads)
	if n := len(puts.sent()); n != 0 {
		t.Fatalf("%d presence PUTs while nothing was ever on screen", n)
	}

	s1 := wire.PresenceItem{Kind: wire.KindSession, ID: "s1"}
	a.local.show(appSlug, s1)
	waitUntil(t, "the item on screen is PUT", func() bool { return len(puts.sent()) == 1 })
	time.Sleep(fewReads)
	if got := puts.sent(); len(got) != 1 || !slices.Equal(got[0], []wire.PresenceItem{s1}) {
		t.Fatalf("an unchanged presence was PUT again before 15s: %v", got)
	}

	a.advance(presenceRepeat)
	waitUntil(t, "the unchanged presence is PUT again after 15s", func() bool { return len(puts.sent()) == 2 })
	if got := puts.sent()[1]; !slices.Equal(got, []wire.PresenceItem{s1}) {
		t.Fatalf("repeated %v", got)
	}

	active := wire.PresenceItem{Kind: wire.KindSession, ID: "s1", Active: true}
	a.local.show(appSlug, active)
	waitUntil(t, "the change to active is PUT", func() bool { return len(puts.sent()) == 3 })

	a.local.show(appSlug)
	waitUntil(t, "the emptied presence is PUT", func() bool { return len(puts.sent()) == 4 })
	if got := puts.sent()[3]; len(got) != 0 {
		t.Fatalf("emptied to %v", got)
	}
	a.advance(presenceRepeat)
	time.Sleep(fewReads)
	if n := len(puts.sent()); n != 4 {
		t.Fatalf("an empty presence was PUT %d more times", n-4)
	}

	a.local.show(appSlug, s1)
	waitUntil(t, "the item back on screen is PUT", func() bool { return len(puts.sent()) == 5 })
	for i, device := range puts.sentAs() {
		if device != wire.DeviceMac {
			t.Errorf("PUT %d says device %q, want %q", i, device, wire.DeviceMac)
		}
	}
	a.Stop()
	stopped := len(puts.sent())
	a.local.show(appSlug, active)
	a.advance(presenceRepeat)
	time.Sleep(fewReads)
	if n := len(puts.sent()); n != stopped {
		t.Fatalf("%d presence PUTs after Stop returned", n-stopped)
	}
}

// viewersOf is what m knows of who else looks at acme/app, without the times.
func viewersOf(m *mac) []Viewer {
	var out []Viewer
	for _, v := range m.Viewers() {
		v.Since = time.Time{}
		out = append(out, v)
	}
	return out
}

func machineOf(m *mac) string {
	m.t.Helper()
	var id string
	waitUntil(m.t, "the Mac has a machine id", func() bool {
		st, _ := m.Status()
		id = st.MachineID
		return id != ""
	})
	return id
}

func TestPresenceReachesTheOtherMacsWithoutTheirOwn(t *testing.T) {
	w := newWorld(t)
	alice, aliceToo, bob := w.newMac("alice"), w.newMac("alice"), w.newMac("bob")
	for _, m := range []*mac{alice, aliceToo, bob} {
		watchPresence(m)
		m.Start()
	}
	alice.local.show(appSlug, wire.PresenceItem{Kind: wire.KindSession, ID: "s1"})
	bob.local.show(appSlug, wire.PresenceItem{Kind: wire.KindWork, ID: "w1", Active: true})
	aliceSees := Viewer{Repo: appSlug, Viewer: wire.Viewer{Login: "alice", MachineID: machineOf(alice), Device: wire.DeviceMac, Kind: wire.KindSession, ID: "s1"}}
	bobSees := Viewer{Repo: appSlug, Viewer: wire.Viewer{Login: "bob", MachineID: machineOf(bob), Device: wire.DeviceMac, Kind: wire.KindWork, ID: "w1", Active: true}}

	waitUntil(t, "bob's Mac sees alice, not itself", func() bool { return slices.Equal(viewersOf(bob), []Viewer{aliceSees}) })
	waitUntil(t, "alice's Mac sees bob, not itself", func() bool { return slices.Equal(viewersOf(alice), []Viewer{bobSees}) })
	waitUntil(t, "alice's other Mac sees both", func() bool {
		return slices.Equal(viewersOf(aliceToo), []Viewer{aliceSees, bobSees})
	})

	alice.local.show(appSlug)
	waitUntil(t, "alice's other Mac sees her leave", func() bool { return slices.Equal(viewersOf(aliceToo), []Viewer{bobSees}) })

	ch, unsub := aliceToo.bus.Subscribe()
	defer unsub()
	if err := aliceToo.SetRepo("app", false); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "a feed that ends forgets who was looking", func() bool { return len(aliceToo.Viewers()) == 0 })
	waitUntil(t, "and says so on the bus", func() bool {
		for {
			select {
			case ev := <-ch:
				if d, _ := ev.Data.(map[string]string); d["repo"] == appSlug && d["presence"] == "changed" {
					return true
				}
			default:
				return false
			}
		}
	})
}

func TestAPresenceEventPublishesOnlyWhatChanged(t *testing.T) {
	w := newWorld(t)
	a := w.newMac("alice")
	ch, unsub := a.bus.Subscribe()
	defer unsub()
	since := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	own := wire.Viewer{Login: "alice", MachineID: "this-mac", Kind: wire.KindSession, ID: "s1", Since: since}
	bob := wire.Viewer{Login: "bob", MachineID: "bob-mac", Kind: wire.KindWork, ID: "w1", Since: since}
	published := func() int {
		n := 0
		for {
			select {
			case ev := <-ch:
				if d, _ := ev.Data.(map[string]string); d["repo"] != appSlug || d["presence"] != "changed" {
					t.Fatalf("published %+v", ev)
				}
				n++
			default:
				return n
			}
		}
	}
	event := func(data string) {
		t.Helper()
		if err := a.handle(context.Background(), nil, "this-mac", Repo{Name: "app", Slug: appSlug}, sseEvent{name: wire.EventPresence, data: data}); err != nil {
			t.Fatal(err)
		}
	}
	send := func(vs ...wire.Viewer) {
		t.Helper()
		raw, err := json.Marshal(wire.Presence{Viewers: vs})
		if err != nil {
			t.Fatal(err)
		}
		event(string(raw))
	}

	send()
	if n := published(); n != 0 || len(a.Viewers()) != 0 {
		t.Fatalf("an empty first snapshot published %d, kept %v", n, a.Viewers())
	}
	send(own)
	if n := published(); n != 0 || len(a.Viewers()) != 0 {
		t.Fatalf("this Mac's own entry published %d, kept %v", n, a.Viewers())
	}
	phone := own
	phone.Device = wire.DevicePhone
	send(own, phone)
	if got := a.Viewers(); published() != 1 || len(got) != 1 || got[0].Device != wire.DevicePhone {
		t.Fatalf("a phone with this Mac's id is another viewer: %v", got)
	}
	send(own)
	if n := published(); n != 1 || len(a.Viewers()) != 0 {
		t.Fatalf("the phone leaving published %d, kept %v", n, a.Viewers())
	}
	send(own, bob)
	if got := a.Viewers(); published() != 1 || len(got) != 1 || got[0].Repo != appSlug || got[0].Login != "bob" {
		t.Fatalf("bob arriving: %v", got)
	}
	own.Active = true
	inZone := bob
	inZone.Since = since.In(time.FixedZone("EST", -5*3600))
	send(own, inZone)
	if n := published(); n != 0 {
		t.Fatalf("a snapshot that changed only this Mac's entry and the zone of a time published %d", n)
	}
	event("{not json")
	if n, got := published(), a.Viewers(); n != 0 || len(got) != 1 {
		t.Fatalf("an unreadable snapshot published %d and left %v", n, got)
	}
	bob.Active = true
	send(own, bob)
	if got := a.Viewers(); published() != 1 || len(got) != 1 || !got[0].Active {
		t.Fatalf("bob turning active: %v", got)
	}
	bob.Device = wire.DevicePhone
	send(own, bob)
	if got := a.Viewers(); published() != 1 || len(got) != 1 || got[0].Device != wire.DevicePhone {
		t.Fatalf("bob's entry now from a phone: %v", got)
	}

	a.setPresence(appSlug, nil)
	if n := published(); n != 1 || len(a.Viewers()) != 0 {
		t.Fatalf("clearing published %d, kept %v", n, a.Viewers())
	}
	a.setPresence(appSlug, nil)
	if n := published(); n != 0 {
		t.Fatalf("clearing what was clear published %d", n)
	}
}
