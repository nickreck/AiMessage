package wire

import (
	"bytes"
	"encoding/hex"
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
	ActionWorkPause      = "work.pause"
	ActionWorkResume     = "work.resume"
	ActionWorkCancel     = "work.cancel"
	ActionWorkClose      = "work.close"
	ActionWorkCap        = "work.cap"
	ActionWorkAutonomy   = "work.autonomy"
	ActionChatInterrupt  = "chat.interrupt"
	ActionSessionClose   = "session.close"
	ActionTodoCreate     = "todo.create"
	ActionTodoRun        = "todo.run"
)

// Autonomy levels a work.autonomy may set, the range of the Mac's involvement slider.
const (
	MinAutonomyLevel = 1
	MaxAutonomyLevel = 9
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

// WorkCapArgs sets a work item's budget in US dollars.
type WorkCapArgs struct {
	USD float64 `json:"usd"`
}

// WorkAutonomyArgs resets a work item's involvement to a preset level.
type WorkAutonomyArgs struct {
	Level int `json:"level"`
}

// TodoCreateArgs adds a todo to the target machine's list for the repo.
type TodoCreateArgs struct {
	Title string `json:"title"`
	Notes string `json:"notes,omitempty"`
}

// TodoRunArgs starts work on a todo, as an errand or as a commission.
type TodoRunArgs struct {
	As string `json:"as"`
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
	ActionWorkPause:     {KindWork, noArgs},
	ActionWorkResume:    {KindWork, noArgs},
	ActionWorkCancel:    {KindWork, noArgs},
	ActionWorkClose:     {KindWork, noArgs},
	ActionChatInterrupt: {KindSession, noArgs},
	ActionSessionClose:  {KindSession, noArgs},
	ActionWorkCap: {KindWork, argsCheck(func(a WorkCapArgs) error {
		if a.USD <= 0 {
			return errors.New("usd must be above 0")
		}
		return nil
	})},
	ActionWorkAutonomy: {KindWork, argsCheck(func(a WorkAutonomyArgs) error {
		if a.Level < MinAutonomyLevel || a.Level > MaxAutonomyLevel {
			return fmt.Errorf("level must be %d to %d", MinAutonomyLevel, MaxAutonomyLevel)
		}
		return nil
	})},
	ActionTodoCreate: {KindMachine, argsCheck(func(a TodoCreateArgs) error { return requireText("title", a.Title) })},
	ActionTodoRun: {KindTodo, argsCheck(func(a TodoRunArgs) error {
		if a.As != "errand" && a.As != "commission" {
			return fmt.Errorf("as must be errand or commission, not %q", a.As)
		}
		return nil
	})},
}

// noArgs checks the arguments of an action that takes none: only an empty object passes.
var noArgs = argsCheck(func(struct{}) error { return nil })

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

// CheckPresence checks a presence PUT: a machine id, no device or a known one, at most
// MaxPresenceItems items, each a work item or session with a good id, and no item twice.
func CheckPresence(p PresencePut) error {
	if err := CheckMachineID(p.MachineID); err != nil {
		return err
	}
	if p.Device != "" && p.Device != DeviceMac && p.Device != DevicePhone {
		return fmt.Errorf("device must be %s or %s, not %q", DeviceMac, DevicePhone, p.Device)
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

// Push token lengths, in hex characters.
const (
	minPushToken = 64
	maxPushToken = 200
)

// CheckPushDevice checks a push registration: a device id like a machine id, an APNs token of
// 64 to 200 hex characters (whole bytes) and a known environment.
func CheckPushDevice(d PushDevice) error {
	if err := CheckMachineID(d.DeviceID); err != nil {
		return fmt.Errorf("bad device id: %w", err)
	}
	if _, err := hex.DecodeString(d.Token); err != nil || len(d.Token) < minPushToken || len(d.Token) > maxPushToken {
		return fmt.Errorf("token must be %d to %d hex characters", minPushToken, maxPushToken)
	}
	if d.Environment != PushSandbox && d.Environment != PushProduction {
		return fmt.Errorf("environment must be %s or %s, not %q", PushSandbox, PushProduction, d.Environment)
	}
	return nil
}
