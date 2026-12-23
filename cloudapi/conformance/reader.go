package conformance

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

// eventWait is how long a test waits for a feed event that should come.
const eventWait = 15 * time.Second

// event is one server-sent event of a feed, or a comment (a ping) when comment is set.
type event struct {
	name, id, data string
	comment        string
}

// feed is an open feed of acme/app, read in the background until the test ends.
type feed struct {
	t      *testing.T
	events chan event
}

// openFeed opens the feed of acme/app for the machine ("" for a reader that runs nothing),
// replaying the records after lastID ("" for none), and fails the test unless the service
// answers 200 with an event stream.
func (c *cloud) openFeed(token, machineID, lastID string) *feed {
	c.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url+feedPath(machineID), nil)
	if err != nil {
		cancel()
		c.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "text/event-stream")
	if lastID != "" {
		req.Header.Set("Last-Event-ID", lastID)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		c.t.Fatalf("GET feed: %v", err)
	}
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		resp.Body.Close()
		cancel()
		c.t.Fatalf("GET feed: %d %q, want 200 text/event-stream", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	f := &feed{t: c.t, events: make(chan event, 64)}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer resp.Body.Close()
		f.read(ctx, bufio.NewScanner(resp.Body))
	}()
	c.t.Cleanup(func() {
		cancel()
		<-done
	})
	return f
}

// feedPath is the path of acme/app's feed for the machine.
func feedPath(machineID string) string {
	p := repoPath("feed")
	if machineID != "" {
		p += "?machine_id=" + machineID
	}
	return p
}

// read parses the stream into f.events until it ends or ctx is done.
func (f *feed) read(ctx context.Context, sc *bufio.Scanner) {
	sc.Buffer(make([]byte, 64*1024), 4<<20)
	var ev event
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "":
			if ev == (event{}) {
				continue
			}
			select {
			case f.events <- ev:
			case <-ctx.Done():
				return
			}
			ev = event{}
		case strings.HasPrefix(line, ":"):
			ev.comment = strings.TrimSpace(strings.TrimPrefix(line, ":"))
		default:
			field, value, _ := strings.Cut(line, ":")
			value = strings.TrimPrefix(value, " ")
			switch field {
			case "event":
				ev.name = value
			case "id":
				ev.id = value
			case "data":
				ev.data += value
			}
		}
	}
}

// next is the next event that is not a ping, failing the test when none comes in time.
func (f *feed) next() event {
	f.t.Helper()
	deadline := time.After(eventWait)
	for {
		select {
		case ev := <-f.events:
			if ev.comment != "" {
				continue
			}
			return ev
		case <-deadline:
			f.t.Fatalf("no feed event within %s", eventWait)
			return event{}
		}
	}
}

// expect is the next event that is not a ping, failing the test unless it is named name; its
// data is decoded into out.
func (f *feed) expect(name string, out any) event {
	f.t.Helper()
	ev := f.next()
	if ev.name != name {
		f.t.Fatalf("feed event %q %s, want %q", ev.name, ev.data, name)
	}
	if err := json.Unmarshal([]byte(ev.data), out); err != nil {
		f.t.Fatalf("feed event %s: %v in %s", name, err, ev.data)
	}
	return ev
}

// ping waits for a ping comment, failing the test when none comes in time.
func (f *feed) ping() {
	f.t.Helper()
	deadline := time.After(eventWait)
	for {
		select {
		case ev := <-f.events:
			if ev.comment == "ping" {
				return
			}
		case <-deadline:
			f.t.Fatalf("no ping within %s", eventWait)
		}
	}
}

// quiet fails the test when an event that is not a ping arrives within a short while.
func (f *feed) quiet() {
	f.t.Helper()
	deadline := time.After(200 * time.Millisecond)
	for {
		select {
		case ev := <-f.events:
			if ev.comment == "" {
				f.t.Fatalf("unexpected feed event %q %s", ev.name, ev.data)
			}
		case <-deadline:
			return
		}
	}
}
