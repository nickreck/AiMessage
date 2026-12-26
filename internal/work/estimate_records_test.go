package work

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/cloudapi/forecast"
	"github.com/nickreck/guild/cloudapi/wire"
	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/store/storetest"
)

var recordsBase = time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)

// at is recordsBase plus some minutes.
func at(minutes int) time.Time { return recordsBase.Add(time.Duration(minutes) * time.Minute) }

// recordWork is one work item as the store mock holds it.
type recordWork struct {
	w        store.Work
	graph    factory.Graph
	rows     []store.WorkPiece
	entries  map[string][]store.WorkEntry
	builders map[string][]string
	reviews  map[string][]string
	managers []store.RoleSession
	// commits is what the builder sessions committed, first the pieces as the first plan graded them.
	commits map[string]store.CommitTotals
	first   []store.WorkPiece
	// planMicros answers SessionsCostMicros for the work item's managers before the end of
	// planning.
	planMicros int64
}

// recordsMock is a store mock holding the work items, newest first, with what every session cost
// and used.
func recordsMock(t *testing.T, costs map[string]int64, totals map[string]store.SessionTotals, works ...recordWork) *storetest.Mock {
	t.Helper()
	byID := map[string]recordWork{}
	var list []store.Work
	for _, rw := range works {
		byID[rw.w.ID] = rw
		list = append(list, rw.w)
	}
	m := storetest.New()
	m.ListWorkFunc = func(bool) ([]store.Work, error) { return list, nil }
	m.EntriesOfKindFunc = func(id, kind string) ([]store.WorkEntry, error) { return byID[id].entries[kind], nil }
	m.LatestGraphFunc = func(id string, _ int) (store.WorkGraph, bool, error) {
		rw, ok := byID[id]
		if !ok || len(rw.graph.Pieces) == 0 {
			return store.WorkGraph{}, false, nil
		}
		raw, err := json.Marshal(rw.graph)
		if err != nil {
			t.Fatal(err)
		}
		return store.WorkGraph{WorkID: id, Version: 1, GraphJSON: string(raw)}, true, nil
	}
	m.PiecesFunc = func(id string, _ int) ([]store.WorkPiece, error) { return byID[id].rows, nil }
	m.PieceSessionMapFunc = func(id string) (map[string][]string, error) { return byID[id].builders, nil }
	m.ReviewSessionMapFunc = func(id string) (map[string][]string, error) { return byID[id].reviews, nil }
	m.WorkSessionsOfRoleFunc = func(id, role string) ([]store.RoleSession, error) {
		if role != "manager" {
			t.Errorf("sessions of role %q read", role)
		}
		return byID[id].managers, nil
	}
	m.CostBySessionFunc = func(ids []string) (map[string]int64, error) { return costs, nil }
	m.SessionTotalsFunc = func(ids []string) (map[string]store.SessionTotals, error) { return totals, nil }
	m.CommitTotalsFunc = func([]string) (map[string]store.CommitTotals, error) {
		out := map[string]store.CommitTotals{}
		for _, rw := range works {
			for id, c := range rw.commits {
				out[id] = c
			}
		}
		return out, nil
	}
	m.FirstPiecesFunc = func(id string) (map[string]store.WorkPiece, error) {
		out := map[string]store.WorkPiece{}
		for _, p := range byID[id].first {
			out[p.ID] = p
		}
		return out, nil
	}
	m.SessionsCostMicrosFunc = func(ids []string, before time.Time) (int64, error) {
		for _, rw := range works {
			if len(rw.managers) > 0 && len(ids) > 0 && ids[0] == rw.managers[0].ID {
				return rw.planMicros, nil
			}
		}
		return 0, fmt.Errorf("unknown sessions %v", ids)
	}
	return m
}

// entry is a ledger entry of a kind at a time with data.
func entry(kind string, when time.Time, data map[string]any) store.WorkEntry {
	return store.WorkEntry{Kind: kind, At: when, Data: data}
}

func piece(id string) map[string]any { return map[string]any{"piece": id} }

