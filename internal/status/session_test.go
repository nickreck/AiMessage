package status

import (
	"testing"
	"time"
)

var t0 = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

// seed builds a session in each state with a report that fits it.
func seed(st State) Session {
	s := Session{State: st, Since: t0}
	switch st {
	case Working:
		s.Report = ReportWorking
	case Settling:
		s.Report = ReportWaiting
		s.QuietSince = t0
		s.pendingSource = "seed"
	case Waiting:
		s.Report = ReportWaiting
	case Approval:
		s.Report = ReportApproval
	}
	return s
}

type want struct {
	to       State
	changed  bool
	notify   bool
	rejected bool
}

func TestEveryStateAndEvent(t *testing.T) {
	live := []State{Working, Settling, Waiting, Approval}
	ended := []State{Finished, Stopped}
	all := append(append([]State{}, live...), ended...)

	rej := func(st State) want { return want{to: st, rejected: true} }
	same := func(st State) want { return want{to: st} }

	table := map[Kind]map[State]want{
		Launched: {
			Working: same(Working), Settling: {to: Working}, Waiting: {to: Working, changed: true},
			Approval: {to: Working, changed: true}, Finished: {to: Working, changed: true}, Stopped: {to: Working, changed: true},
		},
		Killed: {
			Working: {to: Stopped, changed: true}, Settling: {to: Stopped, changed: true}, Waiting: {to: Stopped, changed: true},
			Approval: {to: Stopped, changed: true}, Finished: {to: Stopped, changed: true}, Stopped: same(Stopped),
		},
		LaunchFailed: {
			Working: {to: Stopped, changed: true}, Settling: {to: Stopped, changed: true}, Waiting: {to: Stopped, changed: true},
			Approval: {to: Stopped, changed: true}, Finished: {to: Stopped, changed: true}, Stopped: same(Stopped),
		},
		ProcessExited: {
			Working: {to: Finished, changed: true, notify: true}, Settling: {to: Finished, changed: true, notify: true},
			Waiting: {to: Finished, changed: true, notify: true}, Approval: {to: Finished, changed: true, notify: true},
			Finished: rej(Finished), Stopped: rej(Stopped),
		},
	}
	// Starting work holds a session at working; counters that only drop leave it be.
	start := map[State]want{
		Working: same(Working), Settling: {to: Working}, Waiting: {to: Working, changed: true},
		Approval: same(Approval), Finished: rej(Finished), Stopped: rej(Stopped),
	}
	stay := map[State]want{
		Working: same(Working), Settling: same(Settling), Waiting: same(Waiting),
		Approval: same(Approval), Finished: rej(Finished), Stopped: rej(Stopped),
	}
	busy := map[State]want{
		Working: same(Working), Settling: {to: Working}, Waiting: {to: Working, changed: true},
		Approval: {to: Working, changed: true}, Finished: rej(Finished), Stopped: rej(Stopped),
	}
	table[ToolStarted], table[SubagentStarted] = start, start
	table[ToolEnded], table[SubagentEnded], table[ToolsCleared] = stay, stay, stay
	table[TurnStarted], table[AgentBusy] = busy, busy
	table[AgentIdle] = map[State]want{
		Working: {to: Settling}, Settling: same(Settling), Waiting: same(Waiting),
		Approval: {to: Waiting, changed: true, notify: true}, Finished: rej(Finished), Stopped: rej(Stopped),
	}
	table[NeedsApproval] = map[State]want{
		Working: {to: Approval, changed: true, notify: true}, Settling: {to: Approval, changed: true, notify: true},
		Waiting: {to: Approval, changed: true, notify: true}, Approval: same(Approval), Finished: rej(Finished), Stopped: rej(Stopped),
	}
	// With a report in hand, output timing is ignored.
	table[OutputActive], table[OutputQuiet] = stay, stay

	kinds := []Kind{Launched, Killed, LaunchFailed, ProcessExited, ToolStarted, ToolEnded, SubagentStarted, SubagentEnded,
		ToolsCleared, TurnStarted, AgentBusy, AgentIdle, NeedsApproval, OutputActive, OutputQuiet}
	for _, k := range kinds {
		for _, st := range all {
			w, ok := table[k][st]
			if !ok {
				t.Fatalf("table has no row for %s from %s", k, st)
			}
			s := seed(st)
			tr := s.Apply(Event{Kind: k, Source: "test"}, t0.Add(time.Second))
			if tr.From != st || tr.To != w.to || tr.Changed != w.changed || tr.Notify != w.notify || tr.Rejected != w.rejected {
				t.Errorf("%s from %s: got %+v, want %+v", k, st, tr, w)
			}
			if s.State != w.to {
				t.Errorf("%s from %s: state %s, want %s", k, st, s.State, w.to)
			}
		}
	}
}

