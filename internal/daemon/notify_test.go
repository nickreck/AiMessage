//go:build integration

package daemon

import (
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/events"
	"github.com/nickreck/guild/internal/sessions"
)

func TestNotifyWorthy(t *testing.T) {
	on, off := config.Default(), config.Default()
	off.Notify = false
	cases := []struct {
		name    string
		cfg     config.Config
		clients int32
		status  string
		want    bool
	}{
		{"waiting, no app", on, 0, sessions.StatusWaiting, true},
		{"approval, no app", on, 0, sessions.StatusApproval, true},
		{"finished, no app", on, 0, sessions.StatusFinished, true},
		{"app connected", on, 1, sessions.StatusWaiting, false},
		{"setting off", off, 0, sessions.StatusWaiting, false},
		{"working is not worth it", on, 0, sessions.StatusWorking, false},
		{"stopped is not worth it", on, 0, sessions.StatusStopped, false},
	}
	for _, c := range cases {
		if got := notifyWorthy(c.cfg, c.clients, c.status); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
}

func TestNotifyTextIsCleaned(t *testing.T) {
	_, body := notifyText("fix \"it\"\n\x1b[31m; do shell script \"x\"", sessions.StatusWaiting)
	if strings.ContainsAny(body, "\n\x1b") {
		t.Fatalf("control characters left: %q", body)
	}
	if title, body := notifyText(strings.Repeat("é", 500), sessions.StatusFinished); title != "Finished" || len([]rune(body)) > 120 {
		t.Fatalf("%q %q", title, body)
	}
	if _, body := notifyText("", sessions.StatusApproval); !strings.HasPrefix(body, "A session") {
		t.Fatal(body)
	}
}

func TestNotifyLoopPostsOnlyWithoutApp(t *testing.T) {
	h := newHarness(t)
	// Roomy, so the retries' duplicates never block the loop: a loop stuck on a full channel would
	// make the last check below pass without ever looking at the second event.
	posted := make(chan string, 1024)
	go h.srv.notifyLoop(func(title, body string) error { posted <- title + "|" + body; return nil })
	t.Cleanup(func() { close(h.srv.quit) })
	publish := func(name string) {
		// Subscription happens inside the goroutine; retry until it hears us.
		h.srv.bus.Publish(eventNotify(name, sessions.StatusWaiting))
	}
	var got string
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) && got == "" {
		publish("one")
		select {
		case got = <-posted:
		case <-time.After(20 * time.Millisecond):
		}
	}
	if !strings.Contains(got, "one") {
		t.Fatalf("no post without an app: %q", got)
	}
	h.srv.apps.Add(1)
	publish("two")
	// Duplicates of "one" from the retries may still be in flight and post after the app connected;
	// they are not what is checked. The second event must not post.
	end := time.After(200 * time.Millisecond)
	for {
		select {
		case p := <-posted:
			if strings.Contains(p, "two") {
				t.Fatalf("posted while an app was connected: %q", p)
			}
		case <-end:
			return
		}
	}
}

func eventNotify(name, status string) events.Event {
	return events.Event{Type: "notify", Data: map[string]string{"id": "x", "name": name, "status": status}}
}