// longFact is a true fact id longer than a record may carry.
var longFact = strings.Repeat("x", 100)

// merged is a finished commission: p1 merged after two builders and one review, p2 failed twice,
// p3 skipped before it started, and p4 still building (no record). Every number differs from the
// other commission's so a mix-up shows.
func mergedCommission() recordWork {
	grade := factory.Grade{Mean: 2.6, Computed: 3, Floor: 0, Final: 3, Risk: "medium", Context: "large",
		Categories: []factory.CategoryScore{{ID: "ambiguity", Score: 2}, {ID: "blast_radius", Score: 4}, {ID: "security", Score: 5}, {ID: "broken", Score: 9}},
		Facts:      []factory.FactResult{{ID: "touches_auth"}, {ID: longFact}}}
	gradeJSON, _ := json.Marshal(grade)
	return recordWork{
		w: store.Work{ID: "w-merged", Phase: PhaseMerged, Autonomy: 3, CreatedAt: recordsBase, ExtraRepos: []store.WorkRepo{{}},
			PolicyJSON: experimentPolicy(3, ArmMax)},
		graph: factory.Graph{Pieces: []factory.Piece{
			{ID: "p1", Kind: factory.KindBackend, Scope: []string{"a.go", "b/"}, Acceptance: []string{"x", "y", "z"},
				Facts: map[string]factory.FactAnswer{"touches_auth": {Yes: true}, "new_api": {Yes: true}, "docs": {}}},
			{ID: "p2", Kind: factory.KindUI, DependsOn: []string{"p1"}},
			{ID: "p3", Kind: factory.KindDocs},
			{ID: "p4", Kind: factory.KindBackend},
		}},
		rows: []store.WorkPiece{
			{WorkID: "w-merged", ID: "p1", Grade: 3, Tier: 4, Model: "opus", Effort: "xhigh", EstLowMicros: 1_000_000, EstHighMicros: 3_000_000,
				Status: store.PieceStatusMerged, Attempts: 2, Rejections: 1, MergeAttempts: 3, ReviewRound: 2, GradeJSON: string(gradeJSON),
				FinishedAt: new(at(81))},
			{WorkID: "w-merged", ID: "p2", Grade: 2, Tier: 2, Model: "sonnet", Effort: "low", Status: store.PieceStatusFailed, Attempts: 1,
				ReviewRound: 1, FinishedAt: new(at(50))},
			{WorkID: "w-merged", ID: "p3", Status: store.PieceStatusSkipped, FinishedAt: new(at(45))},
			{WorkID: "w-merged", ID: "p4", Grade: 1, Status: store.PieceStatusBuilding, ReviewRound: 4},
		},
		entries: map[string][]store.WorkEntry{
			KindApprovalRequest: {
				entry(KindApprovalRequest, at(5), map[string]any{"kind": "budget"}),
				entry(KindApprovalRequest, at(10), map[string]any{"kind": "handoff", "plan_grade": 2.0, "estimate_usd": 1.5}),
				entry(KindApprovalRequest, at(11), map[string]any{"kind": "handoff", "plan_grade": 3.0, "estimate_usd": 4.25,
					"estimate_low_micros": 2e6, "estimate_high_micros": 8e6, "estimate_p50_sec": 3600.0, "estimate_p85_sec": 7200.0,
					"estimate_time_basis": "history"}),
			},
			KindApproval: {
				entry(KindApproval, at(11), map[string]any{"kind": "handoff", "approved": false}),
				entry(KindApproval, at(12), map[string]any{"kind": "handoff", "approved": true}),
			},
			KindPhase: {
				entry(KindPhase, at(12), map[string]any{"from": PhaseAwaitingApproval, "to": PhaseImplementing}),
				entry(KindPhase, at(200), map[string]any{"from": PhaseInReview, "to": PhaseMerged}),
			},
			KindPieceStarted: {
				entry(KindPieceStarted, at(20), map[string]any{"piece": "p1", "session": "b1"}),
				entry(KindPieceStarted, at(30), map[string]any{"piece": "p2", "session": "b3"}),
				entry(KindPieceStarted, at(40), map[string]any{"piece": "p1", "session": "b2"}),
			},
			KindPieceDone:     {entry(KindPieceDone, at(55), piece("p1")), entry(KindPieceDone, at(70), piece("p1"))},
			KindPieceMerged:   {entry(KindPieceMerged, at(80), piece("p1"))},
			KindPieceFailed:   {entry(KindPieceFailed, at(35), piece("p2")), entry(KindPieceFailed, at(49), piece("p2"))},
			KindReviewStarted: {entry(KindReviewStarted, at(60), map[string]any{"piece": "p1", "session": "r1", "model": "sonnet", "effort": "high"})},
			KindConsult:       {entry(KindConsult, at(25), piece("p1")), entry(KindConsult, at(26), piece("p1")), entry(KindConsult, at(33), piece("p2"))},
			KindOwnerQuestion: {entry(KindOwnerQuestion, at(1), nil), entry(KindOwnerQuestion, at(2), nil), entry(KindOwnerQuestion, at(70), nil)},
			KindTweakStarted:  {entry(KindTweakStarted, at(150), nil)},
			kindPRSize:        {entry(kindPRSize, at(199), map[string]any{"additions": 120.0, "deletions": 30.0, "changed_files": 7.0})},
			KindPlanningEstimate: {entry(KindPlanningEstimate, at(0), map[string]any{"guess_pieces": 4.0, "p50_micros": 300_000.0,
				"low_micros": 100_000.0, "high_micros": 900_000.0, "p50_sec": 600.0, "p85_sec": 1200.0})},
		},
		// p1 was first graded 2 with a mean of 2.1 and regraded 3 since; its builders committed
		// 105 + 21 lines in 4 files together.
		first:      []store.WorkPiece{{WorkID: "w-merged", ID: "p1", Version: 1, Grade: 2, GradeJSON: `{"mean":2.1,"final":2}`}},
		commits:    map[string]store.CommitTotals{"b1": {Additions: 100, Deletions: 20, Files: 3}, "b2": {Additions: 5, Deletions: 1, Files: 1}},
		builders:   map[string][]string{"p1": {"b1", "b2", "b1"}, "p2": {"b3"}},
		reviews:    map[string][]string{"p1": {"r1"}},
		managers:   []store.RoleSession{{ID: "m1", Model: "opus"}, {ID: "m1b", Model: "sonnet"}},
		planMicros: 600,
	}
}

