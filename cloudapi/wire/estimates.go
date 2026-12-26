package wire

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/nickreck/guild/cloudapi/forecast"
)

// Limits of the cost records a Mac sends.
const (
	// MaxEstimateRecords is the most pieces, and the most commissions, in one PUT.
	MaxEstimateRecords = 100
	// MaxEstimateIDLen is the longest work or piece id in a record, in bytes.
	MaxEstimateIDLen = 64
	// MaxRecordCategories is the most category scores of a piece record.
	MaxRecordCategories = 32
	// MaxRecordFacts is the most true facts of a piece record.
	MaxRecordFacts = 64
)

// The arms of the dial experiment a commission record may name.
const (
	DialArmMax    = "max"
	DialArmPreset = "preset"
	DialArmOwner  = "owner"
)

// How a recorded piece ended.
const (
	PieceMerged  = "merged"
	PieceFailed  = "failed"
	PieceSkipped = "skipped"
)

// EstimateRecords is the body of PUT /v1/estimates/records: the cost history of finished pieces
// and of commissions, from one of the caller's machines. It holds numbers, ids and fixed words
// only: no title, name, path or text. A record is stored by its key and replaced when sent again.
type EstimateRecords struct {
	MachineID   string             `json:"machine_id"`
	Pieces      []PieceRecord      `json:"pieces"`
	Commissions []CommissionRecord `json:"commissions"`
}

// PieceRecord is one finished piece, keyed by machine, WorkID and PieceID.
type PieceRecord struct {
	WorkID  string `json:"work_id"`
	PieceID string `json:"piece_id"`
	// Status is PieceMerged, PieceFailed or PieceSkipped.
	Status string `json:"status"`
	Kind   string `json:"kind"`
	// Grade is the final grade; ComputedGrade, FloorGrade and GradeMean how it was reached (0
	// when unknown). Tier is the routing tier, Risk and Context the grade's derived words.
	Grade         int     `json:"grade"`
	ComputedGrade int     `json:"computed_grade"`
	FloorGrade    int     `json:"floor_grade"`
	GradeMean     float64 `json:"grade_mean"`
	Tier          int     `json:"tier"`
	Risk          string  `json:"risk"`
	Context       string  `json:"context"`
	// Categories are the grade's category scores (1 to 5) by category id, TrueFacts the ids of
	// its true facts, Yes how many facts the planner answered yes, Blast the blast radius score
	// and Specificity how pinned down the piece was (0 to 1).
	Categories  map[string]int `json:"categories"`
	TrueFacts   []string       `json:"true_facts"`
	Yes         int            `json:"yes"`
	Blast       int            `json:"blast"`
	Specificity float64        `json:"specificity"`
	// ScopeEntries, Acceptance and DependsOn count the piece's scope entries, acceptance
	// criteria and dependencies.
	ScopeEntries int `json:"scope_entries"`
	Acceptance   int `json:"acceptance"`
	DependsOn    int `json:"depends_on"`
	// Builder and Reviewer are the models, BuilderRatio and ReviewerRatio what they cost against
	// the forecast's reference model (0 when unknown).
	Builder        string  `json:"builder"`
	BuilderEffort  string  `json:"builder_effort"`
	Reviewer       string  `json:"reviewer"`
	ReviewerEffort string  `json:"reviewer_effort"`
	BuilderRatio   float64 `json:"builder_ratio"`
	ReviewerRatio  float64 `json:"reviewer_ratio"`
	// EstLowMicros and EstHighMicros are the routing estimate the piece was given.
	EstLowMicros  int64 `json:"est_low_micros"`
	EstHighMicros int64 `json:"est_high_micros"`
	// BuilderMicros and ReviewerMicros are what its builders and reviewers cost.
	BuilderMicros  int64 `json:"builder_micros"`
	ReviewerMicros int64 `json:"reviewer_micros"`
	// DurationSec is from its first start to its merge, 0 when it was not merged. BuildSec is the
	// part of it from the first start to the first time the builder reported done, ReviewSec the
	// rest (review rounds, merge, CI and any waiting); each is 0 when unknown.
	DurationSec int64 `json:"duration_sec"`
	BuildSec    int64 `json:"build_sec"`
	ReviewSec   int64 `json:"review_sec"`
	// DiffAdditions, DiffDeletions and DiffFiles are the size of the commits its builder sessions
	// made, the best explanation of what it cost (0 when no commit was recorded).
	DiffAdditions int64 `json:"diff_additions"`
	DiffDeletions int64 `json:"diff_deletions"`
	DiffFiles     int64 `json:"diff_files"`
	// FirstGrade and FirstGradeMean are how the first plan that held the piece graded it, before
	// any regrade, revised plan or override (0 when unknown), as a forecast sees it when a plan
	// is made.
	FirstGrade     int     `json:"first_grade"`
	FirstGradeMean float64 `json:"first_grade_mean"`
	// The effort it took: builder attempts, review rejections, review rounds, merge attempts,
	// consults of the planner, and failures.
	Attempts      int `json:"attempts"`
	Rejections    int `json:"rejections"`
	ReviewRounds  int `json:"review_rounds"`
	MergeAttempts int `json:"merge_attempts"`
	Consults      int `json:"consults"`
	Failures      int `json:"failures"`
	// BuilderUsage and ReviewerUsage are what its builder and reviewer sessions used.
	BuilderUsage  SessionUsage `json:"builder_usage"`
	ReviewerUsage SessionUsage `json:"reviewer_usage"`
	FinishedAt    time.Time    `json:"finished_at,omitzero"`
}

