//go:build integration

package analytics

import (
	"encoding/csv"
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/store"
)

var bnow = time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

func bt(month time.Month, d, h, m int) time.Time {
	return time.Date(2026, month, d, h, m, 0, 0, time.UTC)
}

type bizEnv struct {
	t   *testing.T
	st  *store.Store
	cfg config.Config
	n   int
}

func newBizEnv(t *testing.T) *bizEnv {
	t.Helper()
	e := newEnv(t)
	e.cfg.Repos = []config.Repo{{Name: "api", Path: e.repo, Title: "Billing API"}, {Name: "web", Path: e.repo}}
	return &bizEnv{t: t, st: e.st, cfg: e.cfg}
}

func (b *bizEnv) must(err error) {
	b.t.Helper()
	if err != nil {
		b.t.Fatal(err)
	}
}

func (b *bizEnv) work(id, repo, phase string, created time.Time, typ string) {
	w := store.Work{ID: id, Title: "Request " + id, Repo: repo, Autonomy: 3, Phase: phase, CreatedAt: created, UpdatedAt: created.Add(time.Hour),
		ManagerSession: "m-" + id, Closed: phase == "done" || phase == "cancelled"}
	if typ != "" {
		w.Type, w.TypeSource = typ, "planner"
	}
	b.must(b.st.SaveWork(w))
	b.session("m-"+id, id, "manager")
}

func (b *bizEnv) session(id, workID, role string) {
	b.must(b.st.SaveSession(store.Session{ID: id, Name: id, Repo: "api", Tool: "claude", Status: "finished", Role: role, WorkID: workID,
		StartedAt: bt(12, 1, 0, 0), StateAt: bt(12, 1, 0, 0)}))
}

func (b *bizEnv) entry(workID, kind string, at time.Time, data map[string]any) store.WorkEntry {
	b.t.Helper()
	e, _, err := b.st.AppendEntry(store.WorkEntry{WorkID: workID, At: at, Kind: kind, Data: data})
	b.must(err)
	return e
}

func (b *bizEnv) phase(workID string, at time.Time, to string) {
	b.entry(workID, "phase", at, map[string]any{"from": "", "to": to})
}

func (b *bizEnv) spend(session string, at time.Time, usd float64) {
	b.n++
	micros := int64(math.Round(usd * 1e6))
	in := int64(100)
	b.must(b.st.AddUsage(store.Usage{SessionID: session, Tool: "claude", Model: "m", InputTokens: &in, CostMicros: &micros, At: at, DedupeKey: session + "-" + string(rune('a'+b.n)), Source: "test"}))
}

