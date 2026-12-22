package wire

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Record kinds. A record of an owned kind is changed only by the machine that first wrote it;
// a record of a shared kind by any machine with push access, the highest version winning.
const (
	KindWork         = "work"
	KindSession      = "session"
	KindChat         = "chat"
	KindTodo         = "todo"
	KindMemory       = "memory"
	KindRepoSettings = "repo_settings"
)

// KindMachine is the command kind whose target is a machine rather than a record.
const KindMachine = "machine"

// recordKinds maps each record kind to whether it is owned.
var recordKinds = map[string]bool{
	KindWork: true, KindSession: true, KindChat: true, KindTodo: true,
	KindMemory: false, KindRepoSettings: false,
}

// IsRecordKind reports whether kind is a record kind.
func IsRecordKind(kind string) bool {
	_, ok := recordKinds[kind]
	return ok
}

// IsOwnedKind reports whether records of kind belong to the machine that first wrote them.
func IsOwnedKind(kind string) bool { return recordKinds[kind] }

// Command actions.
const (
	ActionWorkAnswer     = "work.answer"
	ActionWorkApprove    = "work.approve"
	ActionWorkReject     = "work.reject"
	ActionWorkMessage    = "work.message"
	ActionChatSend       = "chat.send"
	ActionChatPermission = "chat.permission"
	ActionTodoUpdate     = "todo.update"
	ActionWorkCreate     = "work.create"
)

// WorkAnswerArgs answers an open question of a work item: answers keyed by question, free
// text, or you_decide to hand the decision to the manager.
type WorkAnswerArgs struct {
	Entry     int64             `json:"entry"`
	Answers   map[string]string `json:"answers,omitempty"`
	Text      string            `json:"text,omitempty"`
	YouDecide bool              `json:"you_decide,omitempty"`
}

// PlanDecisionArgs approves or rejects a plan version; a rejection needs a reason.
type PlanDecisionArgs struct {
	Version int    `json:"version"`
	Reason  string `json:"reason,omitempty"`
}

// TextArgs is a message to a work item's manager (work.message) or to a session (chat.send).
type TextArgs struct {
	Text string `json:"text"`
}

// ChatPermissionArgs answers a session's permission request.
type ChatPermissionArgs struct {
	ID    string `json:"id"`
	Allow bool   `json:"allow"`
}

// TodoUpdateArgs changes the fields it sets on a todo.
type TodoUpdateArgs struct {
	Title *string `json:"title,omitempty"`
	Done  *bool   `json:"done,omitempty"`
	Notes *string `json:"notes,omitempty"`
}

// WorkCreateArgs starts a commission or an errand on the target machine.
type WorkCreateArgs struct {
	Kind      string `json:"kind"`
	Objective string `json:"objective"`
	Title     string `json:"title,omitempty"`
}

// actionSpec is the target kind of an action and the check of its arguments.
type actionSpec struct {
	kind  string
	check func(args []byte) error
}

var actions = map[string]actionSpec{
	ActionWorkAnswer: {KindWork, argsCheck(func(a WorkAnswerArgs) error {
		if a.Entry <= 0 {
			return errors.New("entry is required")
		}
		if len(a.Answers) == 0 && strings.TrimSpace(a.Text) == "" && !a.YouDecide {
			return errors.New("give answers, text or you_decide")
		}
		return nil
	})},
	ActionWorkApprove: {KindWork, argsCheck(func(a PlanDecisionArgs) error { return requireVersion(a) })},
	ActionWorkReject: {KindWork, argsCheck(func(a PlanDecisionArgs) error {
		if err := requireVersion(a); err != nil {
			return err
		}
		return requireText("reason", a.Reason)
	})},
	ActionWorkMessage: {KindWork, argsCheck(func(a TextArgs) error { return requireText("text", a.Text) })},
	ActionChatSend:    {KindSession, argsCheck(func(a TextArgs) error { return requireText("text", a.Text) })},
	ActionChatPermission: {KindSession, argsCheck(func(a ChatPermissionArgs) error {
		return requireText("id", a.ID)
	})},
	ActionTodoUpdate: {KindTodo, argsCheck(func(a TodoUpdateArgs) error {
		if a.Title == nil && a.Done == nil && a.Notes == nil {
			return errors.New("set title, done or notes")
		}
		if a.Title != nil {
			return requireText("title", *a.Title)
		}
		return nil
	})},
	ActionWorkCreate: {KindMachine, argsCheck(func(a WorkCreateArgs) error {
		if a.Kind != "commission" && a.Kind != "errand" {
			return fmt.Errorf("kind must be commission or errand, not %q", a.Kind)
		}
		return requireText("objective", a.Objective)
	})},
}

