package chat

import (
	"fmt"
	"testing"
)

func bashMsg(id, input string, finished bool) Message {
	return Message{ID: id, Role: RoleAssistant, Parts: []Part{{Type: PartTool, Tool: "Bash", Input: input, Done: true, Finished: finished}}}
}

func TestNeedsActivity(t *testing.T) {
	cases := []struct {
		name string
		m    Message
		want bool
	}{
		{"text", Message{Parts: []Part{{Type: PartText}}}, false},
		{"unfinished tool", Message{Parts: []Part{{Type: PartTool, Tool: "Read"}}}, true},
		{"done tool", Message{Parts: []Part{{Type: PartTool, Tool: "Read", Done: true}}}, false},
		{"background bash", bashMsg("a", `{"command":"x","run_in_background":true}`, false), true},
		{"finished background bash", bashMsg("a", `{"run_in_background":true}`, true), false},
		{"foreground bash", bashMsg("a", `{"command":"x"}`, false), false},
		{"kill", Message{Parts: []Part{{Type: PartTool, Tool: "KillShell", Done: true}}}, true},
	}
	for _, c := range cases {
		if got := NeedsActivity(c.m); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

func threadOf(n int) Snapshot {
	s := Snapshot{Seq: 7, Epoch: "e"}
	for i := 0; i < n; i++ {
		s.Messages = append(s.Messages, Message{ID: fmt.Sprint("m", i), Role: RoleUser})
	}
	return s
}

func TestWindowedKeepsTheTailAndOldActivity(t *testing.T) {
	s := threadOf(10)
	s.Messages[1] = bashMsg("m1", `{"run_in_background":true}`, false)
	w := s.Windowed(3)
	if len(w.Messages) != 3 || w.Messages[0].ID != "m7" || !w.HasOlder {
		t.Fatalf("%+v", w)
	}
	if len(w.Active) != 1 || w.Active[0].ID != "m1" {
		t.Fatalf("active %+v", w.Active)
	}
	if all := s.Windowed(0); len(all.Messages) != 10 || all.HasOlder {
		t.Fatalf("no limit: %+v", all)
	}
	if all := s.Windowed(10); all.HasOlder {
		t.Fatal("whole thread fits")
	}
}

func TestPage(t *testing.T) {
	s := threadOf(10)
	p, ok := s.Page("m5", true, 3)
	if !ok || len(p.Messages) != 3 || p.Messages[0].ID != "m2" || p.Messages[2].ID != "m4" || !p.HasOlder || !p.HasNewer {
		t.Fatalf("%+v", p)
	}
	p, _ = s.Page("m2", true, 5)
	if len(p.Messages) != 2 || p.HasOlder || !p.HasNewer {
		t.Fatalf("%+v", p)
	}
	p, _ = s.Page("m6", false, 5)
	if len(p.Messages) != 3 || p.Messages[0].ID != "m7" || p.HasNewer || !p.HasOlder || p.Seq != 7 {
		t.Fatalf("%+v", p)
	}
	if _, ok := s.Page("nope", true, 3); ok {
		t.Fatal("unknown id")
	}
}