// fixture builds four requests:
//
//	w1 delivered Dec 5 (feature, planner-tagged): a question, a rework piece, a rejected review, a merged PR.
//	w2 cancelled Dec 10, never tagged, docs piece: guessed maintenance.
//	w3 in progress since Dec 12, untagged.
//	w4 delivered Nov 20 (feature), the previous month.
func (b *bizEnv) fixture() {
	// w1
	b.work("w1", "api", "done", bt(12, 2, 9, 0), "feature")
	b.must(b.st.SaveGraph(store.WorkGraph{WorkID: "w1", Version: 1, GraphJSON: "{}"}, []store.WorkPiece{
		{WorkID: "w1", ID: "p1", Version: 1, Kind: "backend", EstLowMicros: 15e6, EstHighMicros: 25e6, Status: "merged"},
		{WorkID: "w1", ID: "p2", Version: 1, Kind: "ui", EstLowMicros: 5e6, EstHighMicros: 15e6, Status: "merged"},
	}))
	for _, c := range []struct {
		id   string
		rej  int
		atts int
	}{{"p1", 0, 1}, {"p2", 1, 2}} {
		_, _, err := b.st.ChangePiece("w1", 1, c.id, nil, func(p *store.WorkPiece) bool {
			p.Accepted, p.Rejections, p.Attempts = true, c.rej, c.atts
			return true
		})
		b.must(err)
	}
	for _, s := range []string{"b1", "b2a", "b2b"} {
		b.session(s, "w1", "worker")
	}
	b.session("r2", "w1", "reviewer")
	b.phase("w1", bt(12, 2, 10, 0), "implementing")
	b.entry("w1", "piece_started", bt(12, 2, 10, 0), map[string]any{"piece": "p1", "session": "b1"})
	b.entry("w1", "piece_started", bt(12, 2, 10, 5), map[string]any{"piece": "p2", "session": "b2a"})
	b.entry("w1", "piece_started", bt(12, 4, 9, 30), map[string]any{"piece": "p2", "session": "b2b"})
	b.entry("w1", "review_started", bt(12, 3, 13, 0), map[string]any{"piece": "p2", "session": "r2"})
	q, _, err := b.st.AppendEntry(store.WorkEntry{WorkID: "w1", At: bt(12, 3, 10, 0), Kind: "owner_question"})
	b.must(err)
	_, err = b.st.ResolveEntry(q.ID, bt(12, 3, 12, 0))
	b.must(err)
	b.entry("w1", "review_requested", bt(12, 3, 13, 0), map[string]any{"piece": "p2", "round": 1})
	b.entry("w1", "review", bt(12, 3, 15, 0), map[string]any{"piece": "p2", "round": 1, "verdict": "changes_requested"})
	b.phase("w1", bt(12, 5, 14, 0), "verifying")
	b.entry("w1", "deliverable", bt(12, 5, 15, 0), map[string]any{"kind": "pr", "url": "https://x/pr/42", "number": float64(42), "state": "OPEN"})
	b.phase("w1", bt(12, 5, 15, 0), "done")
	b.spend("m-w1", bt(12, 2, 9, 30), 5)
	b.spend("b1", bt(12, 2, 12, 0), 10)
	b.spend("b2a", bt(12, 2, 13, 0), 6)
	b.spend("b2a", bt(12, 4, 9, 0), 4)  // after the rejected review: a fix round
	b.spend("b2b", bt(12, 4, 10, 0), 3) // a second attempt
	b.spend("r2", bt(12, 3, 14, 0), 2)
	b.spend("r2", bt(12, 4, 11, 0), 1.5) // reviewing the fixes
	b.must(b.st.SavePR("b1", store.SessionPR{Number: 42, URL: "https://x/pr/42", State: "MERGED"}, nil))
	// The owner: 30s typed in one minute with the request page open for 45s, and 60s typed in another.
	b.must(b.st.AddActivity(store.Activity{Bucket: bt(12, 2, 11, 0).Unix() / 60, SessionID: "b1", Repo: "api", TypedSec: 30, AgentSec: 50}))
	b.must(b.st.AddActivity(store.Activity{Bucket: bt(12, 2, 11, 0).Unix() / 60, SessionID: "work:w1", Repo: "api", ViewedSec: 45}))
	b.must(b.st.AddActivity(store.Activity{Bucket: bt(12, 2, 11, 1).Unix() / 60, SessionID: "m-w1", Repo: "api", TypedSec: 60}))

	// w2
	b.work("w2", "web", "cancelled", bt(12, 9, 9, 0), "")
	b.must(b.st.SaveGraph(store.WorkGraph{WorkID: "w2", Version: 1, GraphJSON: "{}"}, []store.WorkPiece{{WorkID: "w2", ID: "d1", Version: 1, Kind: "docs", Status: "skipped"}}))
	b.phase("w2", bt(12, 10, 9, 0), "cancelled")
	b.spend("m-w2", bt(12, 9, 10, 0), 1)

	// w3
	b.work("w3", "api", "planning", bt(12, 12, 9, 0), "")
	b.spend("m-w3", bt(12, 13, 9, 0), 2)

	// w4
	b.work("w4", "api", "done", bt(11, 18, 9, 0), "feature")
	b.phase("w4", bt(11, 18, 9, 30), "implementing")
	b.entry("w4", "deliverable", bt(11, 20, 9, 0), map[string]any{"kind": "pr", "url": "https://x/pr/9", "number": float64(9), "state": "OPEN"})
	b.phase("w4", bt(11, 20, 9, 0), "done")
	b.spend("m-w4", bt(11, 19, 9, 0), 7)
}

func approx(t *testing.T, name string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 0.011 {
		t.Errorf("%s: got %v want %v", name, got, want)
	}
}

func TestBusinessRange(t *testing.T) {
	for _, tc := range []struct {
		period   string
		page     int
		from, to time.Time
	}{
		{"month", 0, bt(12, 1, 0, 0), bt(12, 1, 0, 0).AddDate(0, 1, 0)},
		{"month", 1, bt(11, 1, 0, 0), bt(12, 1, 0, 0)},
		{"quarter", 0, bt(10, 1, 0, 0), time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)},
		{"quarter", 1, bt(7, 1, 0, 0), bt(10, 1, 0, 0)},
		{"year", 0, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)},
		{"year", 2, time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)},
	} {
		f, to, err := BusinessRange(tc.period, tc.page, bnow)
		if err != nil || !f.Equal(tc.from) || !to.Equal(tc.to) {
			t.Errorf("%s/%d: %v %v %v", tc.period, tc.page, f, to, err)
		}
	}
	if _, _, err := BusinessRange("decade", 0, bnow); err == nil {
		t.Fatal("an unknown period is refused")
	}
}

