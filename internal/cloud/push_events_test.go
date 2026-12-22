package cloud

import (
	"slices"
	"strings"
	"testing"
)

// eventNames lists events as "name/ref", in order.
func eventNames(events []pushEvent) []string {
	out := []string{}
	for _, e := range events {
		out = append(out, e.name+"/"+e.ref)
	}
	return out
}

func TestWorkEvents(t *testing.T) {
	for _, c := range []struct {
		name, prev, next string
		want             []string
	}{
		{"nothing changed", `{"phase":"implementing"}`, `{"phase":"implementing"}`, []string{}},
		{"a plan starts waiting", `{"phase":"planning","plan_waiting":0}`, `{"phase":"awaiting_approval","plan_waiting":2}`,
			[]string{"plan/2"}},
		{"the same plan still waits", `{"plan_waiting":2}`, `{"plan_waiting":2,"title":"renamed"}`, []string{}},
		{"a newer plan waits", `{"plan_waiting":2}`, `{"plan_waiting":3}`, []string{"plan/3"}},
		{"the plan is approved", `{"plan_waiting":2}`, `{"plan_waiting":0}`, []string{}},
		{"a body without plan_waiting waits in awaiting_approval", `{"phase":"planning","plan":{"version":1}}`,
			`{"phase":"awaiting_approval","plan":{"version":1}}`, []string{"plan/1"}},
		{"plan_waiting wins over the phase", `{"phase":"planning"}`,
			`{"phase":"awaiting_approval","plan":{"version":1},"plan_waiting":0}`, []string{}},
		{"awaiting_approval with no plan yet", `{"phase":"planning"}`, `{"phase":"awaiting_approval","plan":null}`, []string{}},
		{"a new question", `{"questions":[{"entry":4}]}`, `{"questions":[{"entry":4},{"entry":9}]}`, []string{"question/9"}},
		{"sub-questions of one entry are one event", `{"questions":[]}`,
			`{"questions":[{"entry":9,"text":"a"},{"entry":9,"text":"b"}]}`, []string{"question/9"}},
		{"a question answered", `{"questions":[{"entry":4}]}`, `{"questions":[]}`, []string{}},
		{"delivered", `{"phase":"verifying"}`, `{"phase":"done"}`, []string{"delivered/"}},
		{"its pull request ready", `{"phase":"pr_open"}`, `{"phase":"draft_ready"}`, []string{"delivered/"}},
		{"in review", `{"phase":"tweaking"}`, `{"phase":"in_review"}`, []string{"delivered/"}},
		{"from one delivered phase to another", `{"phase":"draft_ready"}`, `{"phase":"in_review"}`, []string{}},
		{"merged is not news", `{"phase":"in_review"}`, `{"phase":"merged"}`, []string{}},
		{"all at once", `{"phase":"verifying"}`, `{"phase":"done","plan_waiting":5,"questions":[{"entry":1}]}`,
			[]string{"plan/5", "question/1", "delivered/"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, events, err := workEvents([]byte(c.prev), []byte(c.next))
			if err != nil {
				t.Fatal(err)
			}
			if got := eventNames(events); !slices.Equal(got, c.want) {
				t.Errorf("events = %v, want %v", got, c.want)
			}
		})
	}
}

// Only a delivery can be a person's own doing; what an agent asks never is.
func TestOnlyDeliveryIsCausedByACommand(t *testing.T) {
	_, events, err := workEvents([]byte(`{"phase":"verifying"}`), []byte(`{"phase":"done","plan_waiting":5,"questions":[{"entry":1}]}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if e.byCommand != (e.name == "delivered") {
			t.Errorf("%s: byCommand = %v", e.name, e.byCommand)
		}
	}
}

func TestSessionEvents(t *testing.T) {
	for _, c := range []struct {
		name, prev, next string
		want             []string
	}{
		{"an errand starts waiting", `{"pending_permissions":[]}`, `{"pending_permissions":[{"id":"p1"},{"id":"p2"}]}`,
			[]string{"permission/p1"}},
		{"a body from before pending permissions", `{}`, `{"pending_permissions":[{"id":"p1"}]}`, []string{"permission/p1"}},
		{"it still waits", `{"pending_permissions":[{"id":"p1"}]}`, `{"pending_permissions":[{"id":"p1"},{"id":"p2"}]}`, []string{}},
		{"permission given", `{"pending_permissions":[{"id":"p1"}]}`, `{"pending_permissions":[]}`, []string{}},
		{"a commission's session", `{"work_id":"w1","pending_permissions":[]}`,
			`{"work_id":"w1","pending_permissions":[{"id":"p1"}]}`, []string{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, events, err := sessionEvents([]byte(c.prev), []byte(c.next))
			if err != nil {
				t.Fatal(err)
			}
			if got := eventNames(events); !slices.Equal(got, c.want) {
				t.Errorf("events = %v, want %v", got, c.want)
			}
		})
	}
}

// The words are the Mac's, and the title the item's, never anything else of it.
func TestPushWordsAreTheMacs(t *testing.T) {
	title, events, err := workEvents([]byte(`{"phase":"verifying"}`),
		[]byte(`{"title":"Ship it","phase":"done","plan_waiting":1,"plan":{"version":1,"body":"secret plan"},`+
			`"questions":[{"entry":3,"text":"secret question"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	var bodies []string
	for _, e := range events {
		bodies = append(bodies, e.body)
	}
	if want := []string{"Plan ready for your approval", "Needs your decision", "Delivered"}; title != "Ship it" || !slices.Equal(bodies, want) {
		t.Errorf("title %q, bodies %v; want Ship it, %v", title, bodies, want)
	}
	title, events, err = sessionEvents([]byte(`{}`), []byte(`{"name":"Fix the build","pending_permissions":[{"id":"p","summary":"rm -rf"}]}`))
	if err != nil || title != "Fix the build" || len(events) != 1 || events[0].body != "Needs your approval" {
		t.Errorf("session: %q %+v %v", title, events, err)
	}
}

func TestPushTitles(t *testing.T) {
	if title, _, _ := workEvents([]byte(`{}`), []byte(`{"title":""}`)); title != "Commission" {
		t.Errorf("untitled commission = %q", title)
	}
	if title, _, _ := sessionEvents([]byte(`{}`), []byte(`{}`)); title != "Errand" {
		t.Errorf("unnamed errand = %q", title)
	}
	long := strings.Repeat("é", maxPushTitle+5)
	if got := pushTitle(long, "x"); got != strings.Repeat("é", maxPushTitle)+"…" {
		t.Errorf("long title cut to %d runes", len([]rune(got)))
	}
}

func TestEventsOfAnUndecodableBody(t *testing.T) {
	if _, _, err := workEvents([]byte(`{"phase":3}`), []byte(`{}`)); err == nil {
		t.Error("a previous body that does not decode gave no error")
	}
	if _, _, err := sessionEvents([]byte(`{}`), []byte(`{"pending_permissions":"x"}`)); err == nil {
		t.Error("a new body that does not decode gave no error")
	}
}