// building is a commission still building: q1 merged, and a piece whose id the cloud refuses.
func buildingCommission() recordWork {
	return recordWork{
		w: store.Work{ID: "w-building", Phase: PhaseImplementing, Autonomy: 5, CreatedAt: at(60)},
		graph: factory.Graph{Pieces: []factory.Piece{
			{ID: "q1", Kind: factory.KindUI},
			{ID: "Bad id!", Kind: factory.KindUI},
		}},
		rows: []store.WorkPiece{
			{WorkID: "w-building", ID: "q1", Grade: 1, Tier: 1, Model: "haiku", Status: store.PieceStatusMerged, ReviewRound: 1},
			{WorkID: "w-building", ID: "Bad id!", Grade: 1, Status: store.PieceStatusMerged},
		},
		entries: map[string][]store.WorkEntry{
			KindApprovalRequest: {entry(KindApprovalRequest, at(70), map[string]any{"kind": "handoff", "plan_grade": 1.0})},
			KindApproval:        {entry(KindApproval, at(75), map[string]any{"kind": "handoff", "approved": true})},
			KindPieceStarted:    {entry(KindPieceStarted, at(90), map[string]any{"piece": "q1", "session": "c1"})},
			KindPieceMerged:     {entry(KindPieceMerged, at(180), piece("q1")), entry(KindPieceMerged, at(181), piece("Bad id!"))},
		},
		builders:   map[string][]string{"q1": {"c1"}},
		reviews:    map[string][]string{},
		managers:   []store.RoleSession{{ID: "m2", Model: "sonnet"}},
		planMicros: 30_000,
	}
}