// SessionUsage is what agent sessions used together: tokens, requests, turns, tool calls and
// their errors, lines added and removed, and context compactions.
type SessionUsage struct {
	Input        int64 `json:"input"`
	Output       int64 `json:"output"`
	CacheRead    int64 `json:"cache_read"`
	CacheWrite   int64 `json:"cache_write"`
	Requests     int64 `json:"requests"`
	Turns        int64 `json:"turns"`
	ToolCalls    int64 `json:"tool_calls"`
	ToolErrors   int64 `json:"tool_errors"`
	LinesAdded   int64 `json:"lines_added"`
	LinesRemoved int64 `json:"lines_removed"`
	Compactions  int64 `json:"compactions"`
}

// CommissionRecord is one commission, keyed by machine and WorkID.
type CommissionRecord struct {
	WorkID string `json:"work_id"`
	Phase  string `json:"phase"`
	// Finished is true once the phase is done, merged or not merged.
	Finished bool `json:"finished"`
	// Pieces is how many pieces its plan has, GuessPieces how many the sizing model guessed,
	// Repos how many repos it touches.
	Pieces      int `json:"pieces"`
	GuessPieces int `json:"guess_pieces"`
	Repos       int `json:"repos"`
	// Planner is the master's model and PlannerRatio what it costs against the reference model
	// (0 when unknown); PlanGrade is the plan's grade and Autonomy its autonomy setting.
	Planner      string  `json:"planner"`
	PlannerRatio float64 `json:"planner_ratio"`
	PlanGrade    int     `json:"plan_grade"`
	Autonomy     string  `json:"autonomy"`
	// DiscoveryDial and PlanDetailDial are the strictness (1 to 5, 0 when unknown) the commission
	// ran Discovery and Plan detail at, and DialArm the arm of the dial experiment it was
	// randomised into (one of the DialArm words, empty when it was not part of one).
	DiscoveryDial  int    `json:"discovery_dial"`
	PlanDetailDial int    `json:"plan_detail_dial"`
	DialArm        string `json:"dial_arm"`
	// PlanMicros is what the master cost until planning ended, MasterMicros after that, and
	// TotalMicros what the whole commission cost.
	PlanMicros   int64 `json:"plan_micros"`
	MasterMicros int64 `json:"master_micros"`
	TotalMicros  int64 `json:"total_micros"`
	// PlanSec is from its creation to the end of planning, BuildSec from the plan's approval to
	// the last piece merged (0 while building).
	PlanSec  int64 `json:"plan_sec"`
	BuildSec int64 `json:"build_sec"`
	// The forecast the owner approved the plan with.
	ForecastP50Micros  int64  `json:"forecast_p50_micros"`
	ForecastLowMicros  int64  `json:"forecast_low_micros"`
	ForecastHighMicros int64  `json:"forecast_high_micros"`
	ForecastP50Sec     int64  `json:"forecast_p50_sec"`
	ForecastP85Sec     int64  `json:"forecast_p85_sec"`
	ForecastBasis      string `json:"forecast_basis"`
	// The planning estimate written when it started.
	PlanningP50Micros  int64 `json:"planning_p50_micros"`
	PlanningLowMicros  int64 `json:"planning_low_micros"`
	PlanningHighMicros int64 `json:"planning_high_micros"`
	PlanningP50Sec     int64 `json:"planning_p50_sec"`
	PlanningP85Sec     int64 `json:"planning_p85_sec"`
	// Activity: review rounds, consults of the planner, questions to the owner, tweak rounds.
	ReviewRounds   int `json:"review_rounds"`
	Consults       int `json:"consults"`
	OwnerQuestions int `json:"owner_questions"`
	TweakRounds    int `json:"tweak_rounds"`
	// Additions, Deletions and ChangedFiles are the size of its pull request.
	Additions    int       `json:"additions"`
	Deletions    int       `json:"deletions"`
	ChangedFiles int       `json:"changed_files"`
	CreatedAt    time.Time `json:"created_at,omitzero"`
	FinishedAt   time.Time `json:"finished_at,omitzero"`
}