func TestExitCodes(t *testing.T) {
	s := seed(Working)
	tr := s.Apply(Event{Kind: ProcessExited, Code: 2, Source: "exit"}, t0)
	if tr.To != Stopped || !tr.Changed || tr.Notify {
		t.Fatalf("non-zero exit: %+v", tr)
	}
	if s.ExitCode == nil || *s.ExitCode != 2 {
		t.Fatalf("exit code %v", s.ExitCode)
	}
}

func TestSettleAtFourAndSixSeconds(t *testing.T) {
	for _, tc := range []struct {
		after time.Duration
		want  State
		notif bool
	}{{4 * time.Second, Settling, false}, {5 * time.Second, Waiting, true}, {6 * time.Second, Waiting, true}} {
		s := seed(Working)
		if tr := s.Apply(Event{Kind: AgentIdle, Source: "hook"}, t0); tr.Changed || s.State != Settling {
			t.Fatalf("idle should start settling: %+v", tr)
		}
		tr := s.Tick(t0.Add(tc.after))
		if s.State != tc.want || tr.Changed != tc.notif || tr.Notify != tc.notif {
			t.Errorf("after %s: state %s tr %+v", tc.after, s.State, tr)
		}
		if tc.notif && s.Source != "hook" {
			t.Errorf("source %q, want the idle event's", s.Source)
		}
	}
}

func TestBusyAgainDuringSettleCancelsIt(t *testing.T) {
	s := seed(Working)
	s.Apply(Event{Kind: AgentIdle}, t0)
	s.Apply(Event{Kind: AgentBusy}, t0.Add(3*time.Second))
	if s.State != Working || !s.QuietSince.IsZero() {
		t.Fatalf("state %s quiet %v", s.State, s.QuietSince)
	}
	if tr := s.Tick(t0.Add(30 * time.Second)); tr.Changed {
		t.Fatalf("a working session must not settle: %+v", tr)
	}
}

func TestSubagentHoldsWorkingAfterStop(t *testing.T) {
	s := seed(Working)
	s.Apply(Event{Kind: SubagentStarted}, t0)
	s.Apply(Event{Kind: ToolStarted}, t0)
	// Stop: the turn's tools are cleared, then the agent reports idle.
	s.Apply(Event{Kind: ToolsCleared}, t0)
	s.Apply(Event{Kind: AgentIdle}, t0)
	if s.State != Working {
		t.Fatalf("a running subagent holds working, got %s", s.State)
	}
	s.Apply(Event{Kind: SubagentEnded}, t0.Add(time.Second))
	if s.State != Settling {
		t.Fatalf("after the subagent ends the session settles, got %s", s.State)
	}
}

func TestApprovalIsNotHeldByCounts(t *testing.T) {
	s := seed(Working)
	s.Apply(Event{Kind: ToolStarted}, t0)
	s.Apply(Event{Kind: SubagentStarted}, t0)
	if tr := s.Apply(Event{Kind: NeedsApproval}, t0); s.State != Approval || !tr.Notify {
		t.Fatalf("approval must show at once: %s %+v", s.State, tr)
	}
}

func TestApprovalToWaitingIsImmediate(t *testing.T) {
	s := seed(Approval)
	tr := s.Apply(Event{Kind: AgentIdle}, t0)
	if s.State != Waiting || !tr.Changed {
		t.Fatalf("state %s", s.State)
	}
}

func TestCountersClampAtZero(t *testing.T) {
	s := seed(Working)
	s.Apply(Event{Kind: ToolEnded}, t0)
	s.Apply(Event{Kind: SubagentEnded}, t0)
	s.Apply(Event{Kind: ToolStarted}, t0)
	if s.Tools != 1 || s.Subagents != 0 {
		t.Fatalf("tools %d subagents %d", s.Tools, s.Subagents)
	}
}

func TestTurnStartedResetsCounters(t *testing.T) {
	s := seed(Working)
	s.Apply(Event{Kind: ToolStarted}, t0)
	s.Apply(Event{Kind: SubagentStarted}, t0)
	s.Apply(Event{Kind: TurnStarted}, t0)
	if s.Tools != 0 || s.Subagents != 0 {
		t.Fatalf("tools %d subagents %d", s.Tools, s.Subagents)
	}
}

func TestLateHookAfterExitIsRejected(t *testing.T) {
	s := seed(Working)
	s.Apply(Event{Kind: ProcessExited, Source: "exit"}, t0)
	tr := s.Apply(Event{Kind: AgentBusy, Source: "hook"}, t0.Add(time.Second))
	if !tr.Rejected || s.State != Finished || s.Report != ReportWorking {
		t.Fatalf("state %s tr %+v", s.State, tr)
	}
	if s.Source != "exit" {
		t.Fatalf("source %q", s.Source)
	}
}

