package analytics

import (
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/store"
)

func hrs(h float64) time.Duration { return time.Duration(h * float64(time.Hour)) }

func TestPercentile(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   []float64
		p    float64
		want float64
	}{
		{"empty", nil, 0.5, 0},
		{"one", []float64{7}, 0.85, 7},
		{"median of four", []float64{4, 1, 3, 2}, 0.5, 2},
		{"p85 of ten", []float64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}, 0.85, 9},
		{"p100", []float64{1, 2, 3}, 1, 3},
		{"p0", []float64{1, 2, 3}, 0, 1},
	} {
		if got := percentile(tc.in, tc.p); got != tc.want {
			t.Errorf("%s: got %v want %v", tc.name, got, tc.want)
		}
	}
}

func TestLeadTimeQuantiles(t *testing.T) {
	day := func(n int) time.Duration { return time.Duration(n) * 24 * time.Hour }
	same := []time.Duration{day(10), day(2), day(6), day(4), day(8)} // unsorted on purpose
	all := []time.Duration{day(1), day(3), day(5), day(7), day(9), day(11), day(13), day(15)}
	for _, tc := range []struct {
		name     string
		same     []time.Duration
		all      []time.Duration
		p50, p85 time.Duration
		n        int
		ok       bool
	}{
		{"same type", same, all, day(6), day(10), 5, true},
		{"too few of the type falls back to all", same[:2], all, day(7), day(13), 8, true},
		{"exactly the minimum", same[:3], nil, day(6), day(10), 3, true},
		{"too little history", same[:2], same[:2], 0, 0, 0, false},
		{"none", nil, nil, 0, 0, 0, false},
	} {
		p50, p85, n, ok := LeadTimeQuantiles(tc.same, tc.all)
		if p50 != tc.p50 || p85 != tc.p85 || n != tc.n || ok != tc.ok {
			t.Errorf("%s: got %v %v %d %v want %v %v %d %v", tc.name, p50, p85, n, ok, tc.p50, tc.p85, tc.n, tc.ok)
		}
	}
}

func TestExpectedFinish(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	day := func(n int) time.Duration { return time.Duration(n) * 24 * time.Hour }
	same := []time.Duration{day(2), day(4), day(6), day(8), day(10)}
	for _, tc := range []struct {
		name     string
		age      time.Duration
		same     []time.Duration
		all      []time.Duration
		p50, p85 string // "" = nil
	}{
		{"same type", day(1), same, nil, "2026-12-23", "2026-12-27"},
		{"older than p50 floors at now", day(7), same, nil, "2026-12-18", "2026-12-21"},
		{"older than everything", day(30), same, nil, "2026-12-18", "2026-12-18"},
		{"too few of the type falls back to all", day(1), same[:2], same, "2026-12-23", "2026-12-27"},
		{"too little history", day(1), same[:2], same[:2], "", ""},
		{"none", 0, nil, nil, "", ""},
	} {
		f := expectedFinish(now, tc.age, tc.same, tc.all)
		get := func(p *string) string {
			if p == nil {
				return ""
			}
			return *p
		}
		if get(f.P50) != tc.p50 || get(f.P85) != tc.p85 {
			t.Errorf("%s: got %s %s want %s %s", tc.name, get(f.P50), get(f.P85), tc.p50, tc.p85)
		}
		if (tc.p85 == "") != (f.P85Dur == 0) {
			t.Errorf("%s: P85Dur %v", tc.name, f.P85Dur)
		}
	}
}

