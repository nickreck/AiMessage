package cloud

import (
	"cmp"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/nickreck/guild/internal/cloud/wire"
)

// pushEvent is one thing a record change tells people. Its words are the Mac's notification
// texts and never the item's content: a push goes through Apple's servers.
type pushEvent struct {
	// name says what happened; with ref it keeps the event from being pushed twice.
	name string
	// ref says which one: a plan version or a ledger entry, "" for what happens once.
	ref  string
	body string
	// byCommand marks what a person's own command can bring about directly, so the sender of
	// that command is not told about it.
	byCommand bool
}

// Push event names.
const (
	eventPlan       = "plan"
	eventQuestion   = "question"
	eventPermission = "permission"
	eventDelivered  = "delivered"
)

// lifelongEvents happen once in an item's life, so they stay remembered as pushed; the others
// are forgotten pushMemory after they were pushed.
var lifelongEvents = []string{eventDelivered}

// pushDeriver reads the body a record had and the one it has now, and returns the title of its
// notifications and what newly happened.
type pushDeriver func(prev, next []byte) (title string, events []pushEvent, err error)

// pushDerivers are the record kinds that can call for a push.
var pushDerivers = map[string]pushDeriver{
	wire.KindWork:    workEvents,
	wire.KindSession: sessionEvents,
}

// maxPushTitle is the most runes of an item's title a notification shows.
const maxPushTitle = 120

// workPush is what a commission's body says about what waits on its owner. PlanWaiting is the
// plan version waiting for approval (0 for none); a body without it waits on its plan while its
// phase is awaiting_approval.
type workPush struct {
	Title       string `json:"title"`
	Phase       string `json:"phase"`
	PlanWaiting *int   `json:"plan_waiting"`
	Plan        *struct {
		Version int `json:"version"`
	} `json:"plan"`
	Questions []struct {
		Entry int64 `json:"entry"`
	} `json:"questions"`
}

func (w workPush) planWaiting() int {
	switch {
	case w.PlanWaiting != nil:
		return *w.PlanWaiting
	case w.Phase == "awaiting_approval" && w.Plan != nil:
		return w.Plan.Version
	}
	return 0
}

// deliveredPhases are the phases in which a commission's work is delivered: finished, or its
// pull request ready.
var deliveredPhases = map[string]bool{"done": true, "draft_ready": true, "in_review": true}

// workEvents finds a plan newly waiting for approval, each new open question, and the
// commission being delivered.
func workEvents(prevBody, nextBody []byte) (string, []pushEvent, error) {
	var prev, next workPush
	if err := decodeBodies(prevBody, nextBody, &prev, &next); err != nil {
		return "", nil, err
	}
	var events []pushEvent
	if v := next.planWaiting(); v > 0 && v != prev.planWaiting() {
		events = append(events, pushEvent{name: eventPlan, ref: strconv.Itoa(v), body: "Plan ready for your approval"})
	}
	asked := make(map[int64]bool, len(prev.Questions))
	for _, q := range prev.Questions {
		asked[q.Entry] = true
	}
	for _, q := range next.Questions {
		if !asked[q.Entry] {
			asked[q.Entry] = true
			events = append(events, pushEvent{name: eventQuestion, ref: strconv.FormatInt(q.Entry, 10), body: "Needs your decision"})
		}
	}
	if deliveredPhases[next.Phase] && !deliveredPhases[prev.Phase] {
		events = append(events, pushEvent{name: eventDelivered, body: "Delivered", byCommand: true})
	}
	return pushTitle(next.Title, "Commission"), events, nil
}

// sessionPush is what a session's body says about what waits on its owner.
type sessionPush struct {
	Name               string `json:"name"`
	WorkID             string `json:"work_id"`
	PendingPermissions []struct {
		ID string `json:"id"`
	} `json:"pending_permissions"`
}

// sessionEvents finds an errand that starts waiting for permission. A commission's sessions are
// left to the commission's own notifications.
func sessionEvents(prevBody, nextBody []byte) (string, []pushEvent, error) {
	var prev, next sessionPush
	if err := decodeBodies(prevBody, nextBody, &prev, &next); err != nil {
		return "", nil, err
	}
	var events []pushEvent
	if next.WorkID == "" && len(prev.PendingPermissions) == 0 && len(next.PendingPermissions) > 0 {
		events = append(events, pushEvent{name: eventPermission, ref: next.PendingPermissions[0].ID, body: "Needs your approval"})
	}
	return pushTitle(next.Name, "Errand"), events, nil
}

func decodeBodies(prevBody, nextBody []byte, prev, next any) error {
	if err := json.Unmarshal(prevBody, prev); err != nil {
		return fmt.Errorf("the previous body: %w", err)
	}
	if err := json.Unmarshal(nextBody, next); err != nil {
		return fmt.Errorf("the new body: %w", err)
	}
	return nil
}

// pushTitle is an item's title cut to maxPushTitle runes, or fallback when it has none.
func pushTitle(title, fallback string) string {
	if r := []rune(title); len(r) > maxPushTitle {
		title = string(r[:maxPushTitle]) + "…"
	}
	return cmp.Or(title, fallback)
}
