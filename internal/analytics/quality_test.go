//go:build integration

package analytics

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/usage"
	"github.com/nickreck/guild/internal/work"
)

// The quality report reads the work package's ledger kinds and phases by their strings.
func TestQualityKindsAreTheWorkPackages(t *testing.T) {
	for got, want := range map[string]string{
		kindCIFailed: work.KindCIFailed, kindCIPassed: work.KindCIPassed, kindPRReady: work.KindPRReady,
		kindMergeRequested: work.KindMergeRequested, kindMendStarted: work.KindMendStarted, kindPRClosed: work.KindPRClosed,
		kindPRMerged: work.KindPRMerged, kindDeliverableState: work.KindDeliverableState, kindDeliverable: work.KindDeliverable,
		phaseDraftReady: work.PhaseDraftReady, phaseInReview: work.PhaseInReview, phaseMerged: work.PhaseMerged, phaseDone: work.PhaseDone,
	} {
		if got != want {
			t.Fatalf("analytics reads %q where the work package writes %q", got, want)
		}
	}
}

func h(n float64) time.Duration { return time.Duration(n * float64(time.Hour)) }

// qualityFixture builds, for December 2026 (now is Dec 18 noon), with every bug's events at the times
// they happened:
//
//	F1 merged Dec 3 (1000 lines, plan grade 7, built by sonnet and opus, planned by fable): CI failed once,
//	   an automatic Mend run fixed it; bugs B1 (fixed by an errand), B2 (being fixed by commission FX),
//	   B5 (a duplicate of B1), and B4 (found in November, fixed Dec 2).
//	F2 merged Dec 10 (500 lines), no bugs: CI failed twice, the owner's Mend run did not fix it.
//	F3 closed without merging Dec 11.
//	F4 merged in November: bug B3 (a GitHub issue, triage failed, won't fix, reopened once).
func qualityFixture(t *testing.T) *bizEnv {
	t.Helper()
	b := newBizEnv(t)
	b.work("F1", "api", "merged", bt(12, 1, 9, 0), "feature")
	b.must(b.st.SaveWork(store.Work{ID: "F1", Title: "Request F1", Repo: "api", Autonomy: 5, Phase: "merged", Closed: true, Type: "feature", TypeSource: "planner",
		ManagerSession: "m-F1", CreatedAt: bt(12, 1, 9, 0), UpdatedAt: bt(12, 3, 10, 0)}))
	b.must(b.st.SaveSession(store.Session{ID: "m-F1", Name: "m", Repo: "api", Tool: "claude", Model: "fable", Status: "finished", Role: "manager", WorkID: "F1",
		StartedAt: bt(12, 1, 9, 0), StateAt: bt(12, 1, 9, 0)}))
	b.must(b.st.SaveGraph(store.WorkGraph{WorkID: "F1", Version: 1, GraphJSON: "{}", PlanGrade: 7}, []store.WorkPiece{
		{WorkID: "F1", ID: "p1", Version: 1, Kind: "backend", Model: "sonnet", Status: "merged"},
		{WorkID: "F1", ID: "p2", Version: 1, Kind: "ui", Model: "opus", Status: "merged"},
	}))
	f1 := []struct {
		kind string
		at   time.Time
		data map[string]any
	}{
		{"phase", bt(12, 2, 10, 0), map[string]any{"to": "done"}},
		{"deliverable", bt(12, 2, 10, 5), map[string]any{"kind": "pr", "number": 1, "url": "u1"}},
		{"phase", bt(12, 2, 10, 5), map[string]any{"to": "pr_open"}},
		{"ci_failed", bt(12, 2, 11, 0), map[string]any{"sha": "a"}},
		{"mend_started", bt(12, 2, 11, 5), map[string]any{"auto": true, "sha": "a"}},
		{"ci_passed", bt(12, 2, 12, 0), map[string]any{"sha": "b"}},
		{"phase", bt(12, 2, 12, 0), map[string]any{"to": "draft_ready"}},
		{"pr_ready", bt(12, 2, 14, 0), nil},
		{"phase", bt(12, 2, 14, 1), map[string]any{"to": "in_review"}},
		{"merge_requested", bt(12, 3, 9, 0), nil},
		{"pr_merged", bt(12, 3, 10, 0), map[string]any{"number": 1, "state": "MERGED"}},
		{"deliverable_state", bt(12, 3, 10, 0), map[string]any{"number": 1, "state": "MERGED"}},
		{"phase", bt(12, 3, 10, 0), map[string]any{"to": "merged"}},
		{"pr_size", bt(12, 3, 10, 0), map[string]any{"additions": 800, "deletions": 200}},
	}
	for _, e := range f1 {
		b.entry("F1", e.kind, e.at, e.data)
	}

	b.work("F2", "api", "merged", bt(12, 8, 9, 0), "fix")
	for _, e := range []struct {
		kind string
		at   time.Time
		data map[string]any
	}{
		{"phase", bt(12, 9, 8, 0), map[string]any{"to": "done"}},
		{"ci_failed", bt(12, 9, 9, 0), map[string]any{"sha": "c"}},
		{"mend_started", bt(12, 9, 9, 10), map[string]any{"auto": false, "sha": "c"}},
		{"ci_failed", bt(12, 9, 10, 0), map[string]any{"sha": "d"}},
		{"ci_passed", bt(12, 9, 11, 0), map[string]any{"sha": "d"}},
		{"phase", bt(12, 9, 11, 0), map[string]any{"to": "draft_ready"}},
		{"pr_ready", bt(12, 9, 12, 0), nil},
		{"pr_merged", bt(12, 10, 10, 0), map[string]any{"state": "MERGED"}},
		{"pr_size", bt(12, 10, 10, 0), map[string]any{"additions": 400, "deletions": 100}},
	} {
		b.entry("F2", e.kind, e.at, e.data)
	}

	b.work("F3", "api", "not_merged", bt(12, 9, 9, 0), "")
	b.entry("F3", "pr_closed", bt(12, 11, 9, 0), map[string]any{"state": "CLOSED"})

	b.work("F4", "web", "merged", bt(11, 18, 9, 0), "fix")
	b.entry("F4", "deliverable_state", bt(11, 20, 12, 0), map[string]any{"state": "MERGED"})

	// The fix commission of B2, and the fix errand of B1.
	b.work("FX", "api", "implementing", bt(12, 7, 12, 0), "")
	b.spend("m-FX", bt(12, 8, 0, 0), 4)
	b.session("S1", "F1", "quick")
	b.spend("S1", bt(12, 5, 12, 0), 2)

	cost := int64(10e6)
	f1Merged, f4Merged := bt(12, 3, 10, 0), bt(11, 20, 12, 0)
	fileBugs(t, b, []fixtureBug{
		{store.Bug{ID: "B1", WorkID: "F1", Repo: "api", FoundAt: bt(12, 5, 10, 0), FeatureMergedAt: &f1Merged, FeatureCostMicros: &cost,
			Severity: "high", SeveritySource: "haiku", SuggestedSeverity: "high", TriageKind: "errand", FixKind: "errand"},
			[]ev{{"triaged", "open", bt(12, 5, 10, 0), nil}, {"fix_started", "fixing", bt(12, 5, 11, 0), map[string]any{"session_id": "S1"}}, {"fixed", "fixed", bt(12, 6, 10, 0), nil}}},
		{store.Bug{ID: "B2", WorkID: "F1", Repo: "api", FoundAt: bt(12, 7, 10, 0), FeatureMergedAt: &f1Merged, FeatureCostMicros: &cost,
			Severity: "low", SeveritySource: "owner", SuggestedSeverity: "medium", TriageKind: "errand", FixKind: "commission"},
			[]ev{{"triaged", "open", bt(12, 7, 10, 0), nil}, {"severity_changed", "open", bt(12, 7, 11, 0), nil}, {"fix_started", "fixing", bt(12, 7, 12, 0), map[string]any{"work_id": "FX"}}}},
		{store.Bug{ID: "B3", WorkID: "F4", Repo: "web", FoundAt: bt(12, 5, 12, 0), FeatureMergedAt: &f4Merged, Source: "github_issue", IssueNumber: 4, TriageFailed: true},
			[]ev{{"wont_fix", "wont_fix", bt(12, 5, 13, 0), nil}, {"reopened", "open", bt(12, 5, 14, 0), nil}, {"wont_fix", "wont_fix", bt(12, 6, 12, 0), nil}}},
		{store.Bug{ID: "B4", WorkID: "F1", Repo: "api", FoundAt: bt(11, 25, 10, 0)},
			[]ev{{"fix_started", "fixing", bt(11, 26, 10, 0), nil}, {"fixed", "fixed", bt(12, 2, 10, 0), nil}}},
		{store.Bug{ID: "B5", WorkID: "F1", Repo: "api", FoundAt: bt(12, 8, 10, 0), FeatureMergedAt: &f1Merged, FeatureCostMicros: &cost,
			Severity: "medium", SeveritySource: "haiku", SuggestedSeverity: "medium", TriageKind: "commission"},
			[]ev{{"triaged", "open", bt(12, 8, 10, 0), nil}, {"duplicate", "duplicate", bt(12, 8, 11, 0), nil}}},
	})
	return b
}

