package daemon

import (
	"strings"
	"testing"
	"time"

	"github.com/nickreck/aimessage/internal/config"
	"github.com/nickreck/aimessage/internal/events"
	"github.com/nickreck/aimessage/internal/sessions"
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
	posted := make(chan string, 4)
	go h.srv.notifyLoop(func(title, body string) error { posted <- title + "|" + body; return nil })
	t.Cleanup(func() { close(h.srv.quit) })
	publish := func(name string) {
		// Subscription happens inside the goroutine; retry until it hears us.
		h.srv.bus.Publish(eventNotify(name, sessions.StatusWaiting))
	}
	var got string
	for i := 0; i < 100 && got == ""; i++ {
		publish("one")
		select {
		case got = <-posted:
		case <-time.After(20 * time.Millisecond):
		}
	}
	if !strings.Contains(got, "one") {
		t.Fatalf("no post without an app: %q", got)
	}
	// Drain duplicates from the retries, then connect an app.
	time.Sleep(50 * time.Millisecond)
	for len(posted) > 0 {
		<-posted
	}
	h.srv.apps.Add(1)
	publish("two")
	select {
	case p := <-posted:
		t.Fatalf("posted while an app was connected: %q", p)
	case <-time.After(200 * time.Millisecond):
	}
}

func eventNotify(name, status string) events.Event {
	return events.Event{Type: "notify", Data: map[string]string{"id": "x", "name": name, "status": status}}
}