// CheckEstimateRecords checks cost records: a good machine id; at most MaxEstimateRecords pieces
// and commissions; work and piece ids of 1..MaxEstimateIDLen letters, digits, '-', '_' or '.';
// no other string over MaxTelemetryText bytes; a known piece status; at most MaxRecordCategories
// category scores, each 1 to 5, and MaxRecordFacts true facts; grades and tiers 0 to 5; no
// negative count, cost or time; and every ratio, mean and specificity finite and not negative,
// specificity at most 1.
func CheckEstimateRecords(r EstimateRecords) error {
	if err := CheckMachineID(r.MachineID); err != nil {
		return err
	}
	if len(r.Pieces) > MaxEstimateRecords || len(r.Commissions) > MaxEstimateRecords {
		return fmt.Errorf("at most %d pieces and %d commissions", MaxEstimateRecords, MaxEstimateRecords)
	}
	for _, p := range r.Pieces {
		if err := checkPieceRecord(p); err != nil {
			return fmt.Errorf("piece %q of %q: %w", p.PieceID, p.WorkID, err)
		}
	}
	for _, c := range r.Commissions {
		if err := checkCommissionRecord(c); err != nil {
			return fmt.Errorf("commission %q: %w", c.WorkID, err)
		}
	}
	return nil
}

func checkPieceRecord(p PieceRecord) error {
	if err := checkEstimateIDs(p.WorkID, p.PieceID); err != nil {
		return err
	}
	if !slices.Contains([]string{PieceMerged, PieceFailed, PieceSkipped}, p.Status) {
		return fmt.Errorf("unknown status %q", p.Status)
	}
	if len(p.Categories) > MaxRecordCategories || len(p.TrueFacts) > MaxRecordFacts {
		return fmt.Errorf("at most %d categories and %d true facts", MaxRecordCategories, MaxRecordFacts)
	}
	texts := []string{p.Kind, p.Risk, p.Context, p.Builder, p.BuilderEffort, p.Reviewer, p.ReviewerEffort}
	texts = append(texts, p.TrueFacts...)
	for id, score := range p.Categories {
		if score < 1 || score > 5 {
			return fmt.Errorf("category %q scores %d, want 1 to 5", id, score)
		}
		texts = append(texts, id)
	}
	for _, g := range []int{p.Grade, p.ComputedGrade, p.FloorGrade, p.Tier, p.FirstGrade} {
		if g < 0 || g > 5 {
			return fmt.Errorf("a grade or tier is %d, want 0 to 5", g)
		}
	}
	if p.Specificity > 1 {
		return fmt.Errorf("specificity %v is over 1", p.Specificity)
	}
	numbers := []int64{int64(p.Yes), int64(p.Blast), int64(p.ScopeEntries), int64(p.Acceptance), int64(p.DependsOn),
		p.EstLowMicros, p.EstHighMicros, p.BuilderMicros, p.ReviewerMicros, p.DurationSec, p.BuildSec, p.ReviewSec,
		p.DiffAdditions, p.DiffDeletions, p.DiffFiles,
		int64(p.Attempts), int64(p.Rejections), int64(p.ReviewRounds), int64(p.MergeAttempts), int64(p.Consults), int64(p.Failures)}
	numbers = append(append(numbers, p.BuilderUsage.counts()...), p.ReviewerUsage.counts()...)
	return checkValues(texts, numbers, []float64{p.GradeMean, p.FirstGradeMean, p.Specificity, p.BuilderRatio, p.ReviewerRatio})
}

