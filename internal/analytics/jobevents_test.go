//go:build integration

package analytics

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/usage"
)

const fixtureWork = "job000000001"

// jobPrices prices Claude at a flat rate, so the fixture's priced usage row has a known cost.
func jobPrices() usage.Table {
	return usage.Table{Version: "v", Models: []usage.Rate{{Tool: "claude", Model: "*", InputPerMillion: 10, OutputPerMillion: 100, CachedInputPerMillion: 1}}}
}

// jobFixture writes one finished job: a manager that planned, one builder with a consult and a
// relaunch, two review rounds, an owner question, two tool calls (one refused), session events and
// usage. Then the manager's session row is deleted, as a deleted session would be.
func jobFixture(t *testing.T) (*env, time.Time) {
	t.Helper()
	e := newEnv(t)
	base := day.Add(10 * time.Hour)
	at := func(sec int) time.Time { return base.Add(time.Duration(sec) * time.Second) }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	i64 := func(v int64) *int64 { return &v }

	must(e.st.SaveWork(store.Work{ID: fixtureWork, Title: "Speed up search", Repo: "api", Objective: "faster", Autonomy: 3,
		Phase: "done", ManagerSession: "mgr00001", ReviewRounds: 2, CreatedAt: base, UpdatedAt: at(220)}))
	for _, s := range []store.Session{
		{ID: "mgr00001", Name: "manager", Repo: "api", Tool: "claude", Model: "claude-opus-5-5", Effort: "high", Status: "idle",
			Role: "manager", WorkID: fixtureWork, StartedAt: base, StateAt: base},
		{ID: "bld00001", Name: "builder", Repo: "api", Tool: "claude", Model: "claude-sonnet-5-5", Effort: "medium", Status: "idle",
			Role: "worker", WorkID: fixtureWork, StartedAt: at(50), StateAt: at(50)},
		{ID: "rev00001", Name: "reviewer", Repo: "api", Tool: "claude", Model: "claude-haiku-5-5", Effort: "low", Status: "idle",
			Role: "reviewer", WorkID: fixtureWork, StartedAt: at(122), StateAt: at(122)},
	} {
		must(e.st.SaveSession(s))
	}

	add := func(sec int, en store.WorkEntry) store.WorkEntry {
		t.Helper()
		en.WorkID, en.At = fixtureWork, at(sec)
		out, _, err := e.st.AppendEntry(en)
		must(err)
		return out
	}
	add(0, store.WorkEntry{Kind: "session_started", FromRole: "system", ToRole: "owner", Title: "The manager started",
		Data: map[string]any{"session": "mgr00001", "role": "manager", "model": "claude-opus-5-5", "effort": "high", "tool": "claude"}})
	add(10, store.WorkEntry{Kind: "phase", FromRole: "system", Data: map[string]any{"from": "planning", "to": "implementing"}})
	q := add(30, store.WorkEntry{Kind: "owner_question", FromRole: "manager", ToRole: "owner", Title: "Which index?"})
	add(40, store.WorkEntry{Kind: "owner_answer", FromRole: "owner", ToRole: "manager", ReplyTo: q.ID, Title: "The big one"})
	if _, err := e.st.ResolveEntry(q.ID, at(40)); err != nil {
		t.Fatal(err)
	}
	add(50, store.WorkEntry{Kind: "piece_started", FromRole: "system", ToRole: "owner", Title: "Builder started",
		Data: map[string]any{"piece": "p1", "session": "bld00001", "model": "claude-sonnet-5-5", "effort": "medium"}})
	c := add(60, store.WorkEntry{Kind: "consult", FromRole: "worker", ToRole: "manager", Title: "Which way?",
		Data: map[string]any{"piece": "p1", "session": "bld00001", "question": "Which way?"}})
	add(65, store.WorkEntry{Kind: "consult_answer", FromRole: "manager", ToRole: "worker", ReplyTo: c.ID, Title: "Answer to consult"})
	add(80, store.WorkEntry{Kind: "session_relaunched", FromRole: "system", ToRole: "owner", Title: "The worker was resumed",
		Data: map[string]any{"session": "bld00001", "role": "worker", "how": "resume", "ok": true}})
	add(120, store.WorkEntry{Kind: "piece_done", FromRole: "worker", ToRole: "manager", Title: "Piece p1 reported done",
		Data: map[string]any{"piece": "p1", "done": true, "round": 1}})
	add(121, store.WorkEntry{Kind: "review_requested", FromRole: "system", ToRole: "reviewer",
		Data: map[string]any{"piece": "p1", "round": 1}})
	add(122, store.WorkEntry{Kind: "review_started", FromRole: "system", ToRole: "owner",
		Data: map[string]any{"piece": "p1", "session": "rev00001", "model": "claude-haiku-5-5", "effort": "low"}})
	add(150, store.WorkEntry{Kind: "review", FromRole: "reviewer", ToRole: "manager",
		Data: map[string]any{"piece": "p1", "round": 1, "verdict": "changes_requested"}})
	add(160, store.WorkEntry{Kind: "review_requested", FromRole: "system", ToRole: "reviewer",
		Data: map[string]any{"piece": "p1", "round": 2}})
	add(190, store.WorkEntry{Kind: "review", FromRole: "reviewer", ToRole: "manager",
		Data: map[string]any{"piece": "p1", "round": 2, "verdict": "approved"}})
	add(200, store.WorkEntry{Kind: "phase", FromRole: "system", Data: map[string]any{"from": "implementing", "to": "verifying"}})
	add(220, store.WorkEntry{Kind: "phase", FromRole: "system", Data: map[string]any{"from": "verifying", "to": "done"}})

	ev := func(sid string, sec int, kind, from, to string) {
		t.Helper()
		must(e.st.AddSessionEvent(store.SessionEvent{SessionID: sid, At: at(sec), Kind: kind, From: from, To: to}))
	}
	ev("mgr00001", 0, "created", "", "idle")
	ev("mgr00001", 5, "prompt", "", "")
	ev("mgr00001", 6, "status", "idle", "working")
	ev("mgr00001", 25, "status", "working", "idle")
	ev("bld00001", 50, "created", "", "idle")
	ev("bld00001", 51, "prompt", "", "")
	ev("bld00001", 52, "status", "idle", "working")
	ev("bld00001", 110, "status", "working", "idle")

	addCall := func(c store.WorkToolCall) {
		t.Helper()
		_, err := e.st.AddToolCall(c)
		must(err)
	}
	addCall(store.WorkToolCall{WorkID: fixtureWork, SessionID: "bld00001", Role: "worker", PieceID: "p1",
		Name: "report_progress", At: at(55), DurationMS: 300, OK: true, ArgsBytes: 120})
	addCall(store.WorkToolCall{WorkID: fixtureWork, SessionID: "rev00001", Role: "reviewer", PieceID: "p1",
		Name: "submit_review", At: at(151), OK: false, Error: "refused: reviewers may not call this tool", ArgsBytes: 40})

	// The manager's usage has a stored cost; the builder's has only tokens, priced from the table
	// (2000 input at $10/M plus 1000 output at $100/M = $0.12).
	must(e.st.AddUsage(store.Usage{SessionID: "mgr00001", Tool: "claude", Model: "claude-opus-5-5",
		InputTokens: i64(1000), OutputTokens: i64(500), CostMicros: i64(4000), DedupeKey: "mgr-1", At: at(20)}))
	must(e.st.AddUsage(store.Usage{SessionID: "bld00001", Tool: "claude", Model: "claude-sonnet-5-5",
		InputTokens: i64(2000), OutputTokens: i64(1000), DedupeKey: "bld-1", At: at(100)}))

	// The manager's session row goes; its ledger entry and its events and usage stay.
	must(e.st.DeleteSession("mgr00001"))
	return e, base
}