func TestRequestHealth(t *testing.T) {
	for _, tc := range []struct {
		name    string
		in      healthIn
		want    string
		reasons []string
	}{
		{"fine", healthIn{Age: hrs(10), P85: hrs(100)}, HealthOnTrack, nil},
		{"no history is not late", healthIn{Age: hrs(1000)}, HealthOnTrack, nil},
		{"blocked task", healthIn{BlockedTasks: 1}, HealthBlocked, []string{"1 task is blocked"}},
		{"failed tasks", healthIn{FailedTasks: 2}, HealthBlocked, []string{"2 tasks have failed"}},
		{"blocking question alone", healthIn{BlockingQuestion: true}, HealthBlocked, []string{"Work is stuck until you decide what to do"}},
		{"blocked beats at risk", healthIn{BlockedTasks: 1, Wait: hrs(30)}, HealthBlocked, []string{"1 task is blocked", "Waiting on you for 30 hours"}},
		{"waiting a day exactly is fine", healthIn{Wait: hrs(24)}, HealthOnTrack, nil},
		{"waiting over a day", healthIn{Wait: hrs(25)}, HealthAtRisk, []string{"Waiting on you for 25 hours"}},
		{"waiting for days", healthIn{Wait: hrs(72)}, HealthAtRisk, []string{"Waiting on you for 3 days"}},
		{"stalled", healthIn{StalledRecent: true}, HealthAtRisk, []string{"Work stalled in the last day"}},
		{"older than p85", healthIn{Age: hrs(101), P85: hrs(100)}, HealthAtRisk, []string{"Taking longer than most similar requests (4 days so far)"}},
		{"at p85 is fine", healthIn{Age: hrs(100), P85: hrs(100)}, HealthOnTrack, nil},
		{"over the estimate", healthIn{Spend: 41, EstHigh: 40}, HealthAtRisk, []string{"Spend is above the estimate"}},
		{"no estimate", healthIn{Spend: 1000}, HealthOnTrack, nil},
	} {
		got, reasons := requestHealth(tc.in)
		if got != tc.want || strings.Join(reasons, "|") != strings.Join(tc.reasons, "|") {
			t.Errorf("%s: got %s %q want %s %q", tc.name, got, reasons, tc.want, tc.reasons)
		}
		if reasons == nil {
			t.Errorf("%s: reasons must be [] not null", tc.name)
		}
	}
}

func TestWorseHealth(t *testing.T) {
	if worseHealth(HealthOnTrack, HealthAtRisk) != HealthAtRisk || worseHealth(HealthBlocked, HealthAtRisk) != HealthBlocked || worseHealth(HealthAtRisk, HealthAtRisk) != HealthAtRisk {
		t.Fatal("worst health wins")
	}
}

func TestWipDailyAndStageNow(t *testing.T) {
	d := func(day, h int) time.Time { return time.Date(2026, 12, day, h, 0, 0, 0, time.UTC) }
	ent := func(id int64, kind string, at time.Time, data map[string]any) store.WorkEntry {
		return store.WorkEntry{ID: id, Kind: kind, At: at, Data: data}
	}
	// a: created Dec 1, approval asked Dec 2 10:00 approved Dec 3 10:00, building, verifying Dec 4 12:00, delivered Dec 5 12:00.
	a := &reqFact{created: d(1, 9), end: d(5, 12), state: StateDelivered, entries: []store.WorkEntry{
		ent(1, "approval_request", d(2, 10), nil), ent(2, "approval", d(3, 10), nil),
		ent(3, "phase", d(3, 10), map[string]any{"to": "implementing"}),
		ent(4, "phase", d(4, 12), map[string]any{"to": "verifying"}),
	}}
	a.entries[1].ReplyTo = 1
	// b: open since Dec 3 with an open question from Dec 4 00:00.
	b := &reqFact{created: d(3, 9), end: d(6, 0), state: StateInProgress, entries: []store.WorkEntry{
		ent(5, "owner_question", d(4, 0), nil),
	}}
	now := d(6, 0)
	got := wipDaily([]*reqFact{a, b}, d(1, 0), d(8, 0), now)
	want := []WIPDay{
		{Day: "2026-12-01", Planning: 1},
		{Day: "2026-12-02", WaitingOnYou: 1},
		{Day: "2026-12-03", Building: 1, Planning: 1},
		{Day: "2026-12-04", Checking: 1, WaitingOnYou: 1},
		{Day: "2026-12-05", WaitingOnYou: 1},
	}
	if len(got) != len(want) {
		t.Fatalf("days: %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("day %d: got %+v want %+v", i, got[i], want[i])
		}
	}
	if s := stageNow(b.entries, now); s != flightWaitingOnAnswer {
		t.Errorf("stage now %s", s)
	}
	if s := stageNow(a.entries, d(2, 12)); s != flightAwaitingApproval {
		t.Errorf("stage %s", s)
	}
}

func TestResponseTimes(t *testing.T) {
	d := func(day, h int) time.Time { return time.Date(2026, 12, day, h, 0, 0, 0, time.UTC) }
	f := &reqFact{entries: []store.WorkEntry{
		{ID: 1, Kind: "approval_request", At: d(2, 10)},
		{ID: 2, Kind: "approval", At: d(2, 14), ReplyTo: 1},
		{ID: 3, Kind: "owner_question", At: d(3, 10)},
		{ID: 4, Kind: "owner_answer", At: d(3, 11), ReplyTo: 3},
		{ID: 5, Kind: "owner_question", At: d(4, 10)}, // unanswered
		{ID: 6, Kind: "approval_request", At: d(20, 10)},
		{ID: 7, Kind: "approval", At: d(20, 12), ReplyTo: 6}, // outside the window
	}}
	ap, an := f.responseTimes(d(1, 0), d(10, 0))
	if len(ap) != 1 || ap[0] != 4*time.Hour || len(an) != 1 || an[0] != time.Hour {
		t.Fatalf("%v %v", ap, an)
	}
	if avgDur([]time.Duration{hrs(1), hrs(3)}) != 7200 || avgDur(nil) != 0 {
		t.Fatal("avgDur")
	}
}