func checkCommissionRecord(c CommissionRecord) error {
	if err := checkEstimateIDs(c.WorkID); err != nil {
		return err
	}
	if c.PlanGrade < 0 || c.PlanGrade > 5 {
		return fmt.Errorf("plan grade %d, want 0 to 5", c.PlanGrade)
	}
	for _, d := range []int{c.DiscoveryDial, c.PlanDetailDial} {
		if d < 0 || d > 5 {
			return fmt.Errorf("a dial is %d, want 0 to 5", d)
		}
	}
	if !slices.Contains([]string{"", DialArmMax, DialArmPreset, DialArmOwner}, c.DialArm) {
		return fmt.Errorf("unknown dial arm %q", c.DialArm)
	}
	numbers := []int64{int64(c.Pieces), int64(c.GuessPieces), int64(c.Repos), c.PlanMicros, c.MasterMicros, c.TotalMicros,
		c.PlanSec, c.BuildSec, c.ForecastP50Micros, c.ForecastLowMicros, c.ForecastHighMicros, c.ForecastP50Sec, c.ForecastP85Sec,
		c.PlanningP50Micros, c.PlanningLowMicros, c.PlanningHighMicros, c.PlanningP50Sec, c.PlanningP85Sec,
		int64(c.ReviewRounds), int64(c.Consults), int64(c.OwnerQuestions), int64(c.TweakRounds),
		int64(c.Additions), int64(c.Deletions), int64(c.ChangedFiles)}
	return checkValues([]string{c.Phase, c.Planner, c.Autonomy, c.ForecastBasis}, numbers, []float64{c.PlannerRatio})
}

// counts are every count of u.
func (u SessionUsage) counts() []int64 {
	return []int64{u.Input, u.Output, u.CacheRead, u.CacheWrite, u.Requests, u.Turns, u.ToolCalls, u.ToolErrors,
		u.LinesAdded, u.LinesRemoved, u.Compactions}
}

// checkEstimateIDs checks work and piece ids.
func checkEstimateIDs(ids ...string) error {
	for _, id := range ids {
		if !validName(strings.ToLower(id), MaxEstimateIDLen) {
			return fmt.Errorf("bad id %q", id)
		}
	}
	return nil
}

// checkValues checks that no text is over MaxTelemetryText bytes, no number is negative and every
// real is finite and not negative.
func checkValues(texts []string, numbers []int64, reals []float64) error {
	for _, s := range texts {
		if len(s) > MaxTelemetryText {
			return fmt.Errorf("a text field is over %d bytes", MaxTelemetryText)
		}
	}
	for _, n := range numbers {
		if n < 0 {
			return fmt.Errorf("a count, cost or time is negative (%d)", n)
		}
	}
	for _, f := range reals {
		if math.IsNaN(f) || math.IsInf(f, 0) || f < 0 {
			return fmt.Errorf("a ratio or score is %v, want a finite number not below 0", f)
		}
	}
	return nil
}

// EstimateModel is GET /v1/estimates/model: the forecast models the service fitted on every
// signed-in account's cost records, when, on how many pieces and commissions, and the backtest
// scores the feature sets were chosen by. A service with too few records answers
// forecast.DefaultModels, with Pieces and Commissions the counts it has.
type EstimateModel struct {
	Models      forecast.Models  `json:"models"`
	FittedAt    time.Time        `json:"fitted_at,omitzero"`
	Pieces      int              `json:"pieces"`
	Commissions int              `json:"commissions"`
	Scores      []forecast.Score `json:"scores"`
}

// CheckEstimateModel checks an estimate model a Mac received: models that pass forecast.Valid,
// and no negative count.
func CheckEstimateModel(m EstimateModel) error {
	if err := forecast.Valid(m.Models); err != nil {
		return fmt.Errorf("estimate model: %w", err)
	}
	if m.Pieces < 0 || m.Commissions < 0 {
		return fmt.Errorf("estimate model: negative counts (%d pieces, %d commissions)", m.Pieces, m.Commissions)
	}
	return nil
}
