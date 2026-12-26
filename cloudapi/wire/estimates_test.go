package wire

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/cloudapi/forecast"
)

func goodRecords() EstimateRecords {
	return EstimateRecords{
		MachineID: "m1",
		Pieces: []PieceRecord{{
			WorkID: "0945dbc169e79137", PieceID: "forecast-contract", Status: PieceMerged, Kind: "backend",
			Grade: 4, ComputedGrade: 3, FloorGrade: 4, GradeMean: 2.6, Tier: 4, Risk: "high", Context: "large",
			Categories: map[string]int{"security": 5, "ambiguity": 1}, TrueFacts: []string{"touches_auth"}, Yes: 3, Blast: 2, Specificity: 0.5,
			ScopeEntries: 4, Acceptance: 3, DependsOn: 1, Builder: "opus", BuilderEffort: "high", Reviewer: "sonnet", ReviewerEffort: "medium",
			BuilderRatio: 1.7, ReviewerRatio: 1, EstLowMicros: 1, EstHighMicros: 2, BuilderMicros: 3, ReviewerMicros: 4, DurationSec: 60,
			Attempts: 1, ReviewRounds: 1, BuilderUsage: SessionUsage{Input: 10, Output: 5, Requests: 2}, FinishedAt: time.Unix(1, 0).UTC(),
		}},
		Commissions: []CommissionRecord{{
			WorkID: "0945dbc169e79137", Phase: "merged", Finished: true, Pieces: 3, GuessPieces: 2, Repos: 1, Planner: "opus",
			PlannerRatio: 1.7, PlanGrade: 4, Autonomy: "normal", PlanMicros: 1, MasterMicros: 2, TotalMicros: 10, PlanSec: 60, BuildSec: 600,
			ForecastP50Micros: 5, ForecastBasis: forecast.BasisDefaults, CreatedAt: time.Unix(1, 0).UTC(),
		}},
	}
}