func TestPlanChangedAfterApproval(t *testing.T) {
	d := func(h int) time.Time { return time.Date(2026, 12, 2, h, 0, 0, 0, time.UTC) }
	mk := func(es ...store.WorkEntry) *reqFact { return &reqFact{entries: es} }
	rev := func(h int) store.WorkEntry { return store.WorkEntry{Kind: "plan_revised", At: d(h)} }
	appr := func(h int) store.WorkEntry {
		return store.WorkEntry{Kind: "approval", At: d(h), Data: map[string]any{"kind": "handoff", "version": float64(1)}}
	}
	for name, tc := range map[string]struct {
		f    *reqFact
		want bool
	}{
		"no approval":           {mk(rev(1)), false},
		"revised before":        {mk(rev(1), appr(2)), false},
		"revised after":         {mk(rev(1), appr(2), rev(3)), true},
		"cost approval ignored": {mk(store.WorkEntry{Kind: "approval", At: d(1), Data: map[string]any{"kind": "budget"}}, rev(2)), false},
	} {
		if got := tc.f.planChangedAfterApproval(); got != tc.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// deliveryFixture adds to the business fixture two open requests (one blocked, one waiting on an
// answer), a plan that changed after approval and one more delivered request to forecast from.
func (b *bizEnv) deliveryFixture() {
	b.fixture()
	req := b.entry("w1", "approval_request", bt(12, 2, 9, 10), map[string]any{"kind": "handoff"})
	_, _, err := b.st.AppendEntry(store.WorkEntry{WorkID: "w1", At: bt(12, 2, 9, 40), Kind: "approval", ReplyTo: req.ID, Data: map[string]any{"kind": "handoff", "version": float64(1)}})
	b.must(err)
	b.entry("w1", "plan_revised", bt(12, 3, 9, 0), map[string]any{"version": float64(2)})
	b.entry("w1", "merge_conflict", bt(12, 4, 10, 0), map[string]any{"piece": "p2"})
	b.entry("w1", "piece_escalated", bt(12, 4, 9, 0), map[string]any{"piece": "p2"})
	// w5: open, one blocked task and an open piece_blocked question.
	b.work("w5", "web", "implementing", bt(12, 12, 12, 0), "feature")
	b.must(b.st.SaveGraph(store.WorkGraph{WorkID: "w5", Version: 1, GraphJSON: "{}"}, []store.WorkPiece{
		{WorkID: "w5", ID: "a", Version: 1, Kind: "backend", Status: "merged"},
		{WorkID: "w5", ID: "b", Version: 1, Kind: "ui", Status: "blocked"},
		{WorkID: "w5", ID: "c", Version: 1, Kind: "ui", Status: "planned"}}))
	b.phase("w5", bt(12, 12, 13, 0), "implementing")
	b.entry("w5", "owner_question", bt(12, 17, 12, 0), map[string]any{"kind": "piece_blocked", "piece": "b"})
	// w6: open, waiting on a question for 2 days.
	b.work("w6", "api", "planning", bt(12, 15, 12, 0), "")
	b.entry("w6", "owner_question", bt(12, 16, 12, 0), map[string]any{"kind": "other"})
	// w7: delivered, so three features have been delivered (w1, w4, w7).
	b.work("w7", "api", "done", bt(12, 1, 0, 0), "feature")
	b.entry("w7", "deliverable", bt(12, 3, 0, 0), map[string]any{"kind": "pr", "url": "https://x/pr/7", "number": float64(7)})
	b.phase("w7", bt(12, 3, 0, 0), "done")
}

func TestDeliveryReport(t *testing.T) {
	b := newBizEnv(t)
	b.deliveryFixture()
	rep, err := Delivery(b.st, b.cfg, "month", 0, bnow)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Period != "month" || rep.From != "2026-12-01" || rep.To != "2026-12-31" {
		t.Fatalf("window %+v", rep)
	}
	byID := map[string]DeliveryInFlight{}
	for _, f := range rep.Now.InFlight {
		byID[f.ID] = f
	}
	if len(byID) != 3 {
		t.Fatalf("in flight: %+v", rep.Now.InFlight)
	}
	w5 := byID["w5"]
	if w5.Health != HealthBlocked || w5.TasksTotal != 3 || w5.TasksDone != 1 || w5.Stage != flightWaitingOnAnswer || w5.TypeLabel != "New feature" {
		t.Errorf("w5: %+v", w5)
	}
	if w5.ExpectedFinishP50 == nil || w5.ExpectedFinishP85 == nil {
		t.Errorf("three delivered features give a forecast: %+v", w5)
	}
	w6 := byID["w6"]
	if w6.Health != HealthAtRisk || w6.TypeLabel != "Not tagged yet" || len(w6.HealthReasons) == 0 {
		t.Errorf("w6: %+v", w6)
	}
	if byID["w3"].Health == HealthBlocked {
		t.Errorf("w3: %+v", byID["w3"])
	}
	wy := rep.Now.WaitingOnYou
	if wy.Count != 2 || wy.Items[0].ID != "w6" || wy.OldestSec != wy.Items[0].WaitSec || wy.Items[0].Kind != "question" {
		t.Errorf("waiting: %+v", wy)
	}
	if len(rep.Now.Projects) != 2 {
		t.Fatalf("projects: %+v", rep.Now.Projects)
	}
	for _, p := range rep.Now.Projects {
		switch p.Key {
		case "web":
			if p.Health != HealthBlocked || p.Blocked != 1 || p.Active != 1 {
				t.Errorf("web: %+v", p)
			}
		case "api":
			if p.Active != 2 || p.WaitingOnYou != 1 || p.DeliveredInWindow != 2 || p.AvgCycleSec == 0 {
				t.Errorf("api: %+v", p)
			}
		}
	}

	h := rep.Headline
	approx(t, "started", h.Started.Value, 6)
	approx(t, "finished", h.Finished.Value, 2)
	approx(t, "finished previous", h.Finished.Previous, 1)
	if h.CycleTimeP50Sec.Value <= 0 || h.CycleTimeP85Sec.Value < h.CycleTimeP50Sec.Value {
		t.Errorf("cycle: %+v %+v", h.CycleTimeP50Sec, h.CycleTimeP85Sec)
	}
	approx(t, "approval response", h.AvgApprovalResponseSec.Value, 30*60)
	approx(t, "plan changes", h.PlanChangesAfterApproval.Value, 1)
	approx(t, "not merged", h.DeliveredNotMerged.Value, 1)
	if h.ThroughputPerWeek.Value <= 0 {
		t.Errorf("throughput %+v", h.ThroughputPerWeek)
	}

	if len(rep.Flow.Weekly) == 0 || len(rep.Flow.WIPDaily) != 18 {
		t.Fatalf("flow: %d weeks %d days", len(rep.Flow.Weekly), len(rep.Flow.WIPDaily))
	}
	var started, finished int
	for _, w := range rep.Flow.Weekly {
		started += w.Started
		finished += w.Finished
	}
	if started != 6 || finished != 2 {
		t.Errorf("weekly sums %d %d", started, finished)
	}
	if len(rep.CycleByType) != 1 || rep.CycleByType[0].Key != "feature" || rep.CycleByType[0].Delivered != 2 {
		t.Errorf("cycle by type: %+v", rep.CycleByType)
	}
	var share float64
	for _, bn := range rep.Bottlenecks {
		share += bn.SharePct
	}
	if len(rep.Bottlenecks) != 5 || share < 99 || share > 101 {
		t.Errorf("bottlenecks: %+v", rep.Bottlenecks)
	}
	if rep.BlockedTaskSec <= 0 {
		t.Errorf("blocked time %d", rep.BlockedTaskSec)
	}
	sq := rep.Scope
	if sq.MergeConflicts != 1 || sq.EscalatedTasks != 1 || sq.PlanRevisions != 1 || sq.AvgTasksPerRequest <= 0 {
		t.Errorf("scope: %+v", sq)
	}
	if len(rep.Notes) == 0 {
		t.Error("notes")
	}

	text := rep.InFlightCSV()
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) != 4 || lines[0] != strings.Join(DeliveryCSVHeader, ",") {
		t.Errorf("csv: %q", text)
	}
}

func TestDeliveryEmpty(t *testing.T) {
	b := newBizEnv(t)
	rep, err := Delivery(b.st, b.cfg, "", 0, bnow)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Now.InFlight == nil || rep.Now.WaitingOnYou.Items == nil || rep.Now.Projects == nil || rep.Flow.Weekly == nil ||
		rep.CycleByType == nil || rep.Bottlenecks == nil || rep.Notes == nil {
		t.Fatalf("lists are [] not null: %+v", rep)
	}
	if _, err := Delivery(b.st, b.cfg, "decade", 0, bnow); err == nil {
		t.Fatal("bad period")
	}
}