func byKind(evs []JobEvent, kind string) []JobEvent {
	var out []JobEvent
	for _, e := range evs {
		if e.Kind == kind {
			out = append(out, e)
		}
	}
	return out
}

func TestJobEventsOrderedWithDurationsCostAndModel(t *testing.T) {
	e, _ := jobFixture(t)
	evs, err := JobEvents(e.st, jobPrices(), fixtureWork, time.Time{}, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) == 0 {
		t.Fatal("no events")
	}
	for i, ev := range evs {
		if ev.SchemaVersion != JobEventSchemaVersion || ev.WorkID != fixtureWork {
			t.Fatalf("event %d: %+v", i, ev)
		}
		if i > 0 && ev.At < evs[i-1].At {
			t.Fatalf("events out of time order at %d: %s after %s", i, ev.At, evs[i-1].At)
		}
	}

	// Durations sit on the closing event of each pair.
	durations := func(kind string) []int64 {
		var out []int64
		for _, ev := range byKind(evs, kind) {
			out = append(out, ev.DurationMS)
		}
		return out
	}
	expectDur := func(kind string, want ...int64) {
		t.Helper()
		got := durations(kind)
		if len(got) != len(want) {
			t.Fatalf("%s: %d events, want %d", kind, len(got), len(want))
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("%s durations %v, want %v", kind, got, want)
			}
		}
	}
	expectDur("owner_answer", 10_000)
	expectDur("owner_question", 0)
	expectDur("consult_answer", 5_000)
	expectDur("piece_done", 70_000)
	expectDur("review_requested", 0, 0)
	expectDur("review", 29_000, 30_000)
	// Phases: the time spent in the phase being left, from the job's creation for the first.
	expectDur("phase", 10_000, 190_000, 20_000)
	// A turn: the prompt to the next status that is not working.
	var turnEnds []int64
	for _, ev := range byKind(evs, "session.status") {
		if ev.Attrs["to"] == "idle" {
			turnEnds = append(turnEnds, ev.DurationMS)
		}
	}
	if len(turnEnds) != 2 || turnEnds[0] != 20_000 || turnEnds[1] != 59_000 {
		t.Fatalf("turn durations %v, want [20000 59000]", turnEnds)
	}

	// The refused call and the allowed one each have a row with role, piece, ok and duration.
	calls := byKind(evs, "tool_call")
	if len(calls) != 2 || calls[0].ActorRole != "worker" || calls[0].PieceID != "p1" || calls[0].OK == nil || !*calls[0].OK || calls[0].DurationMS != 300 {
		t.Fatalf("allowed call: %+v", calls)
	}
	if calls[1].ActorRole != "reviewer" || calls[1].OK == nil || *calls[1].OK || calls[1].Attrs["error"] == "" {
		t.Fatalf("refused call: %+v", calls[1])
	}
	if calls[0].OK == nil || byKind(evs, "owner_answer")[0].OK != nil {
		t.Fatal("ok must be set on tool calls only")
	}

	// The manager's session row is gone, but its model still shows on every one of its events.
	for _, ev := range evs {
		if ev.SessionID == "mgr00001" && ev.Model != "claude-opus-5-5" {
			t.Fatalf("manager event without its model: %+v", ev)
		}
	}
	if got := byKind(evs, "session.created"); len(got) != 2 || got[0].Model != "claude-opus-5-5" || got[0].ActorRole != "manager" {
		t.Fatalf("session events of the deleted manager: %+v", got)
	}
	if ev := byKind(evs, "session_started"); len(ev) != 1 || ev[0].ActorRole != "manager" {
		t.Fatalf("session_started: %+v", ev)
	}

	// Usage rows carry tokens and cost: the stored cost as is, the other priced from the table.
	usages := byKind(evs, "usage")
	if len(usages) != 2 {
		t.Fatalf("usage events: %+v", usages)
	}
	if usages[0].CostMicros != 4000 || usages[0].CostMicros == 0 || usages[0].Attrs["cost_source"] != "stored" {
		t.Fatalf("stored cost: %+v", usages[0])
	}
	if usages[1].CostMicros != 120_000 || usages[1].Attrs["cost_source"] != "price_table" || usages[1].InputTokens != 2000 || usages[1].OutputTokens != 1000 {
		t.Fatalf("priced usage: %+v", usages[1])
	}

	// Ledger entries keep their data and, with includeText, their body.
	if q := byKind(evs, "owner_question"); len(q) != 1 || q[0].ID == "" || q[0].Title != "Which index?" {
		t.Fatalf("owner question: %+v", q)
	}
	noText, err := JobEvents(e.st, jobPrices(), fixtureWork, time.Time{}, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range noText {
		if ev.Body != "" {
			t.Fatalf("body without includeText: %+v", ev)
		}
	}

	// since keeps the later events and the durations still come from the whole history.
	late, err := JobEvents(e.st, jobPrices(), fixtureWork, day.Add(10*time.Hour+200*time.Second), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(late) == 0 || late[0].Kind != "review" && late[0].Kind != "phase" {
		t.Fatalf("since: %+v", late)
	}
	for _, ev := range late {
		if ev.Kind == "phase" && ev.DurationMS != 190_000 && ev.DurationMS != 20_000 {
			t.Fatalf("duration lost by since: %+v", ev)
		}
	}

	if _, err := JobEvents(e.st, jobPrices(), "missing-job", time.Time{}, false); !errors.Is(err, store.ErrNoWork) {
		t.Fatalf("unknown job: %v", err)
	}
}

func TestJobSummaryCounts(t *testing.T) {
	e, base := jobFixture(t)
	sums, err := jobSummaries(e.st, jobPrices(), time.Time{}, base.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(sums) != 1 {
		t.Fatalf("summaries: %d", len(sums))
	}
	s := sums[0]
	check := func(name string, got, want any) {
		t.Helper()
		if got != want {
			t.Fatalf("%s = %v, want %v", name, got, want)
		}
	}
	check("review_rounds_total", s.ReviewRoundsTotal, 2)
	check("review_rounds_max_per_piece", s.ReviewRoundsMaxPerPiece, 2)
	check("reviews_changes_requested", s.ReviewsChangesRequested, 1)
	check("consults", s.Consults, 1)
	check("consults_held", s.ConsultsHeld, 0)
	check("owner_questions", s.OwnerQuestions, 1)
	check("owner_answers", s.OwnerAnswers, 1)
	check("median_owner_wait_sec", s.MedianOwnerWaitSec, 10.0)
	check("relaunches", s.Relaunches, 1)
	check("tool_calls", s.ToolCalls, 2)
	check("tool_call_errors", s.ToolCallErrors, 1)
	check("agent_turns", s.AgentTurns, 2)
	check("input_tokens", s.InputTokens, int64(3000))
	check("output_tokens", s.OutputTokens, int64(1500))
	check("final_phase", s.FinalPhase, "done")
	check("models_by_role", s.ModelsByRole, "manager=claude-opus-5-5;worker=claude-sonnet-5-5;reviewer=claude-haiku-5-5")
	check("spend_usd", math.Round(s.SpendUSD*1e6), 124_000.0)
	if s.EndedAt == "" || s.LeadTimeSec != 220 {
		t.Fatalf("ended %q lead time %v", s.EndedAt, s.LeadTimeSec)
	}

	// The five stages add up to the lead time.
	sum := s.PlanningSec + s.AwaitingApprovalSec + s.BuildingSec + s.CheckingSec + s.WaitingOnYouSec
	if math.Abs(sum-s.LeadTimeSec) > 0.001 {
		t.Fatalf("stages sum to %v, lead time %v", sum, s.LeadTimeSec)
	}
	if s.WaitingOnYouSec != 10 {
		t.Fatalf("waiting on you %v, want the 10s owner question", s.WaitingOnYouSec)
	}
}

func TestExploreJobStepsByRole(t *testing.T) {
	e, _ := jobFixture(t)
	res := e.explore(t, Query{Dataset: "job_steps", By: []string{"role"},
		Measures: []string{"steps", "tool_calls", "tool_errors", "review_rounds", "consults", "relaunches", "cost"}})
	got := map[string]map[string]float64{}
	for _, g := range res.Groups {
		got[g.Keys["role"]] = g.Values
	}
	check := func(role, measure string, want float64) {
		t.Helper()
		if got[role][measure] != want {
			t.Fatalf("%s %s = %v, want %v (groups %v)", role, measure, got[role][measure], want, got)
		}
	}
	check("manager", "steps", 8)
	check("worker", "steps", 10)
	check("reviewer", "steps", 4)
	check("owner", "steps", 1)
	check("system", "steps", 5)
	check("worker", "tool_calls", 1)
	check("reviewer", "tool_errors", 1)
	check("reviewer", "review_rounds", 2)
	check("worker", "consults", 1)
	check("worker", "relaunches", 1)
	check("manager", "cost", 0.004)
	check("worker", "cost", 0.12)
	if res.Totals["steps"] != 28 || res.Totals["tool_calls"] != 2 {
		t.Fatalf("totals %v", res.Totals)
	}
}

func TestDatasetSchemaListsJobSteps(t *testing.T) {
	var steps, requests *Dataset
	for i, d := range DatasetSchema().Datasets {
		switch d.Key {
		case "job_steps":
			steps = &DatasetSchema().Datasets[i]
		case "requests":
			requests = &DatasetSchema().Datasets[i]
		}
	}
	if steps == nil || steps.Label != "Job steps" {
		t.Fatal("job_steps dataset missing")
	}
	if _, ok := steps.measure("avg_duration_sec"); !ok {
		t.Fatal("job_steps has no average duration measure")
	}
	if requests == nil {
		t.Fatal("requests dataset missing")
	}
	for _, m := range []string{"review_rounds", "consults", "plan_versions", "owner_questions", "relaunches", "tool_calls", "escalations"} {
		if _, ok := requests.measure(m); !ok {
			t.Fatalf("requests has no %s measure", m)
		}
	}
}

func TestExploreRequestsCountsPerJob(t *testing.T) {
	e, _ := jobFixture(t)
	res := e.explore(t, Query{Dataset: "requests", Measures: []string{"review_rounds", "consults", "owner_questions", "relaunches", "tool_calls"}})
	for k, want := range map[string]float64{"review_rounds": 2, "consults": 1, "owner_questions": 1, "relaunches": 1, "tool_calls": 2} {
		if res.Totals[k] != want {
			t.Fatalf("%s = %v, want %v", k, res.Totals[k], want)
		}
	}
}
