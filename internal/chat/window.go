package chat

import (
	"encoding/json"
	"strings"
)

// MaxWindow is the most messages one request may ask for.
const MaxWindow = 500

// NeedsActivity reports whether a message still matters to a client's running-work strip even
// when it is far back in the thread: a tool call with no result yet, a command started in the
// background that has not finished, or a call that stops one.
func NeedsActivity(m Message) bool {
	for _, p := range m.Parts {
		if p.Type != PartTool {
			continue
		}
		switch {
		case !p.Done:
			return true
		case p.Tool == "KillShell" || p.Tool == "TaskStop":
			return true
		case p.Tool == "Bash" && !p.Finished && runsInBackground(p.Input):
			return true
		}
	}
	return false
}

func runsInBackground(input string) bool {
	var args struct {
		Background bool `json:"run_in_background"`
	}
	if strings.TrimSpace(input) == "" || json.Unmarshal([]byte(input), &args) != nil {
		return false
	}
	return args.Background
}

// Windowed returns the snapshot cut to its last limit messages. Messages before the window that
// NeedsActivity go in Active. A limit of zero or less leaves the snapshot whole.
func (s Snapshot) Windowed(limit int) Snapshot {
	if limit <= 0 || len(s.Messages) <= limit {
		return s
	}
	cut := len(s.Messages) - limit
	for _, m := range s.Messages[:cut] {
		if NeedsActivity(m) {
			s.Active = append(s.Active, m)
		}
	}
	s.Messages = s.Messages[cut:]
	s.HasOlder = true
	return s
}

// Page is a run of messages next to one the client already has.
type Page struct {
	Messages []Message `json:"messages"`
	HasOlder bool      `json:"has_older"`
	HasNewer bool      `json:"has_newer"`
	Seq      int       `json:"seq"`
	Epoch    string    `json:"epoch"`
}

// Page returns up to limit messages immediately before (or after) the message with the given id,
// in thread order. ok is false when no message has that id.
func (s Snapshot) Page(id string, before bool, limit int) (Page, bool) {
	at := -1
	for i, m := range s.Messages {
		if m.ID == id {
			at = i
			break
		}
	}
	if at < 0 {
		return Page{}, false
	}
	lo, hi := at+1, at+1+limit
	if before {
		lo, hi = at-limit, at
	}
	if lo < 0 {
		lo = 0
	}
	if hi > len(s.Messages) {
		hi = len(s.Messages)
	}
	return Page{Messages: append([]Message{}, s.Messages[lo:hi]...), HasOlder: lo > 0, HasNewer: hi < len(s.Messages),
		Seq: s.Seq, Epoch: s.Epoch}, true
}
