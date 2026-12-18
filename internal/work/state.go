package work

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math/rand"
	"strings"
	"time"

	"github.com/nickreck/aimessage/internal/store"
)

// PlanHash is a short fingerprint of a plan's text, so an agent can tell at a glance whether the
// plan it remembers is the one in force.
func PlanHash(body string) string {
	sum := sha256.Sum256([]byte(body))
	return hex.EncodeToString(sum[:4])
}

// planLine says which plan is in force.
func planLine(w store.Work, plan *store.WorkPlan) string {
	if plan == nil {
		return "There is no plan yet."
	}
	return fmt.Sprintf("The plan in force is version %d (text hash %s); the owner approved version %d.", plan.Version, PlanHash(plan.Body), w.ApprovedVersion)
}

// ManagerStateText is the state block the manager gets in-band whenever its conversation was
// resumed or restarted, because its system prompt is frozen on resume: the phase, the plan in
// force, the autonomy policy as it is now, and what is open. get_work_state returns all of it in full.
func ManagerStateText(w store.Work, p Policy, plan *store.WorkPlan) string {
	return fmt.Sprintf("State now: phase %s. %s\nAutonomy policy in force (this replaces any earlier one):\n%s", w.Phase, planLine(w, plan), p.Render())
}

// WorkerStateText is the worker's state block: the plan in force.
func WorkerStateText(w store.Work, plan *store.WorkPlan) string {
	return fmt.Sprintf("State now: phase %s. %s If your copy of the plan differs, call get_plan.", w.Phase, planLine(w, plan))
}

// afterPause turns a "resumed after a restart" message into the one for a pause the owner ended.
func afterPause(msg string) string {
	return strings.Replace(msg, "The aimessage daemon restarted and your session was resumed.",
		"The owner paused this work and has now resumed it. Any turn you had in progress was interrupted.", 1)
}

// Backoff for failed sends and relaunches: doubling from backoffBase up to backoffMax, with jitter,
// so a broken session is not hammered every tick and many work items do not retry in step.
const (
	backoffBase = 2 * time.Second
	backoffMax  = time.Minute
	// maxSendFailures is how many sends to one session may fail in a row before the owner is told.
	maxSendFailures = 8
)

// DefaultBackoff is the delay after the given number of failures in a row (1 is the first).
func DefaultBackoff(failures int, rnd func() float64) time.Duration {
	if failures < 1 {
		return 0
	}
	d := backoffBase
	for i := 1; i < failures && d < backoffMax; i++ {
		d *= 2
	}
	if d > backoffMax {
		d = backoffMax
	}
	if rnd == nil {
		rnd = rand.Float64
	}
	// 75% to 125% of the delay.
	return time.Duration(float64(d) * (0.75 + 0.5*rnd()))
}
