package status

import (
	"fmt"
	"time"
)

// SettleAfter is how long a session must look finished (turn over, nothing
// running) before it counts as waiting. A pause between two responses of the
// same job must not notify the owner.
const SettleAfter = 5 * time.Second

// State is where a session is. Settling is internal: the turn looks over, but
// the session still shows as working until it has stayed quiet for SettleAfter.
type State string

const (
	Working  State = "working"
	Settling State = "settling"
	Waiting  State = "waiting"
	Approval State = "approval"
	Finished State = "finished"
	Stopped  State = "stopped"
)

// Public is the state as stored and sent on the wire; Settling shows as working.
func (s State) Public() string {
	if s == Settling {
		return string(Working)
	}
	return string(s)
}

// Live reports whether the state is one a running session can be in.
func (s State) Live() bool { return s != Finished && s != Stopped }

// Report is what the session's platform last said it was doing: "" (nothing yet),
// "working", "waiting" or "approval". It is stored as-is so a restart can restore it.
type Report string

const (
	ReportNone     Report = ""
	ReportWorking  Report = "working"
	ReportWaiting  Report = "waiting"
	ReportApproval Report = "approval"
)

// Kind names one thing that can happen to a session.
type Kind string

const (
	// Lifecycle.
	Launched      Kind = "launched"
	ProcessExited Kind = "process-exited"
	Killed        Kind = "killed"
	LaunchFailed  Kind = "launch-failed"
	// Counters for work in flight.
	ToolStarted     Kind = "tool-started"
	ToolEnded       Kind = "tool-ended"
	SubagentStarted Kind = "subagent-started"
	SubagentEnded   Kind = "subagent-ended"
	ToolsCleared    Kind = "tools-cleared"
	// Reports from the platform.
	TurnStarted   Kind = "turn-started"
	AgentBusy     Kind = "agent-busy"
	AgentIdle     Kind = "agent-idle"
	NeedsApproval Kind = "needs-approval"
	// Inferred from output timing; only used while the platform has reported nothing.
	OutputActive Kind = "output-active"
	OutputQuiet  Kind = "output-quiet"
)

// Event is one input to the session machine. Source is an opaque label saying
// where the event came from; it is stored with the state it caused.
type Event struct {
	Kind   Kind
	Source string
	// Code is the exit code of a ProcessExited event.
	Code int
}

// Transition is what an event did.
type Transition struct {
	From, To State
	// Changed is true when the public status changed (Settling is not a change).
	Changed bool
	// Notify is true when the change is one the owner should hear about.
	Notify bool
	// Rejected is true when the event is not allowed in From; nothing changed.
	Rejected bool
	Reason   string
}

// Session is the session machine and the facts it keeps.
type Session struct {
	State  State
	Report Report
	// Tools and Subagents count work reported started and not yet ended.
	Tools, Subagents int
	// QuietSince is when the session started settling; zero otherwise.
	QuietSince time.Time
	// Source and Since say what last changed the public status, and when.
	Source   string
	Since    time.Time
	ExitCode *int

	pendingSource string
}

// New is a session that has just been launched.
func New(now time.Time, source string) Session {
	return Session{State: Working, Source: source, Since: now}
}

// FromRecord rebuilds a machine from stored values. A stored working status
// whose last report was waiting was settling; the settle clock restarts at the
// first Tick.
func FromRecord(status, report, source string, since time.Time, exitCode *int) Session {
	s := Session{State: Working, Report: Report(report), Source: source, Since: since, ExitCode: exitCode}
	switch State(status) {
	case Waiting, Approval, Finished, Stopped:
		s.State = State(status)
	default:
		if s.Report == ReportWaiting {
			s.State = Settling
			s.pendingSource = source
		}
	}
	return s
}

// Busy reports whether the agent is mid-turn or waiting on an approval.
func (s Session) Busy() bool { return s.State == Working || s.State == Approval }