// CheckCommand checks that action is a known action on kind and that args fit it. Absent args
// count as an empty object.
func CheckCommand(kind, action string, args json.RawMessage) error {
	spec, ok := actions[action]
	if !ok {
		return fmt.Errorf("unknown action %q", action)
	}
	if spec.kind != kind {
		return fmt.Errorf("%s acts on kind %s, not %q", action, spec.kind, kind)
	}
	if len(bytes.TrimSpace(args)) == 0 {
		args = []byte("{}")
	}
	if err := spec.check(args); err != nil {
		return fmt.Errorf("%s: %w", action, err)
	}
	return nil
}

// argsCheck decodes args strictly into T and runs check on the result.
func argsCheck[T any](check func(T) error) func([]byte) error {
	return func(args []byte) error {
		var a T
		dec := json.NewDecoder(bytes.NewReader(args))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&a); err != nil {
			return fmt.Errorf("bad args: %w", err)
		}
		if err := dec.Decode(new(json.RawMessage)); err != io.EOF {
			return errors.New("bad args: more than one JSON value")
		}
		return check(a)
	}
}

func requireVersion(a PlanDecisionArgs) error {
	if a.Version <= 0 {
		return errors.New("version is required")
	}
	return nil
}

func requireText(field, s string) error {
	if strings.TrimSpace(s) == "" {
		return fmt.Errorf("%s is required", field)
	}
	return nil
}

// Slug returns the sync key of a GitHub repo, "owner/repo" lowercased, or an error when owner
// or repo is not a GitHub name.
func Slug(owner, repo string) (string, error) {
	owner, repo = strings.ToLower(owner), strings.ToLower(repo)
	if !validName(owner, 39) || strings.HasPrefix(owner, ".") {
		return "", fmt.Errorf("%q is not a GitHub owner", owner)
	}
	if !validName(repo, 100) || repo == "." || repo == ".." {
		return "", fmt.Errorf("%q is not a GitHub repo name", repo)
	}
	return owner + "/" + repo, nil
}

// ParseSlug checks an "owner/repo" string and returns it lowercased.
func ParseSlug(s string) (string, error) {
	owner, repo, ok := strings.Cut(s, "/")
	if !ok {
		return "", fmt.Errorf("%q is not owner/repo", s)
	}
	return Slug(owner, repo)
}

// validName reports whether s is 1..max of the characters GitHub allows in names.
func validName(s string, max int) bool {
	if s == "" || len(s) > max {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return true
}

// MaxIDLen is the longest record or machine id.
const MaxIDLen = 256

// CheckID checks a record id: 1..MaxIDLen bytes of UTF-8 without control characters or
// surrounding spaces. A chat id holds a slash ("<session>/<index>").
func CheckID(id string) error {
	if id == "" || len(id) > MaxIDLen || !utf8.ValidString(id) || strings.TrimSpace(id) != id {
		return fmt.Errorf("bad id %q", id)
	}
	for _, r := range id {
		if unicode.IsControl(r) {
			return fmt.Errorf("bad id %q", id)
		}
	}
	return nil
}

// CheckMachineID checks a machine id: 1..MaxIDLen letters, digits, '-', '_' or '.'.
func CheckMachineID(id string) error {
	if !validName(strings.ToLower(id), MaxIDLen) {
		return fmt.Errorf("bad machine id %q", id)
	}
	return nil
}

// CheckPresence checks a presence PUT: a machine id, at most MaxPresenceItems items, each a work
// item or session with a good id, and no item twice.
func CheckPresence(p PresencePut) error {
	if err := CheckMachineID(p.MachineID); err != nil {
		return err
	}
	if len(p.Items) > MaxPresenceItems {
		return fmt.Errorf("%d items, at most %d", len(p.Items), MaxPresenceItems)
	}
	seen := make(map[PresenceItem]bool, len(p.Items))
	for _, it := range p.Items {
		if it.Kind != KindWork && it.Kind != KindSession {
			return fmt.Errorf("presence kind must be %s or %s, not %q", KindWork, KindSession, it.Kind)
		}
		if err := CheckID(it.ID); err != nil {
			return err
		}
		key := PresenceItem{Kind: it.Kind, ID: it.ID}
		if seen[key] {
			return fmt.Errorf("%s %q is listed twice", it.Kind, it.ID)
		}
		seen[key] = true
	}
	return nil
}