var recordCosts = map[string]int64{"b1": 100, "b2": 20, "b3": 7, "r1": 5, "m1": 1000, "m1b": 10, "c1": 9_999, "m2": 50_000}

var recordTotals = map[string]store.SessionTotals{
	"b1": {Input: 1, Output: 2, CacheRead: 3, CacheWrite: 4, Requests: 5, Turns: 6, ToolCalls: 7, ToolErrors: 8, LinesAdded: 9, LinesRemoved: 10, Compactions: 11},
	"b2": {Input: 100, Turns: 200},
	"r1": {Input: 7000, Requests: 3},
	"c1": {Output: 55},
}

func ratio(model string) float64 { return ratioOf(catalogRatio(), model) }

func TestEstimateRecordsTraceEveryFieldToItsSource(t *testing.T) {
	merged, building := mergedCommission(), buildingCommission()
	s := &Service{Store: recordsMock(t, recordCosts, recordTotals, building, merged)}
	pieces, comms, err := s.EstimateRecords()
	if err != nil {
		t.Fatal(err)
	}
	p1grade := storedGrade(merged.rows[0])
	wantPieces := []wire.PieceRecord{
		{WorkID: "w-building", PieceID: "q1", Status: wire.PieceMerged, Kind: "ui", Grade: 1, Tier: 1, Categories: map[string]int{}, TrueFacts: []string{},
			Blast: 1, Specificity: factory.Specificity(building.graph.Pieces[0], factory.Grade{}), Builder: "haiku", BuilderRatio: ratio("haiku"),
			BuilderMicros: 9_999, DurationSec: 90 * 60, ReviewRounds: 1, BuilderUsage: wire.SessionUsage{Output: 55}, FinishedAt: at(180)},
		{WorkID: "w-merged", PieceID: "p1", Status: wire.PieceMerged, Kind: "backend",
			Grade: 3, ComputedGrade: 3, GradeMean: 2.6, Tier: 4, Risk: "medium", Context: "large",
			Categories: map[string]int{"ambiguity": 2, "blast_radius": 4, "security": 5}, TrueFacts: []string{"touches_auth", strings.Repeat("x", wire.MaxTelemetryText)},
			Yes: 2, Blast: 4, Specificity: factory.Specificity(merged.graph.Pieces[0], p1grade), ScopeEntries: 2, Acceptance: 3,
			Builder: "opus", BuilderEffort: "xhigh", Reviewer: "sonnet", ReviewerEffort: "high", BuilderRatio: ratio("opus"), ReviewerRatio: ratio("sonnet"),
			EstLowMicros: 1_000_000, EstHighMicros: 3_000_000, BuilderMicros: 120, ReviewerMicros: 5, DurationSec: 60 * 60,
			BuildSec: 35 * 60, ReviewSec: 25 * 60, DiffAdditions: 105, DiffDeletions: 21, DiffFiles: 4, FirstGrade: 2, FirstGradeMean: 2.1,
			Attempts: 2, Rejections: 1, ReviewRounds: 2, MergeAttempts: 3, Consults: 2,
			BuilderUsage: wire.SessionUsage{Input: 101, Output: 2, CacheRead: 3, CacheWrite: 4, Requests: 5, Turns: 206, ToolCalls: 7, ToolErrors: 8,
				LinesAdded: 9, LinesRemoved: 10, Compactions: 11},
			ReviewerUsage: wire.SessionUsage{Input: 7000, Requests: 3}, FinishedAt: at(81)},
		{WorkID: "w-merged", PieceID: "p2", Status: wire.PieceFailed, Kind: "ui", Grade: 2, Tier: 2, Categories: map[string]int{}, TrueFacts: []string{},
			Blast: 1, Specificity: factory.Specificity(merged.graph.Pieces[1], factory.Grade{}), DependsOn: 1, Builder: "sonnet", BuilderEffort: "low",
			BuilderRatio: ratio("sonnet"), BuilderMicros: 7, Attempts: 1, ReviewRounds: 1, Consults: 1, Failures: 2, FinishedAt: at(50)},
		{WorkID: "w-merged", PieceID: "p3", Status: wire.PieceSkipped, Kind: "docs", Categories: map[string]int{}, TrueFacts: []string{},
			Blast: 1, Specificity: factory.Specificity(merged.graph.Pieces[2], factory.Grade{}), FinishedAt: at(45)},
	}
	if len(pieces) != len(wantPieces) {
		t.Fatalf("%d piece records, want %d: %+v", len(pieces), len(wantPieces), pieces)
	}
	for i := range wantPieces {
		if !reflect.DeepEqual(pieces[i], wantPieces[i]) {
			t.Errorf("piece %d:\n got %+v\nwant %+v", i, pieces[i], wantPieces[i])
		}
	}
	wantComms := []wire.CommissionRecord{
		{WorkID: "w-building", Phase: PhaseImplementing, Pieces: 2, Repos: 1, Planner: "sonnet", PlannerRatio: ratio("sonnet"), PlanGrade: 1,
			Autonomy: "5", DiscoveryDial: PresetDials(5).Discovery, PlanDetailDial: PresetDials(5).PlanDetail, PlanMicros: 30_000, TotalMicros: 59_999, PlanSec: 10 * 60, ReviewRounds: 1, CreatedAt: at(60)},
		{WorkID: "w-merged", Phase: PhaseMerged, Finished: true, Pieces: 4, GuessPieces: 4, Repos: 2, Planner: "opus", PlannerRatio: ratio("opus"),
			PlanGrade: 3, Autonomy: "3", DiscoveryDial: 5, PlanDetailDial: 5, DialArm: wire.DialArmMax, PlanMicros: 600, MasterMicros: 410, TotalMicros: 1142, PlanSec: 10 * 60, BuildSec: 68 * 60,
			ForecastP50Micros: 4_250_000, ForecastLowMicros: 2_000_000, ForecastHighMicros: 8_000_000, ForecastP50Sec: 3600, ForecastP85Sec: 7200,
			ForecastBasis: "history", PlanningP50Micros: 300_000, PlanningLowMicros: 100_000, PlanningHighMicros: 900_000,
			PlanningP50Sec: 600, PlanningP85Sec: 1200, ReviewRounds: 7, Consults: 3, OwnerQuestions: 3, TweakRounds: 1,
			Additions: 120, Deletions: 30, ChangedFiles: 7, CreatedAt: recordsBase, FinishedAt: at(200)},
	}
	if !reflect.DeepEqual(comms, wantComms) {
		t.Errorf("commissions:\n got %+v\nwant %+v", comms, wantComms)
	}
	body := wire.EstimateRecords{MachineID: "mac-1", Pieces: pieces, Commissions: comms}
	if err := wire.CheckEstimateRecords(body); err != nil {
		t.Errorf("the cloud refuses the records: %v", err)
	}
}