// ev is one event of a fixture bug: its kind, the status it leaves the bug in and when it happened.
type ev struct {
	kind, to string
	at       time.Time
	data     map[string]any
}

type fixtureBug struct {
	bug    store.Bug
	events []ev
}

// fileBugs files the bugs and writes their events at the times they happened, setting the times the
// daemon sets with each (fix started, fixed, fix merged and deployed).
func fileBugs(t *testing.T, b *bizEnv, bugs []fixtureBug) {
	t.Helper()
	for _, x := range bugs {
		if _, err := b.st.FileBug(x.bug); err != nil {
			t.Fatal(err)
		}
		for _, e := range x.events {
			_, err := b.st.UpdateBug(x.bug.ID, func(bg *store.Bug) ([]store.BugNote, error) {
				bg.Status = e.to
				switch e.kind {
				case "fix_started":
					if bg.FixingAt == nil {
						at := e.at
						bg.FixingAt = &at
					}
				case "fixed":
					at := e.at
					bg.FixedAt, bg.ClosedAt = &at, &at
				case "merged_awaiting_deploy":
					at := e.at
					bg.DeployWaitingAt = &at
				case "deployed":
					at := e.at
					bg.FixedAt, bg.ClosedAt, bg.DeployedAt = &at, &at, &at
				case "reopened":
					bg.ReopenCount++
				}
				return []store.BugNote{{Kind: e.kind, Data: e.data}}, nil
			})
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	// The events' times are when they happened, not when the fixture wrote them.
	for _, x := range bugs {
		all, err := b.st.BugEvents(x.bug.ID)
		if err != nil {
			t.Fatal(err)
		}
		for i, e := range all[1:] {
			if _, err := b.st.DB.Exec(`UPDATE bug_events SET at = ? WHERE id = ?`, x.events[i].at.UnixMilli(), e.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func f(v float64) *float64 { return &v }

// same compares a pointer metric with a value, nil meaning absent.
func same(got, want *float64) bool {
	if got == nil || want == nil {
		return got == want
	}
	return *got == *want
}

func show(v *float64) string {
	if v == nil {
		return "absent"
	}
	return fmt.Sprint(*v)
}

func wantSpread(t *testing.T, name string, got Spread, count int, median, p90 *float64) {
	t.Helper()
	if got.Count != count || !same(got.MedianSec, median) || !same(got.P90Sec, p90) {
		t.Fatalf("%s = count %d, median %s, p90 %s; want %d, %s, %s", name, got.Count, show(got.MedianSec), show(got.P90Sec), count, show(median), show(p90))
	}
}

func hours(n float64) *float64 { return f(n * 3600) }

func TestQualityReportCountsAndRates(t *testing.T) {
	b := qualityFixture(t)
	rep, err := Quality(b.st, b.cfg, "month", 0, bnow)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Period != "month" || rep.From != "2026-12-01" || rep.To != "2026-12-31" {
		t.Fatalf("window = %s %s to %s", rep.Period, rep.From, rep.To)
	}
	c := rep.Counts
	want := QualityCounts{Found: 4, Fixed: 1, Fixing: 1, Open: 0, WontFix: 1, Duplicate: 1, FixedInWindow: 2, Reopens: 1, ReopenedBugs: 1,
		MergedCommissions: 2, CommissionsWithBugs: 1, BugsInMerged: 3, ChangedLines: 1500}
	gotInts := []int{c.Found, c.Fixed, c.Fixing, c.Open, c.WontFix, c.Duplicate, c.FixedInWindow, c.Reopens, c.ReopenedBugs, c.MergedCommissions, c.CommissionsWithBugs, c.BugsInMerged, c.ChangedLines}
	wantInts := []int{want.Found, want.Fixed, want.Fixing, want.Open, want.WontFix, want.Duplicate, want.FixedInWindow, want.Reopens, want.ReopenedBugs, want.MergedCommissions, want.CommissionsWithBugs, want.BugsInMerged, want.ChangedLines}
	for i := range gotInts {
		if gotInts[i] != wantInts[i] {
			t.Fatalf("counts = %+v\nwant     %+v", c, want)
		}
	}
	for name, pair := range map[string][2]*float64{
		"fix rate":         {c.FixRatePct, f(25)},
		"reopen rate":      {c.ReopenRatePct, f(25)},
		"escape rate":      {c.EscapeRatePct, f(50)},
		"bugs per merged":  {c.BugsPerMergedCommission, f(1.5)},
		"bugs per 1k line": {c.BugsPerThousandLines, f(2)},
	} {
		if !same(pair[0], pair[1]) {
			t.Fatalf("%s = %s, want %s", name, show(pair[0]), show(pair[1]))
		}
	}
}

func TestQualityReportTimes(t *testing.T) {
	b := qualityFixture(t)
	rep, err := Quality(b.st, b.cfg, "month", 0, bnow)
	if err != nil {
		t.Fatal(err)
	}
	tm := rep.Times
	// Merge to found: 48h, 96h, 120h and 360h.
	wantSpread(t, "merge to found", tm.MergeToFound, 4, hours(108), hours(360))
	wantSpread(t, "found to fix started", tm.FoundToFixStarted, 2, hours(1.5), hours(2))
	wantSpread(t, "found to fixed", tm.FoundToFixed, 1, hours(24), hours(24))
	wantSpread(t, "merge to deployed", tm.MergeToDeployed, 0, nil, nil)
	if len(tm.InStatus) != 3 || tm.InStatus[0].Status != store.BugOpen || tm.InStatus[1].Status != store.BugFixing || tm.InStatus[2].Status != store.BugAwaitingDeploy {
		t.Fatalf("in status = %+v", tm.InStatus)
	}
	// Open: B1 1h, B2 2h, B3 1h + 22h, B5 1h. Fixing: B1 23h, B2 from Dec 7 noon to now (264h).
	wantSpread(t, "time open", tm.InStatus[0].Spread, 4, hours(1.5), hours(23))
	wantSpread(t, "time fixing", tm.InStatus[1].Spread, 2, hours(143.5), hours(264))
	wantSpread(t, "time waiting for a deploy", tm.InStatus[2].Spread, 0, nil, nil)
}

func TestQualityReportCostAndTriage(t *testing.T) {
	b := qualityFixture(t)
	rep, err := Quality(b.st, b.cfg, "month", 0, bnow)
	if err != nil {
		t.Fatal(err)
	}
	c := rep.Cost
	if c.TotalUSD != 6 || c.BugsWithFix != 2 || !same(c.MedianUSD, f(3)) || c.FeatureCostUSD != 10 || !same(c.FixSharePct, f(60)) {
		t.Fatalf("cost = %+v (median %s, share %s)", c, show(c.MedianUSD), show(c.FixSharePct))
	}
	tr := rep.Triage
	if tr.Triaged != 3 || tr.Failed != 1 || tr.KindCompared != 2 || tr.KindAgreed != 1 || !same(tr.KindAgreementPct, f(50)) ||
		tr.SeverityCompared != 3 || tr.SeverityAgreed != 2 || !same(tr.SeverityAgreementPct, f(66.7)) {
		t.Fatalf("triage = %+v (kind %s, severity %s)", tr, show(tr.KindAgreementPct), show(tr.SeverityAgreementPct))
	}
	if tr.CategoryCompared != 0 || tr.CategoryAgreementPct != nil || tr.ImpactCompared != 0 || tr.ImpactAgreementPct != nil {
		t.Fatalf("no bug has a suggested kind or impact, triage = %+v", tr)
	}
}

// groups renders a breakdown as "value bugs/fixed $cost; ...".
func groups(bd QualityBreakdown) string {
	var out []string
	for _, g := range bd.Groups {
		out = append(out, fmt.Sprintf("%s %d/%d $%g", g.Value, g.Bugs, g.Fixed, g.FixCostUSD))
	}
	return strings.Join(out, "; ")
}

func TestQualityReportBreakdowns(t *testing.T) {
	b := qualityFixture(t)
	rep, err := Quality(b.st, b.cfg, "month", 0, bnow)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"severity":      "High 1/1 $2; Low 1/0 $4; Medium 1/0 $0; Not set 1/0 $0",
		"category":      "Not set 4/1 $6",
		"impact":        "Not set 4/1 $6",
		"area":          "Not set 4/1 $6",
		"source":        "Described by you 3/1 $6; GitHub issue 1/0 $0",
		"project":       "Billing API 3/1 $6; web 1/0 $0",
		"type":          store.WorkTypeLabel("feature") + " 3/1 $6; " + store.WorkTypeLabel("fix") + " 1/0 $0",
		"planner_model": "fable 3/1 $6; Not set 1/0 $0",
		"builder_model": "opus 3/1 $6; sonnet 3/1 $6; Not set 1/0 $0",
		"autonomy":      "5 3/1 $6; 3 1/0 $0",
		"plan_grade":    "7 3/1 $6; Not set 1/0 $0",
		"pieces":        "2 3/1 $6; 0 1/0 $0",
		"needed_mend":   "yes 3/1 $6; no 1/0 $0",
		"fix_kind":      "Not started 2/0 $0; Commission 1/0 $4; Errand 1/1 $2",
	}
	if len(rep.Breakdowns) != len(bugDims) {
		t.Fatalf("%d breakdowns, want %d", len(rep.Breakdowns), len(bugDims))
	}
	for i, bd := range rep.Breakdowns {
		if bd.Key != bugDims[i].Key || bd.Label == "" {
			t.Fatalf("breakdown %d = %s %q", i, bd.Key, bd.Label)
		}
		if got := groups(bd); got != want[bd.Key] {
			t.Fatalf("%s:\n got %s\nwant %s", bd.Key, got, want[bd.Key])
		}
	}
}

func TestQualityReportTrendAndTopCommissions(t *testing.T) {
	b := qualityFixture(t)
	rep, err := Quality(b.st, b.cfg, "month", 0, bnow)
	if err != nil {
		t.Fatal(err)
	}
	var weeks []string
	for _, w := range rep.Weekly {
		weeks = append(weeks, fmt.Sprintf("%s %d/%d", w.WeekStart, w.Found, w.Fixed))
	}
	if got := strings.Join(weeks, "; "); got != "2026-11-30 2/2; 2026-12-07 2/0; 2026-12-14 0/0" {
		t.Fatalf("weekly = %s", got)
	}
	top := rep.TopCommissions
	if len(top) != 2 || top[0].WorkID != "F1" || top[0].Bugs != 3 || top[0].Open != 1 || top[0].FixCostUSD != 6 || top[0].Title != "Request F1" || top[0].Project != "Billing API" ||
		top[1].WorkID != "F4" || top[1].Bugs != 1 || top[1].Open != 0 {
		t.Fatalf("top commissions = %+v", top)
	}
}

func TestQualityReportPRFlow(t *testing.T) {
	b := qualityFixture(t)
	rep, err := Quality(b.st, b.cfg, "month", 0, bnow)
	if err != nil {
		t.Fatal(err)
	}
	p := rep.PRFlow
	wantSpread(t, "done to draft ready", p.DoneToDraftReady, 2, hours(2.5), hours(3))
	wantSpread(t, "draft ready to ready", p.DraftReadyToReady, 2, hours(1.5), hours(2))
	wantSpread(t, "ready to merged", p.ReadyToMerged, 2, hours(21), hours(22))
	wantSpread(t, "merge wait", p.MergeWait, 1, hours(1), hours(1))
	if p.CIFailures != 3 || p.CommissionsWithCI != 2 || !same(p.CIFailuresPerCommission, f(1.5)) {
		t.Fatalf("CI = %+v", p)
	}
	if a := p.AutoMend; a.Runs != 1 || a.Judged != 1 || a.Succeeded != 1 || !same(a.SuccessPct, f(100)) {
		t.Fatalf("automatic Mend = %+v", a)
	}
	if m := p.ManualMend; m.Runs != 1 || m.Judged != 1 || m.Succeeded != 0 || !same(m.SuccessPct, f(0)) {
		t.Fatalf("owner's Mend = %+v", m)
	}
	if p.Merged != 2 || p.NotMerged != 1 || !same(p.NotMergedPct, f(33.3)) {
		t.Fatalf("merged = %+v", p)
	}
}

// A Mend run with no CI result on a newer commit yet is counted but not judged.
func TestAMendRunWithoutALaterResultIsNotJudged(t *testing.T) {
	var p QualityPRFlow
	judgeMend(&p, []store.WorkEntry{
		{Kind: kindMendStarted, Data: map[string]any{"auto": true, "sha": "a"}},
		{Kind: kindCIFailed, Data: map[string]any{"sha": "a"}}, // the commit it started from
	})
	if p.AutoMend.Runs != 1 || p.AutoMend.Judged != 0 || p.ManualMend.Runs != 0 {
		t.Fatalf("%+v", p)
	}
}

// assertEmpty checks a report with nothing to measure: every count 0, every rate, median and
// percentile absent, and every list empty rather than null.
func assertEmpty(t *testing.T, rep QualityReport) {
	t.Helper()
	raw, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "NaN") || strings.Contains(string(raw), "Inf") {
		t.Fatalf("report = %s", raw)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	var walk func(path string, v any)
	walk = func(path string, v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, sub := range x {
				walk(path+"."+k, sub)
			}
		case []any:
			for i, sub := range x {
				walk(fmt.Sprintf("%s[%d]", path, i), sub)
			}
		case float64:
			if x != 0 {
				t.Fatalf("%s = %v in an empty window, want 0 or absent", path, x)
			}
		case nil:
			if strings.HasSuffix(path, "groups") || strings.HasSuffix(path, "top_commissions") || strings.HasSuffix(path, "breakdowns") || strings.HasSuffix(path, "weekly") ||
				strings.HasSuffix(path, "by_category") || strings.HasSuffix(path, "severities") {
				t.Fatalf("%s is null, want an empty list", path)
			}
		}
	}
	walk("", doc)
	c := rep.Counts
	for name, v := range map[string]*float64{"fix rate": c.FixRatePct, "reopen rate": c.ReopenRatePct, "escape rate": c.EscapeRatePct,
		"bugs per merged": c.BugsPerMergedCommission, "bugs per 1k lines": c.BugsPerThousandLines, "median cost": rep.Cost.MedianUSD,
		"fix share": rep.Cost.FixSharePct, "kind agreement": rep.Triage.KindAgreementPct, "severity agreement": rep.Triage.SeverityAgreementPct,
		"category agreement": rep.Triage.CategoryAgreementPct, "impact agreement": rep.Triage.ImpactAgreementPct,
		"CI per commission": rep.PRFlow.CIFailuresPerCommission, "auto Mend": rep.PRFlow.AutoMend.SuccessPct, "owner Mend": rep.PRFlow.ManualMend.SuccessPct,
		"not merged": rep.PRFlow.NotMergedPct} {
		if v != nil {
			t.Fatalf("%s = %v in an empty window, want absent", name, *v)
		}
	}
	for name, sp := range map[string]Spread{"merge to found": rep.Times.MergeToFound, "to fix started": rep.Times.FoundToFixStarted, "to fixed": rep.Times.FoundToFixed,
		"open": rep.Times.InStatus[0].Spread, "fixing": rep.Times.InStatus[1].Spread, "waiting for a deploy": rep.Times.InStatus[2].Spread,
		"merge to deployed": rep.Times.MergeToDeployed, "done to draft ready": rep.PRFlow.DoneToDraftReady,
		"draft ready to ready": rep.PRFlow.DraftReadyToReady, "ready to merged": rep.PRFlow.ReadyToMerged, "merge wait": rep.PRFlow.MergeWait} {
		if sp.Count != 0 || sp.MedianSec != nil || sp.P90Sec != nil {
			t.Fatalf("%s = %+v in an empty window, want absent", name, sp)
		}
	}
	if len(rep.Breakdowns) != len(bugDims) || len(rep.ByCategory) != 0 {
		t.Fatalf("breakdowns = %+v, by category = %+v", rep.Breakdowns, rep.ByCategory)
	}
}

func TestQualityReportOfAnEmptyWindow(t *testing.T) {
	b := qualityFixture(t)
	rep, err := Quality(b.st, b.cfg, "month", 12, bnow) // December 2025: nothing happened
	if err != nil {
		t.Fatal(err)
	}
	assertEmpty(t, rep)
	if len(rep.Weekly) == 0 {
		t.Fatal("a past window has its weeks, with nothing in them")
	}
}

func TestQualityReportOfAnEmptyStore(t *testing.T) {
	b := newBizEnv(t)
	rep, err := Quality(b.st, b.cfg, "", 0, bnow)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Period != "month" {
		t.Fatalf("period = %q", rep.Period)
	}
	assertEmpty(t, rep)
	if _, err := Quality(b.st, b.cfg, "decade", 0, bnow); err == nil {
		t.Fatal("an unknown period was accepted")
	}
}

func TestStatusTimesFollowTheEvents(t *testing.T) {
	at := func(hr float64) time.Time { return bnow.Add(h(hr)) }
	got := statusTimes([]store.BugEvent{
		{At: at(0), ToStatus: "open"},
		{At: at(1), ToStatus: "open"}, // triaged: no change
		{At: at(3), ToStatus: "fixing"},
		{At: at(4), ToStatus: "open"},
		{At: at(6), ToStatus: "fixing"},
	}, at(10))
	if got["open"] != h(5) || got["fixing"] != h(5) || len(got) != 2 {
		t.Fatalf("status times = %v", got)
	}
	if len(statusTimes(nil, bnow)) != 0 {
		t.Fatal("no events, no time")
	}
}

func TestTheBugsDatasetReturnsRows(t *testing.T) {
	b := qualityFixture(t)
	from, to, _ := BusinessRange("month", 0, bnow)
	res, err := Explore(b.st, b.cfg, usage.Table{}, Query{Dataset: "bugs", By: []string{"builder_model"},
		Measures: []string{"bugs", "fixed", "open", "wont_fix", "duplicate", "reopens", "triage_failed", "fix_cost", "found_to_fixed_sec", "fix_rate", "avg_found_to_fixed_sec", "fix_cost_per_bug"},
		Facets:   []string{"severity"}, From: from, To: to})
	if err != nil {
		t.Fatal(err)
	}
	tot := res.Totals
	if tot["bugs"] != 4 || tot["fixed"] != 1 || tot["open"] != 1 || tot["wont_fix"] != 1 || tot["duplicate"] != 1 || tot["reopens"] != 1 ||
		tot["triage_failed"] != 1 || tot["fix_cost"] != 6 || tot["found_to_fixed_sec"] != 86400 || tot["fix_rate"] != 25 ||
		tot["avg_found_to_fixed_sec"] != 86400 || tot["fix_cost_per_bug"] != 1.5 {
		t.Fatalf("totals = %v", tot)
	}
	if len(res.Groups) != 2 || res.Groups[0].Keys["builder_model"] != "opus, sonnet" || res.Groups[0].Values["bugs"] != 3 ||
		res.Groups[1].Keys["builder_model"] != labelNotSet || res.Groups[1].Values["bugs"] != 1 {
		t.Fatalf("groups = %+v", res.Groups)
	}
	if len(res.Facets["severity"]) != 4 {
		t.Fatalf("severity facet = %+v", res.Facets["severity"])
	}
	byStatus, err := Explore(b.st, b.cfg, usage.Table{}, Query{Dataset: "bugs", By: []string{"status", "commission"}, Measures: []string{"bugs"},
		Where: []Where{{Dim: "status", Values: []string{store.BugWontFix}, Not: true}}, From: from, To: to})
	if err != nil {
		t.Fatal(err)
	}
	if byStatus.Totals["bugs"] != 3 || byStatus.Groups[0].Keys["commission"] != "Request F1" {
		t.Fatalf("by status = %+v", byStatus)
	}
	var found bool
	for _, ds := range DatasetSchema().Datasets {
		found = found || ds.Key == "bugs"
	}
	if !found {
		t.Fatal("the schema does not list the bugs dataset")
	}
}

// A bug found in an errand and a bug linked to nothing count as bugs, but for no commission: not in
// the merged commissions' numbers, the feature cost or the commissions with the most bugs, whatever
// feature numbers they carry.
func TestQualityWithBugsOfNoCommission(t *testing.T) {
	b := qualityFixture(t)
	b.session("E9", "", "quick")
	b.session("S2", "", "quick")
	b.spend("S2", bt(12, 9, 12, 0), 1)
	lines, cost := 400, int64(50e6)
	for _, x := range []struct {
		bug  store.Bug
		note *store.BugNote
	}{
		{store.Bug{ID: "U1", Repo: "api", FoundAt: bt(12, 9, 10, 0), LinkState: store.LinkStateNone, LinkModel: "haiku",
			FeatureChangedLines: &lines, FeatureCostMicros: &cost}, nil},
		{store.Bug{ID: "U2", SessionID: "E9", Repo: "api", FoundAt: bt(12, 9, 11, 0), LinkState: store.LinkStateLinked, LinkModel: "haiku",
			FeaturePRNumber: 11, FeatureChangedLines: &lines, FeatureCostMicros: &cost, FixKind: store.BugFixErrand},
			&store.BugNote{Kind: store.BugEventFixStarted, Data: map[string]any{"session_id": "S2"}}},
	} {
		if _, err := b.st.FileBug(x.bug); err != nil {
			t.Fatal(err)
		}
		if x.note != nil {
			if _, err := b.st.UpdateBug(x.bug.ID, func(bg *store.Bug) ([]store.BugNote, error) {
				bg.Status = store.BugFixing
				return []store.BugNote{*x.note}, nil
			}); err != nil {
				t.Fatal(err)
			}
		}
	}
	rep, err := Quality(b.st, b.cfg, "month", 0, bnow)
	if err != nil {
		t.Fatal(err)
	}
	c := rep.Counts
	if c.Found != 6 || c.Open != 1 || c.Fixing != 2 || c.MergedCommissions != 2 || c.CommissionsWithBugs != 1 || c.BugsInMerged != 3 || c.ChangedLines != 1500 {
		t.Fatalf("counts = %+v", c)
	}
	if !same(c.BugsPerThousandLines, f(2)) || !same(c.BugsPerMergedCommission, f(1.5)) {
		t.Fatalf("rates = %s per 1k lines, %s per merged", show(c.BugsPerThousandLines), show(c.BugsPerMergedCommission))
	}
	if cs := rep.Cost; cs.TotalUSD != 7 || cs.BugsWithFix != 3 || cs.FeatureCostUSD != 10 {
		t.Fatalf("cost = %+v", cs)
	}
	top := rep.TopCommissions
	if len(top) != 2 || top[0].WorkID != "F1" || top[1].WorkID != "F4" {
		t.Fatalf("top commissions = %+v", top)
	}

	from, to, _ := BusinessRange("month", 0, bnow)
	res, err := Explore(b.st, b.cfg, usage.Table{}, Query{Dataset: "bugs", By: []string{"commission"}, Measures: []string{"bugs", "open", "fix_cost"}, From: from, To: to})
	if err != nil {
		t.Fatal(err)
	}
	if res.Totals["bugs"] != 6 || res.Totals["open"] != 3 || res.Totals["fix_cost"] != 7 {
		t.Fatalf("totals = %v", res.Totals)
	}
	var none *Group
	for i, g := range res.Groups {
		if g.Keys["commission"] == "" {
			t.Fatalf("a group with no commission name: %+v", res.Groups)
		}
		if g.Keys["commission"] == labelNoCommission {
			none = &res.Groups[i]
		}
	}
	if none == nil || none.Values["bugs"] != 2 || none.Values["fix_cost"] != 1 {
		t.Fatalf("the bugs of no commission = %+v (all %+v)", none, res.Groups)
	}
}