// Apply feeds one event to the machine.
func (s *Session) Apply(ev Event, now time.Time) Transition {
	from := s.State
	switch ev.Kind {
	case Launched:
		s.Tools, s.Subagents, s.Report, s.ExitCode, s.QuietSince = 0, 0, ReportNone, nil, time.Time{}
		s.Source, s.Since = ev.Source, now
		s.State = Working
		return s.done(from, ev, now)
	case Killed, LaunchFailed:
		s.Tools, s.Subagents, s.QuietSince = 0, 0, time.Time{}
		if ev.Kind == Killed {
			code := -1
			s.ExitCode = &code
		}
		s.State = Stopped
		return s.done(from, ev, now)
	case ProcessExited:
		if !from.Live() {
			return reject(from, "process exit after the session ended")
		}
		code := ev.Code
		s.ExitCode = &code
		s.Tools, s.Subagents, s.QuietSince = 0, 0, time.Time{}
		if code == 0 {
			s.State = Finished
		} else {
			s.State = Stopped
		}
		return s.done(from, ev, now)
	}
	if !from.Live() {
		return reject(from, fmt.Sprintf("%s after the session ended", ev.Kind))
	}
	target, ok := State(""), true
	switch ev.Kind {
	case ToolStarted:
		s.Tools++
	case ToolEnded:
		s.Tools = max(0, s.Tools-1)
	case SubagentStarted:
		s.Subagents++
	case SubagentEnded:
		s.Subagents = max(0, s.Subagents-1)
	case ToolsCleared:
		s.Tools = 0
	case TurnStarted:
		s.Tools, s.Subagents = 0, 0
		s.Report = ReportWorking
	case AgentBusy:
		s.Report = ReportWorking
	case AgentIdle:
		s.Report = ReportWaiting
	case NeedsApproval:
		s.Report = ReportApproval
	case OutputActive, OutputQuiet:
		if s.Report != ReportNone {
			ok = false
			break
		}
		if ev.Kind == OutputActive {
			target = Working
		} else {
			target = Waiting
		}
	default:
		return reject(from, fmt.Sprintf("unknown event %q", ev.Kind))
	}
	if !ok {
		return s.done(from, ev, now)
	}
	switch s.Report {
	case ReportApproval:
		target = Approval
	case ReportWorking:
		target = Working
	case ReportWaiting:
		target = Waiting
		if s.Tools+s.Subagents > 0 {
			target = Working
		}
	}
	if target != "" {
		s.moveToward(target, ev, now)
	}
	return s.done(from, ev, now)
}

// moveToward walks a live session to the state its facts ask for.
func (s *Session) moveToward(target State, ev Event, now time.Time) {
	switch {
	case target == Waiting && s.State == Working:
		s.State = Settling
		s.QuietSince = now
		s.pendingSource = ev.Source
	case target == Waiting && s.State == Settling:
		// Keep waiting for the quiet period to pass.
	case target == Working && s.State == Settling:
		s.State = Working
		s.QuietSince = time.Time{}
	default:
		s.State = target
		s.QuietSince = time.Time{}
	}
}

// Tick moves a settling session to waiting once it has stayed quiet long enough.
func (s *Session) Tick(now time.Time) Transition {
	from := s.State
	if from != Settling {
		return Transition{From: from, To: from}
	}
	if s.QuietSince.IsZero() {
		s.QuietSince = now
	}
	if now.Sub(s.QuietSince) < SettleAfter {
		return Transition{From: from, To: from}
	}
	return s.settle(now)
}

// SettleNow ends a settling session's quiet period at once.
func (s *Session) SettleNow(now time.Time) Transition {
	if s.State != Settling {
		return Transition{From: s.State, To: s.State}
	}
	return s.settle(now)
}

func (s *Session) settle(now time.Time) Transition {
	s.State = Waiting
	s.QuietSince = time.Time{}
	s.Source, s.Since = s.pendingSource, now
	return result(Settling, Waiting)
}

// done closes out an event: it stamps Source and Since when the public status
// changed (a launch always stamps them) and builds the Transition.
func (s *Session) done(from State, ev Event, now time.Time) Transition {
	tr := result(from, s.State)
	if tr.Changed {
		s.Source, s.Since = ev.Source, now
	}
	return tr
}

func result(from, to State) Transition {
	changed := from.Public() != to.Public()
	notify := false
	if changed {
		switch to.Public() {
		case string(Waiting), string(Approval), string(Finished):
			notify = true
		}
	}
	return Transition{From: from, To: to, Changed: changed, Notify: notify}
}

func reject(from State, reason string) Transition {
	return Transition{From: from, To: from, Rejected: true, Reason: reason}
}

// Combine merges two transitions applied one after the other.
func Combine(a, b Transition) Transition {
	out := result(a.From, b.To)
	out.Rejected = a.Rejected && b.Rejected
	if b.Reason != "" {
		out.Reason = b.Reason
	} else {
		out.Reason = a.Reason
	}
	return out
}