// The newest maxPieceRecords finished pieces are kept.
func TestEstimateRecordsKeepTheNewestPieces(t *testing.T) {
	rw := recordWork{w: store.Work{ID: "big", Phase: PhaseImplementing}, entries: map[string][]store.WorkEntry{}}
	const n = maxPieceRecords + 5
	for i := range n {
		id := fmt.Sprintf("p%04d", i)
		rw.graph.Pieces = append(rw.graph.Pieces, factory.Piece{ID: id, Kind: factory.KindBackend})
		rw.rows = append(rw.rows, store.WorkPiece{ID: id, Grade: 1, Status: store.PieceStatusMerged, FinishedAt: new(at(i))})
	}
	pieces, _, err := (&Service{Store: recordsMock(t, nil, nil, rw)}).EstimateRecords()
	if err != nil {
		t.Fatal(err)
	}
	if len(pieces) != maxPieceRecords || pieces[0].PieceID != fmt.Sprintf("p%04d", n-1) || pieces[len(pieces)-1].PieceID != "p0005" {
		t.Fatalf("%d records, from %s to %s", len(pieces), pieces[0].PieceID, pieces[len(pieces)-1].PieceID)
	}
}

// A commission still planning has no commission record, nor does one without a master.
func TestACommissionStillPlanningOrWithoutAMasterHasNoRecord(t *testing.T) {
	planning := buildingCommission()
	planning.entries = map[string][]store.WorkEntry{}
	noMaster := mergedCommission()
	noMaster.managers = nil
	for name, rw := range map[string]recordWork{"planning": planning, "no master": noMaster} {
		t.Run(name, func(t *testing.T) {
			_, comms, err := (&Service{Store: recordsMock(t, recordCosts, recordTotals, rw)}).EstimateRecords()
			if err != nil || len(comms) != 0 {
				t.Fatalf("%+v %v", comms, err)
			}
		})
	}
}