func TestCheckEstimateRecords(t *testing.T) {
	if err := CheckEstimateRecords(goodRecords()); err != nil {
		t.Fatalf("good records: %v", err)
	}
	edge := goodRecords()
	edge.Pieces[0].Kind = strings.Repeat("k", MaxTelemetryText)
	edge.Pieces[0].PieceID = strings.Repeat("p", MaxEstimateIDLen)
	edge.Pieces[0].Specificity = 1
	for i := range MaxRecordFacts - 1 {
		edge.Pieces[0].TrueFacts = append(edge.Pieces[0].TrueFacts, fmt.Sprint("f", i))
	}
	for len(edge.Pieces) < MaxEstimateRecords {
		edge.Pieces = append(edge.Pieces, edge.Pieces[0])
	}
	if err := CheckEstimateRecords(edge); err != nil {
		t.Fatalf("records at the limits: %v", err)
	}
	if err := CheckEstimateRecords(EstimateRecords{MachineID: "m1"}); err != nil {
		t.Errorf("no records: %v", err)
	}
	for name, change := range map[string]func(*EstimateRecords){
		"machine id":           func(r *EstimateRecords) { r.MachineID = "../m" },
		"empty work id":        func(r *EstimateRecords) { r.Pieces[0].WorkID = "" },
		"work id with a slash": func(r *EstimateRecords) { r.Pieces[0].WorkID = "a/b" },
		"piece id with space":  func(r *EstimateRecords) { r.Pieces[0].PieceID = "my piece" },
		"long piece id":        func(r *EstimateRecords) { r.Pieces[0].PieceID = strings.Repeat("p", MaxEstimateIDLen+1) },
		"commission id":        func(r *EstimateRecords) { r.Commissions[0].WorkID = "Fix the login page" },
		"bad status":           func(r *EstimateRecords) { r.Pieces[0].Status = "building" },
		"no status":            func(r *EstimateRecords) { r.Pieces[0].Status = "" },
		"long kind":            func(r *EstimateRecords) { r.Pieces[0].Kind = strings.Repeat("k", MaxTelemetryText+1) },
		"long fact":            func(r *EstimateRecords) { r.Pieces[0].TrueFacts = []string{strings.Repeat("f", MaxTelemetryText+1)} },
		"long category": func(r *EstimateRecords) {
			r.Pieces[0].Categories = map[string]int{strings.Repeat("c", MaxTelemetryText+1): 2}
		},
		"long phase":                 func(r *EstimateRecords) { r.Commissions[0].Phase = strings.Repeat("p", MaxTelemetryText+1) },
		"long planner":               func(r *EstimateRecords) { r.Commissions[0].Planner = strings.Repeat("p", MaxTelemetryText+1) },
		"category score 0":           func(r *EstimateRecords) { r.Pieces[0].Categories["security"] = 0 },
		"category score 6":           func(r *EstimateRecords) { r.Pieces[0].Categories["security"] = 6 },
		"grade 6":                    func(r *EstimateRecords) { r.Pieces[0].Grade = 6 },
		"negative floor":             func(r *EstimateRecords) { r.Pieces[0].FloorGrade = -1 },
		"tier 6":                     func(r *EstimateRecords) { r.Pieces[0].Tier = 6 },
		"plan grade 6":               func(r *EstimateRecords) { r.Commissions[0].PlanGrade = 6 },
		"discovery dial 6":           func(r *EstimateRecords) { r.Commissions[0].DiscoveryDial = 6 },
		"negative plan detail dial":  func(r *EstimateRecords) { r.Commissions[0].PlanDetailDial = -1 },
		"unknown dial arm":           func(r *EstimateRecords) { r.Commissions[0].DialArm = "all" },
		"negative cost":              func(r *EstimateRecords) { r.Pieces[0].BuilderMicros = -1 },
		"negative duration":          func(r *EstimateRecords) { r.Pieces[0].DurationSec = -1 },
		"negative failures":          func(r *EstimateRecords) { r.Pieces[0].Failures = -1 },
		"negative usage":             func(r *EstimateRecords) { r.Pieces[0].ReviewerUsage.Compactions = -1 },
		"negative build time":        func(r *EstimateRecords) { r.Commissions[0].BuildSec = -1 },
		"negative piece build time":  func(r *EstimateRecords) { r.Pieces[0].BuildSec = -1 },
		"negative piece review time": func(r *EstimateRecords) { r.Pieces[0].ReviewSec = -1 },
		"negative diff additions":    func(r *EstimateRecords) { r.Pieces[0].DiffAdditions = -1 },
		"negative diff deletions":    func(r *EstimateRecords) { r.Pieces[0].DiffDeletions = -1 },
		"negative diff files":        func(r *EstimateRecords) { r.Pieces[0].DiffFiles = -1 },
		"first grade 6":              func(r *EstimateRecords) { r.Pieces[0].FirstGrade = 6 },
		"NaN first mean":             func(r *EstimateRecords) { r.Pieces[0].FirstGradeMean = math.NaN() },
		"negative additions":         func(r *EstimateRecords) { r.Commissions[0].Additions = -1 },
		"NaN ratio":                  func(r *EstimateRecords) { r.Pieces[0].BuilderRatio = math.NaN() },
		"infinite ratio":             func(r *EstimateRecords) { r.Pieces[0].ReviewerRatio = math.Inf(1) },
		"negative ratio":             func(r *EstimateRecords) { r.Commissions[0].PlannerRatio = -1 },
		"NaN mean":                   func(r *EstimateRecords) { r.Pieces[0].GradeMean = math.NaN() },
		"specificity over 1":         func(r *EstimateRecords) { r.Pieces[0].Specificity = 1.5 },
		"too many pieces": func(r *EstimateRecords) {
			r.Pieces = slices.Repeat(r.Pieces[:1], MaxEstimateRecords+1)
		},
		"too many commissions": func(r *EstimateRecords) {
			r.Commissions = slices.Repeat(r.Commissions[:1], MaxEstimateRecords+1)
		},
		"too many categories": func(r *EstimateRecords) {
			for i := range MaxRecordCategories + 1 {
				r.Pieces[0].Categories[fmt.Sprint("c", i)] = 1
			}
		},
		"too many facts": func(r *EstimateRecords) { r.Pieces[0].TrueFacts = make([]string, MaxRecordFacts+1) },
	} {
		rec := goodRecords()
		change(&rec)
		if err := CheckEstimateRecords(rec); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// A record that has not finished leaves its times out rather than sending year one.
func TestUnfinishedRecordsSendNoTime(t *testing.T) {
	raw, err := json.Marshal(CommissionRecord{WorkID: "w1"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "finished_at") || strings.Contains(string(raw), "created_at") {
		t.Errorf("%s", raw)
	}
}

func TestCheckEstimateModel(t *testing.T) {
	good := EstimateModel{Models: forecast.DefaultModels(), Pieces: 3}
	if err := CheckEstimateModel(good); err != nil {
		t.Fatalf("the defaults: %v", err)
	}
	for name, change := range map[string]func(*EstimateModel){
		"an invalid model":    func(m *EstimateModel) { m.Models.Builder.Features = "mystery" },
		"no models":           func(m *EstimateModel) { m.Models = forecast.Models{} },
		"negative pieces":     func(m *EstimateModel) { m.Pieces = -1 },
		"negative commission": func(m *EstimateModel) { m.Commissions = -1 },
	} {
		m := good
		m.Models = forecast.DefaultModels()
		change(&m)
		if err := CheckEstimateModel(m); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestRoutesListTheEstimateRoutes(t *testing.T) {
	for _, rt := range []string{"PUT /v1/estimates/records", "GET /v1/estimates/model"} {
		if !slices.Contains(Routes(), rt) {
			t.Errorf("%s is not listed", rt)
		}
	}
}
