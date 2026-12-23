//go:build integration

package memory

import (
	"strings"
	"sync"
	"testing"
)

type eventLog struct {
	mu   sync.Mutex
	list []Event
}

func (l *eventLog) add(e Event) { l.mu.Lock(); l.list = append(l.list, e); l.mu.Unlock() }
func (l *eventLog) all() []Event {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]Event(nil), l.list...)
}

func TestMemoryEventsForHooksAndTools(t *testing.T) {
	s := newSvc(t)
	var log eventLog
	s.OnEvent(log.add)
	mustCall(t, s, "record_preference", map[string]any{"subject": "Editor keys", "stance": "use vim keys everywhere", "project_only": false})

	if _, _, err := s.Hook("prompt", map[string]any{"session_id": "s1", "cwd": t.TempDir(), "stdin": `{"prompt":"please configure vim keys"}`}); err != nil {
		t.Fatal(err)
	}
	mustCall(t, s, "memory_search", map[string]any{"query": "vim keys", "session": "s1", "cwd": t.TempDir()})
	mustCall(t, s, "memory_search", map[string]any{"query": "zzzqqq nothing like this"})

	var recall, search, record int
	for _, e := range log.all() {
		switch e.Kind {
		case "recall":
			recall++
			if e.Source != "hook" || e.Name != "prompt" || e.SessionID != "s1" || e.Hits == 0 || e.Chars == 0 || e.Query == "" {
				t.Fatalf("recall event %+v", e)
			}
		case "search":
			search++
			if e.Source != "mcp" || e.Name != "memory_search" {
				t.Fatalf("search event %+v", e)
			}
		case "record":
			record++
		}
	}
	if recall != 1 || search != 2 || record != 1 {
		t.Fatalf("recall=%d search=%d record=%d: %+v", recall, search, record, log.all())
	}
	if first := log.all()[1]; first.Kind != "recall" {
		t.Fatalf("order: %+v", log.all())
	}
}

func TestMemoryEventsStopWhenSinkRemoved(t *testing.T) {
	s := newSvc(t)
	var log eventLog
	s.OnEvent(log.add)
	s.OnEvent(nil)
	mustCall(t, s, "memory_search", map[string]any{"query": "anything"})
	if n := len(log.all()); n != 0 {
		t.Fatalf("%d events after removing the sink", n)
	}
}

func TestSummary(t *testing.T) {
	if got := Summary("<memory>\n</memory>"); got != "memory: checked, nothing relevant recalled" {
		t.Fatal(got)
	}
	if got := Summary("- [Decision #7] a\n"); got != "memory: 1 item recalled (#7)" {
		t.Fatal(got)
	}
	got := Summary(strings.Repeat("- [Lesson #", 1) + "1] a\n- [Fact #2] b\n- [Fact #3] c\n- [Fact #4] d\n- [Fact #5] e\n- [Fact #6] f\n- [Fact #7] g\n")
	if got != "memory: 7 items recalled (#1 #2 #3 #4 #5 +2)" {
		t.Fatal(got)
	}
}