// A planning that ended by moving out of planning, without a handoff request, still ends there.
func TestPlanningEndsAtTheMoveOutOfPlanningWithoutAHandoffRequest(t *testing.T) {
	rw := buildingCommission()
	rw.entries[KindApprovalRequest] = nil
	rw.entries[KindPhase] = []store.WorkEntry{entry(KindPhase, at(65), map[string]any{"from": PhasePlanning})}
	_, comms, err := (&Service{Store: recordsMock(t, recordCosts, recordTotals, rw)}).EstimateRecords()
	if err != nil || len(comms) != 1 || comms[0].PlanSec != 5*60 || comms[0].PlanGrade != 0 {
		t.Fatalf("%+v %v", comms, err)
	}
}

// A work item whose ledger cannot be read is left out and the rest are kept; a failed listing of
// the work items is an error.
func TestEstimateRecordsSkipAnUnreadableWorkItem(t *testing.T) {
	m := recordsMock(t, recordCosts, recordTotals, buildingCommission(), mergedCommission())
	held := m.EntriesOfKindFunc
	m.EntriesOfKindFunc = func(id, kind string) ([]store.WorkEntry, error) {
		if id == "w-building" {
			return nil, errors.New("disk gone")
		}
		return held(id, kind)
	}
	pieces, comms, err := (&Service{Store: m}).EstimateRecords()
	if err != nil || len(pieces) != 3 || len(comms) != 1 || comms[0].WorkID != "w-merged" {
		t.Fatalf("%d pieces, %+v, %v", len(pieces), comms, err)
	}
	m.ListWorkFunc = func(bool) ([]store.Work, error) { return nil, errors.New("disk gone") }
	if _, _, err := (&Service{Store: m}).EstimateRecords(); err == nil {
		t.Fatal("no error when the work items cannot be listed")
	}
}

// Every builder, reviewer and master session is priced, and its usage read, once per work item.
func TestEstimateRecordsReadCostsOncePerWorkItem(t *testing.T) {
	m := recordsMock(t, recordCosts, recordTotals, mergedCommission())
	if _, _, err := (&Service{Store: m}).EstimateRecords(); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"CostBySession", "SessionTotals", "SessionsCostMicros"} {
		if calls := m.Calls(method); len(calls) != 1 {
			t.Errorf("%s called %d times, want once", method, len(calls))
		}
	}
}