func TestKilledThenCleanExitStaysStopped(t *testing.T) {
	s := seed(Working)
	s.Apply(Event{Kind: Killed, Source: "kill"}, t0)
	tr := s.Apply(Event{Kind: ProcessExited, Code: 0, Source: "exit"}, t0.Add(time.Second))
	if s.State != Stopped || tr.Notify || s.ExitCode == nil || *s.ExitCode != -1 {
		t.Fatalf("state %s exit %v tr %+v", s.State, s.ExitCode, tr)
	}
}

func TestOutputTimingOnlyWithoutAReport(t *testing.T) {
	s := New(t0, "launch")
	if tr := s.Apply(Event{Kind: OutputQuiet, Source: "fallback"}, t0); s.State != Settling || tr.Changed {
		t.Fatalf("quiet output starts settling: %s", s.State)
	}
	if tr := s.Tick(t0.Add(SettleAfter)); s.State != Waiting || !tr.Notify || s.Source != "fallback" {
		t.Fatalf("settled: %s %+v %q", s.State, tr, s.Source)
	}
	s.Apply(Event{Kind: OutputActive, Source: "fallback"}, t0.Add(6*time.Second))
	if s.State != Working {
		t.Fatalf("output wakes it: %s", s.State)
	}
	// Once the platform reported, silence says nothing.
	s.Apply(Event{Kind: AgentBusy}, t0.Add(7*time.Second))
	s.Apply(Event{Kind: OutputQuiet}, t0.Add(8*time.Second))
	if s.State != Working {
		t.Fatalf("silence must not override a working report: %s", s.State)
	}
	// A counter event with no report changes nothing.
	n := New(t0, "launch")
	n.Apply(Event{Kind: ToolStarted}, t0)
	if n.State != Working || n.Tools != 1 {
		t.Fatalf("%+v", n)
	}
}

func TestFromRecord(t *testing.T) {
	code := 3
	cases := []struct {
		status, report string
		want           State
	}{
		{"working", "waiting", Settling}, {"working", "working", Working}, {"working", "", Working},
		{"waiting", "waiting", Waiting}, {"approval", "approval", Approval},
		{"finished", "", Finished}, {"stopped", "", Stopped}, {"", "", Working},
	}
	for _, c := range cases {
		s := FromRecord(c.status, c.report, "hook", t0, &code)
		if s.State != c.want || s.Report != Report(c.report) || s.Since != t0 || s.ExitCode != &code {
			t.Errorf("%q/%q: %+v", c.status, c.report, s)
		}
		if s.State.Public() != c.status && c.status != "" && c.status != "working" {
			t.Errorf("public %q", s.State.Public())
		}
	}
	s := FromRecord("working", "waiting", "hook", t0, nil)
	if tr := s.Tick(t0.Add(time.Hour)); tr.Changed || s.QuietSince.IsZero() {
		t.Fatalf("first tick starts the clock: %+v", tr)
	}
	if tr := s.Tick(t0.Add(time.Hour + SettleAfter)); !tr.Changed || s.State != Waiting || s.Source != "hook" {
		t.Fatalf("%+v %+v", tr, s)
	}
}

func TestSettleNowAndBusy(t *testing.T) {
	s := seed(Settling)
	if tr := s.SettleNow(t0); s.State != Waiting || !tr.Notify {
		t.Fatalf("%+v", tr)
	}
	if tr := s.SettleNow(t0); tr.Changed {
		t.Fatal("not settling any more")
	}
	for st, want := range map[State]bool{Working: true, Approval: true, Settling: false, Waiting: false, Finished: false, Stopped: false} {
		if got := (Session{State: st}).Busy(); got != want {
			t.Errorf("Busy(%s) = %v", st, got)
		}
	}
}

func TestLaunchedResetsFacts(t *testing.T) {
	s := seed(Working)
	s.Apply(Event{Kind: ToolStarted}, t0)
	s.Apply(Event{Kind: ProcessExited, Code: 1}, t0)
	s.Apply(Event{Kind: Launched, Source: "launch"}, t0.Add(time.Second))
	if s.State != Working || s.Tools != 0 || s.Report != ReportNone || s.ExitCode != nil || s.Source != "launch" {
		t.Fatalf("%+v", s)
	}
}

func TestCombine(t *testing.T) {
	a := Transition{From: Working, To: Settling}
	b := Transition{From: Settling, To: Waiting, Changed: true, Notify: true}
	if c := Combine(a, b); c.From != Working || c.To != Waiting || !c.Changed || !c.Notify {
		t.Fatalf("%+v", c)
	}
}