func TestBusinessReportMonth(t *testing.T) {
	b := newBizEnv(t)
	b.fixture()
	rep, err := Business(b.st, b.cfg, "month", 0, bnow)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Period != "month" || rep.From != "2026-12-01" || rep.To != "2026-12-31" || rep.PreviousFrom != "2026-11-01" || rep.PreviousTo != "2026-11-30" {
		t.Fatalf("window: %+v", rep)
	}
	h := rep.Headline
	approx(t, "delivered", h.Delivered.Value, 1)
	approx(t, "delivered prev", h.Delivered.Previous, 1)
	approx(t, "cancelled", h.Cancelled.Value, 1)
	approx(t, "cancelled prev", h.Cancelled.Previous, 0)
	approx(t, "in progress", h.InProgress.Value, 1)
	approx(t, "in progress prev", h.InProgress.Previous, 0)
	approx(t, "spend", h.SpendUSD.Value, 34.5)
	approx(t, "spend prev", h.SpendUSD.Previous, 7)
	approx(t, "cost per delivered", h.CostPerDeliveredUSD.Value, 31.5)
	approx(t, "cost per delivered prev", h.CostPerDeliveredUSD.Previous, 7)
	approx(t, "lead time", h.AvgLeadTimeSec.Value, float64(3*24*3600+6*3600)) // Dec 2 09:00 to Dec 5 15:00
	approx(t, "lead time prev", h.AvgLeadTimeSec.Previous, float64(2*24*3600))
	approx(t, "owner", h.OwnerSec.Value, 45+60)
	approx(t, "agent", h.AgentSec.Value, 50)
	approx(t, "agent per owner hour", h.AgentHoursPerOwnerHr.Value, 0.5)
	approx(t, "waiting", h.WaitingOnYouSec.Value, 2*3600)

	// Spend by stage sums to the total; rework comes out of building and checking.
	var stageSum float64
	got := map[string]float64{}
	for _, s := range rep.ByStage {
		stageSum += s.SpendUSD
		got[s.Key] = s.SpendUSD
	}
	approx(t, "stage sum", stageSum, h.SpendUSD.Value)
	approx(t, "planning", got["planning"], 5+1+2)
	approx(t, "building", got["building"], 16)
	approx(t, "checking", got["checking"], 2)
	approx(t, "rework", got["rework"], 8.5)
	approx(t, "rework spend", rep.Rework.SpendUSD, 8.5)
	approx(t, "rework share", rep.Rework.SharePct, 24.6)
	if len(rep.ByStage) != 4 || rep.ByStage[3].Label != "Redoing work" {
		t.Fatalf("%+v", rep.ByStage)
	}

	// By project: labels use the repo's display name when set.
	proj := map[string]SpendGroup{}
	for _, g := range rep.ByProject {
		proj[g.Key] = g
	}
	if proj["api"].Label != "Billing API" || proj["web"].Label != "web" {
		t.Fatalf("%+v", rep.ByProject)
	}
	approx(t, "api spend", proj["api"].SpendUSD, 33.5)
	if proj["api"].Requests != 2 || proj["web"].Requests != 1 {
		t.Fatalf("%+v", rep.ByProject)
	}
	if rep.ByProject[0].Key != "api" {
		t.Fatal("biggest first")
	}

	// By type: the planner's tag, a guess for the cancelled docs request, not tagged yet for open work.
	typ := map[string]SpendGroup{}
	for _, g := range rep.ByType {
		typ[g.Key] = g
	}
	approx(t, "feature", typ["feature"].SpendUSD, 31.5)
	approx(t, "maintenance", typ["maintenance"].SpendUSD, 1)
	if typ[""].Label != "Not tagged yet" || typ["feature"].Label != "New feature" {
		t.Fatalf("%+v", rep.ByType)
	}

	// Time by type: w1's stages add up to its lead time.
	if len(rep.TimeByType) != 1 || rep.TimeByType[0].Key != "feature" || rep.TimeByType[0].Requests != 1 {
		t.Fatalf("%+v", rep.TimeByType)
	}
	tt := rep.TimeByType[0]
	sum := tt.Stages.PlanningSec + tt.Stages.AwaitingApprovalSec + tt.Stages.BuildingSec + tt.Stages.CheckingSec + tt.Stages.WaitingOnYouSec
	if sum != tt.AvgLeadTimeSec {
		t.Fatalf("stages %+v sum %d, lead time %d", tt.Stages, sum, tt.AvgLeadTimeSec)
	}
	if tt.Stages.WaitingOnYouSec != 7200 || tt.Stages.CheckingSec != 2*3600+3600 {
		t.Fatalf("%+v", tt.Stages)
	}

	// Predictability.
	p := rep.Predict
	if p.Estimated != 1 || p.Within != 1 || p.Over != 0 || p.Under != 0 {
		t.Fatalf("%+v", p)
	}
	approx(t, "first try", p.FirstTry, 50)
	approx(t, "merged", p.MergedPct, 100)

	// Weekly: the weeks of December up to now.
	if len(rep.Weekly) != 3 || rep.Weekly[0].WeekStart != "2026-11-30" || rep.Weekly[1].WeekStart != "2026-12-07" || rep.Weekly[2].WeekStart != "2026-12-14" {
		t.Fatalf("%+v", rep.Weekly)
	}
	if rep.Weekly[0].Delivered != 1 || rep.Weekly[1].Delivered != 0 {
		t.Fatalf("%+v", rep.Weekly)
	}
	var weekSpend float64
	for _, w := range rep.Weekly {
		weekSpend += w.SpendUSD
	}
	approx(t, "weekly spend", weekSpend, h.SpendUSD.Value)

	// Budget: this month's spend projected linearly (17.5 days elapsed of 31).
	approx(t, "budget spend", rep.Budget.MonthSpendUSD, 34.5)
	approx(t, "projection", rep.Budget.MonthProjectionUSD, 34.5/17.5*31)
	if rep.Budget.MonthBudgetUSD != nil {
		t.Fatal("no budget set")
	}

	// The list: the three requests of December, newest first, with the right states and types.
	if len(rep.Requests) != 3 {
		t.Fatalf("%d requests", len(rep.Requests))
	}
	by := map[string]BusinessRequest{}
	for _, r := range rep.Requests {
		by[r.ID] = r
	}
	if rep.Requests[0].ID != "w3" {
		t.Fatalf("newest first: %+v", rep.Requests)
	}
	w1 := by["w1"]
	if w1.State != "delivered" || w1.Type != "feature" || w1.TypeSource != "planner" || w1.Project != "Billing API" || w1.PRNumber != 42 || !w1.PRMerged ||
		w1.DeliveredAt == nil || *w1.DeliveredAt != "2026-12-05T15:00:00Z" || w1.EstLowUSD == nil || *w1.EstLowUSD != 20 || *w1.EstHighUSD != 40 {
		t.Fatalf("%+v", w1)
	}
	approx(t, "w1 spend", w1.SpendUSD, 31.5)
	if w1.OwnerSec != 105 || w1.AgentSec != 50 || w1.LeadTimeSec != 3*24*3600+6*3600 {
		t.Fatalf("%+v", w1)
	}
	w2 := by["w2"]
	if w2.State != "cancelled" || w2.Type != "maintenance" || w2.TypeSource != "guessed" || w2.DeliveredAt != nil {
		t.Fatalf("%+v", w2)
	}
	w3 := by["w3"]
	if w3.State != "in_progress" || w3.Type != "" || w3.TypeLabel != "Not tagged yet" || w3.TypeSource != "" {
		t.Fatalf("%+v", w3)
	}
	joined := strings.Join(rep.Notes, "|")
	if !strings.Contains(joined, "guess") {
		t.Fatalf("notes: %v", rep.Notes)
	}

	// The JSON is exactly the contract's shape: lists are never null.
	raw, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	var generic map[string]any
	if err := json.Unmarshal(raw, &generic); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"period", "from", "to", "previous_from", "previous_to", "headline", "budget", "spend_by_project", "spend_by_type", "spend_by_stage",
		"rework", "time_by_type", "weekly", "predictability", "requests", "notes"} {
		if v, ok := generic[k]; !ok || v == nil {
			t.Errorf("%s missing or null", k)
		}
	}
	hl := generic["headline"].(map[string]any)
	for _, k := range []string{"delivered", "cancelled", "in_progress", "spend_usd", "cost_per_delivered_usd", "avg_lead_time_sec", "owner_sec", "agent_sec", "agent_hours_per_owner_hour", "waiting_on_you_sec"} {
		m, ok := hl[k].(map[string]any)
		if !ok || m["value"] == nil || m["previous"] == nil {
			t.Errorf("headline.%s: %v", k, hl[k])
		}
	}
}