// A work item whose costs or usage cannot be read sends nothing this time, rather than records
// that read as free; the other work items' records still come through. One whose planning cost
// cannot be read keeps its pieces and leaves its commission out.
func TestAWorkItemWhoseCostsCannotBeReadIsLeftOut(t *testing.T) {
	gone := errors.New("disk gone")
	ofMerged := func(ids []string) bool { return slices.Contains(ids, "m1") }
	for name, tc := range map[string]struct {
		breaks func(m *storetest.Mock, next *storetest.Mock)
		pieces int
	}{
		"costs": {func(m, next *storetest.Mock) {
			m.CostBySessionFunc = func(ids []string) (map[string]int64, error) {
				if ofMerged(ids) {
					return nil, gone
				}
				return next.CostBySession(ids)
			}
		}, 1},
		"usage": {func(m, next *storetest.Mock) {
			m.SessionTotalsFunc = func(ids []string) (map[string]store.SessionTotals, error) {
				if ofMerged(ids) {
					return nil, gone
				}
				return next.SessionTotals(ids)
			}
		}, 1},
		"planning cost": {func(m, next *storetest.Mock) {
			m.SessionsCostMicrosFunc = func(ids []string, before time.Time) (int64, error) {
				if ofMerged(ids) {
					return 0, gone
				}
				return next.SessionsCostMicros(ids, before)
			}
		}, 4},
	} {
		t.Run(name, func(t *testing.T) {
			m := recordsMock(t, recordCosts, recordTotals, buildingCommission(), mergedCommission())
			tc.breaks(m, recordsMock(t, recordCosts, recordTotals, buildingCommission(), mergedCommission()))
			pieces, comms, err := (&Service{Store: m}).EstimateRecords()
			if err != nil {
				t.Fatal(err)
			}
			if len(pieces) != tc.pieces || pieces[0].WorkID != "w-building" || pieces[0].BuilderMicros != 9_999 {
				t.Errorf("%d pieces: %+v", len(pieces), pieces)
			}
			if len(comms) != 1 || comms[0].WorkID != "w-building" || comms[0].TotalMicros != 59_999 {
				t.Errorf("commissions %+v", comms)
			}
		})
	}
}

// A grade with more categories and facts than a record carries is cut to the limits, and the
// record still passes the cloud's check.
func TestARecordCutsTooManyCategoriesAndFacts(t *testing.T) {
	var g factory.Grade
	for i := range wire.MaxRecordCategories + 3 {
		g.Categories = append(g.Categories, factory.CategoryScore{ID: fmt.Sprintf("c%02d", i), Score: 2})
	}
	for i := range wire.MaxRecordFacts + 3 {
		g.Facts = append(g.Facts, factory.FactResult{ID: fmt.Sprintf("f%02d", i)})
	}
	raw, _ := json.Marshal(g)
	rw := buildingCommission()
	rw.rows[0].GradeJSON = string(raw)
	pieces, _, err := (&Service{Store: recordsMock(t, recordCosts, recordTotals, rw)}).EstimateRecords()
	if err != nil || len(pieces) != 1 {
		t.Fatalf("%+v %v", pieces, err)
	}
	p := pieces[0]
	if len(p.Categories) != wire.MaxRecordCategories || len(p.TrueFacts) != wire.MaxRecordFacts || p.Categories["c00"] != 2 {
		t.Fatalf("%d categories, %d facts", len(p.Categories), len(p.TrueFacts))
	}
	if err := wire.CheckEstimateRecords(wire.EstimateRecords{MachineID: "mac-1", Pieces: pieces}); err != nil {
		t.Fatal(err)
	}
}

func TestForecastModelsAreTheCloudsWhenItHasOne(t *testing.T) {
	cloud := forecast.DefaultModels()
	cloud.Builder.Basis, cloud.Builder.Features = forecast.BasisHistory, forecast.FeatureKindEffort
	for name, tc := range map[string]struct {
		forecast func() (forecast.Models, bool)
		want     forecast.Models
	}{
		"no cloud":      {nil, forecast.DefaultModels()},
		"none served":   {func() (forecast.Models, bool) { return cloud, false }, forecast.DefaultModels()},
		"a cloud model": {func() (forecast.Models, bool) { return cloud, true }, cloud},
	} {
		t.Run(name, func(t *testing.T) {
			got, r := (&Service{Store: storetest.New(), Forecast: tc.forecast}).forecastModels()
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
			if want, _ := catalogRatio()("opus"); ratioOf(r, "opus") != want {
				t.Errorf("not the catalog's ratio")
			}
		})
	}
}

// experimentPolicy is the stored policy of a commission that was randomised into arm: Discovery and
// Plan detail at the strictest for ArmMax, the slider's values otherwise.
func experimentPolicy(level int, arm string) string {
	var d *Dials
	if arm == ArmMax {
		d = &Dials{Discovery: MaxDial, PlanDetail: MaxDial}
	}
	pol := PolicyFor(level, d)
	pol.Experiment = arm
	return pol.Marshal()
}
