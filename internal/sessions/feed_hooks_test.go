package sessions

import (
	"reflect"
	"testing"

	"github.com/nickreck/aimessage/internal/status"
)

func TestHookEvents(t *testing.T) {
	k := func(kinds ...status.Kind) []status.Event {
		var out []status.Event
		for _, kind := range kinds {
			out = append(out, status.Event{Kind: kind, Source: "hook"})
		}
		return out
	}
	cases := []struct {
		name            string
		state, inflight string
		prompted        bool
		want            []status.Event
		err             bool
	}{
		{name: "prompt", state: "working", prompted: true, want: k(status.TurnStarted)},
		{name: "tool start", state: "working", inflight: "tool+", want: k(status.ToolStarted, status.AgentBusy)},
		{name: "plain working", state: "working", want: k(status.AgentBusy)},
		{name: "tool end", state: "working", inflight: "tool-", want: k(status.ToolEnded, status.AgentBusy)},
		{name: "subagent start", state: "working", inflight: "subagent+", want: k(status.SubagentStarted, status.AgentBusy)},
		{name: "subagent stop", inflight: "subagent-", want: k(status.SubagentEnded)},
		{name: "stop", state: "waiting", inflight: "turn-end", want: k(status.ToolsCleared, status.AgentIdle)},
		{name: "approval", state: "approval", want: k(status.NeedsApproval)},
		{name: "idle notification", state: "waiting", want: k(status.AgentIdle)},
		{name: "inflight alone", inflight: "tool+", want: k(status.ToolStarted)},
		{name: "unknown state", state: "sleeping", err: true},
		{name: "unknown inflight", state: "working", inflight: "tool*", err: true},
		{name: "nothing", want: nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := HookEvents(c.state, c.inflight, c.prompted)
			if (err != nil) != c.err {
				t.Fatalf("error %v, want error=%v", err, c.err)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got %+v, want %+v", got, c.want)
			}
		})
	}
}
