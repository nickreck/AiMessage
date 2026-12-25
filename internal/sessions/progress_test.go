package sessions

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/nickreck/guild/internal/chat"
	"github.com/nickreck/guild/internal/events"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/store/storetest"
)

// startChatWithTasks starts a silent chat agent whose saved thread holds a task list of two
// steps, the first in progress.
func startChatWithTasks(t *testing.T) *chat.Chat {
	t.Helper()
	path := filepath.Join(t.TempDir(), "chat.json")
	chat.SaveHistory(path, []chat.Message{{ID: "m1", Role: chat.RoleAssistant, Parts: []chat.Part{{
		Type: chat.PartTool, ToolID: "t1", Tool: "TodoWrite", Done: true,
		Input: `{"todos":[{"content":"Write tests","status":"in_progress","activeForm":"Writing tests"},{"content":"Ship","status":"pending","activeForm":"Shipping"}]}`,
	}}}}, chat.Totals{})
	return startChat(t, chat.Options{HistoryPath: path})
}

func startChat(t *testing.T, opts chat.Options) *chat.Chat {
	t.Helper()
	ch, err := chat.Start([]string{"sleep", "30"}, t.TempDir(), nil, opts)
	if err != nil {
		t.Skipf("cannot start a process: %v", err)
	}
	t.Cleanup(func() { _ = ch.Kill(); <-ch.Done() })
	return ch
}

func TestLiveChatRowsCarryProgress(t *testing.T) {
	st := storetest.New()
	recs := []store.Session{{ID: "tasks", Status: StatusWorking}, {ID: "plain", Status: StatusWorking}, {ID: "stopped", Status: StatusFinished}}
	st.ListSessionsFunc = func(bool) ([]store.Session, error) { return recs, nil }
	m := New(st, events.New(), "")
	withTasks, plain := startChatWithTasks(t), startChat(t, chat.Options{})
	m.mu.Lock()
	m.live["tasks"] = &live{rec: recs[0], proc: withTasks, chat: withTasks}
	m.live["plain"] = &live{rec: recs[1], proc: plain, chat: plain}
	m.mu.Unlock()

	want := &chat.Progress{Total: 2, Current: "Writing tests"}
	rows, err := m.List()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]*chat.Progress{}
	for _, r := range rows {
		got[r.ID] = r.Progress
	}
	if !reflect.DeepEqual(got, map[string]*chat.Progress{"tasks": want, "plain": nil, "stopped": nil}) {
		t.Fatalf("List progress = %+v", got)
	}
	if row, ok := m.liveRow("tasks"); !ok || !reflect.DeepEqual(row.Progress, want) {
		t.Fatalf("liveRow(tasks) = %+v, %v", row.Progress, ok)
	}
	if row, ok := m.liveRow("plain"); !ok || row.Progress != nil {
		t.Fatalf("liveRow(plain) = %+v, %v", row.Progress, ok)
	}
}

func TestTerminalSessionRowHasNoProgress(t *testing.T) {
	m := New(storetest.New(), events.New(), "")
	m.mu.Lock()
	m.live["term"] = &live{rec: store.Session{ID: "term"}, proc: exitedRunner{}}
	m.mu.Unlock()
	if row, ok := m.liveRow("term"); !ok || row.Progress != nil {
		t.Fatalf("liveRow(term) = %+v, %v", row.Progress, ok)
	}
}

// pumpProgress runs pumpChat over one progress event and returns the bus events it published.
func pumpProgress(t *testing.T, retired bool) []events.Event {
	t.Helper()
	bus := events.New()
	m := New(storetest.New(), bus, "")
	sub, unsub := bus.Subscribe()
	t.Cleanup(unsub)
	ch := &chat.Chat{}
	if retired {
		m.mu.Lock()
		m.retired = map[*chat.Chat]bool{ch: true}
		m.mu.Unlock()
	}
	stream := make(chan chat.Event, 1)
	stream <- chat.Event{Type: chat.EventProgress, Progress: &chat.Progress{Done: 1, Total: 3, Current: "Writing tests"}}
	close(stream)
	m.pumpChat("s", ch, stream, func() {})
	var out []events.Event
	for len(sub) > 0 {
		out = append(out, <-sub)
	}
	return out
}

func TestProgressEventIsPublished(t *testing.T) {
	evs := pumpProgress(t, false)
	if len(evs) != 2 || evs[0].Type != "chat" || evs[1].Type != "progress" {
		t.Fatalf("published %+v", evs)
	}
	want := map[string]any{"id": "s", "progress": &chat.Progress{Done: 1, Total: 3, Current: "Writing tests"}}
	if !reflect.DeepEqual(evs[1].Data, want) {
		t.Fatalf("progress event data = %+v", evs[1].Data)
	}
}

func TestRetiredChatPublishesNoProgress(t *testing.T) {
	for _, e := range pumpProgress(t, true) {
		if e.Type == "progress" {
			t.Fatalf("a retired chat published %+v", e)
		}
	}
}