func TestBusinessReportEmptyAndBudget(t *testing.T) {
	b := newBizEnv(t)
	b.cfg.MonthlyBudget = map[string]float64{"claude": 500}
	rep, err := Business(b.st, b.cfg, "quarter", 0, bnow)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(rep)
	for _, bad := range []string{`"spend_by_project":null`, `"requests":null`, `"weekly":null`, `"time_by_type":null`, `"notes":null`, `"spend_by_type":null`} {
		if strings.Contains(string(raw), bad) {
			t.Errorf("%s in %s", bad, raw)
		}
	}
	if rep.From != "2026-10-01" || rep.To != "2026-12-31" || rep.PreviousFrom != "2026-07-01" || rep.PreviousTo != "2026-09-30" {
		t.Fatalf("%+v", rep)
	}
	if rep.Budget.MonthBudgetUSD == nil || *rep.Budget.MonthBudgetUSD != 500 {
		t.Fatalf("%+v", rep.Budget)
	}
	if rep.Headline.Delivered.Value != 0 || rep.Headline.AgentHoursPerOwnerHr.Value != 0 {
		t.Fatalf("%+v", rep.Headline)
	}
}

func TestBusinessReportQuarterAndPreviousPage(t *testing.T) {
	b := newBizEnv(t)
	b.fixture()
	q, err := Business(b.st, b.cfg, "quarter", 0, bnow)
	if err != nil {
		t.Fatal(err)
	}
	// Both deliveries (Nov 20, Dec 5) are in the quarter.
	approx(t, "quarter delivered", q.Headline.Delivered.Value, 2)
	approx(t, "quarter spend", q.Headline.SpendUSD.Value, 41.5)
	prev, err := Business(b.st, b.cfg, "month", 1, bnow)
	if err != nil {
		t.Fatal(err)
	}
	approx(t, "november delivered", prev.Headline.Delivered.Value, 1)
	approx(t, "november spend", prev.Headline.SpendUSD.Value, 7)
	if len(prev.Requests) != 1 || prev.Requests[0].ID != "w4" {
		t.Fatalf("%+v", prev.Requests)
	}
}

func TestBusinessRequestsCSV(t *testing.T) {
	b := newBizEnv(t)
	b.fixture()
	rep, _ := Business(b.st, b.cfg, "month", 0, bnow)
	rows, err := csv.NewReader(strings.NewReader(rep.RequestsCSV())).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 4 || strings.Join(rows[0], ",") != strings.Join(BusinessCSVHeader, ",") {
		t.Fatalf("%v", rows)
	}
	var raw map[string]any
	data, _ := json.Marshal(rep.Requests[0])
	_ = json.Unmarshal(data, &raw)
	for _, col := range BusinessCSVHeader {
		if _, ok := raw[col]; !ok {
			t.Errorf("csv column %s is not a JSON field", col)
		}
	}
}

func TestBusinessEstimateAccuracyOverAndUnder(t *testing.T) {
	b := newBizEnv(t)
	for i, c := range []struct {
		spend float64
	}{{5}, {50}} {
		id := "e" + string(rune('1'+i))
		b.work(id, "api", "done", bt(12, 2, 9, 0), "fix")
		b.must(b.st.SaveGraph(store.WorkGraph{WorkID: id, Version: 1, GraphJSON: "{}"}, []store.WorkPiece{{WorkID: id, ID: "p", Version: 1, Kind: "backend", EstLowMicros: 20e6, EstHighMicros: 40e6, Status: "merged"}}))
		b.entry(id, "deliverable", bt(12, 3, 9, 0), map[string]any{"kind": "pr", "url": "u" + id, "number": float64(i + 1)})
		b.spend("m-"+id, bt(12, 2, 10, 0), c.spend)
	}
	rep, err := Business(b.st, b.cfg, "month", 0, bnow)
	if err != nil {
		t.Fatal(err)
	}
	if p := rep.Predict; p.Estimated != 2 || p.Under != 1 || p.Over != 1 || p.Within != 0 {
		t.Fatalf("%+v", p)
	}
	if rep.Predict.MergedPct != 0 {
		t.Fatalf("no merged pull requests: %+v", rep.Predict)
	}
}
