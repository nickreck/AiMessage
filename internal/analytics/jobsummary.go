package analytics

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/nickreck/aimessage/internal/store"
	"github.com/nickreck/aimessage/internal/usage"
)

// JobSummary is one flat row per job: its shape, time by stage, spend against estimate, and how many
// of each kind of step happened. Times are seconds, money is US dollars, and a count of zero means
// none happened. review_rounds_setting is the item's own setting (0 means the default applies).
// JSON keys are only ever added (see JobEventSchemaVersion).
type JobSummary struct {
	WorkID              string   `json:"work_id"`
	Title               string   `json:"title"`
	Repo                string   `json:"repo"`
	Shape               string   `json:"shape"`
	Type                string   `json:"type"`
	Autonomy            int      `json:"autonomy"`
	ReviewRoundsSetting int      `json:"review_rounds_setting"`
	CreatedAt           string   `json:"created_at"`
	EndedAt             string   `json:"ended_at"`
	FinalPhase          string   `json:"final_phase"`
	LeadTimeSec         float64  `json:"lead_time_sec"`
	PlanningSec         float64  `json:"planning_sec"`
	AwaitingApprovalSec float64  `json:"awaiting_approval_sec"`
	BuildingSec         float64  `json:"building_sec"`
	CheckingSec         float64  `json:"checking_sec"`
	WaitingOnYouSec     float64  `json:"waiting_on_you_sec"`
	PlanVersions        int      `json:"plan_versions"`
	PlanGrade           int      `json:"plan_grade"`
	Pieces              int      `json:"pieces"`
	EstLowUSD           *float64 `json:"est_low_usd"`
	EstHighUSD          *float64 `json:"est_high_usd"`
	SpendUSD            float64  `json:"spend_usd"`
	ReworkSpendUSD      float64  `json:"rework_spend_usd"`

	ReviewRoundsTotal       int     `json:"review_rounds_total"`
	ReviewRoundsMaxPerPiece int     `json:"review_rounds_max_per_piece"`
	ReviewsChangesRequested int     `json:"reviews_changes_requested"`
	Consults                int     `json:"consults"`
	ConsultsHeld            int     `json:"consults_held"`
	DirectivesToBuilders    int     `json:"directives_to_builders"`
	OwnerQuestions          int     `json:"owner_questions"`
	OwnerAnswers            int     `json:"owner_answers"`
	MedianOwnerWaitSec      float64 `json:"median_owner_wait_sec"`
	Approvals               int     `json:"approvals"`
	Rejections              int     `json:"rejections"`
	Escalations             int     `json:"escalations"`
	MergeConflicts          int     `json:"merge_conflicts"`
	Relaunches              int     `json:"relaunches"`
	ToolCalls               int     `json:"tool_calls"`
	ToolCallErrors          int     `json:"tool_call_errors"`
	AgentTurns              int     `json:"agent_turns"`
	ModelsByRole            string  `json:"models_by_role"`
	InputTokens             int64   `json:"input_tokens"`
	OutputTokens            int64   `json:"output_tokens"`
}

// jobCounts are the numbers of steps of each kind inside a window.
type jobCounts struct {
	ReviewRounds, ReviewRoundsMaxPerPiece, ReviewsChangesRequested int
	Consults, ConsultsHeld, DirectivesToBuilders                   int
	OwnerQuestions, OwnerAnswers, Approvals, Rejections            int
	Escalations, MergeConflicts, Relaunches                        int
	ToolCalls, ToolCallErrors                                      int
}

// inSpan reports whether at is in [from, to); a zero bound is open.
func inSpan(at, from, to time.Time) bool {
	return (from.IsZero() || !at.Before(from)) && (to.IsZero() || at.Before(to))
}

// countEntries counts a job's ledger steps at or after from and before to.
func countEntries(es []store.WorkEntry, from, to time.Time) jobCounts {
	var c jobCounts
	perPiece := map[string]int{}
	for _, e := range es {
		if !inSpan(e.At, from, to) {
			continue
		}
		switch e.Kind {
		case kindReviewRequested:
			c.ReviewRounds++
			perPiece[reviewKey(e).piece]++
		case kindReview:
			if v, _ := e.Data["verdict"].(string); v == "changes_requested" {
				c.ReviewsChangesRequested++
			}
		case kindConsult:
			c.Consults++
		case kindConsultHeld:
			c.ConsultsHeld++
		case kindDirective:
			if e.FromRole == roleManager && e.ToRole == roleWorker {
				c.DirectivesToBuilders++
			}
		case kindOwnerQuestion:
			c.OwnerQuestions++
		case kindOwnerAnswer:
			c.OwnerAnswers++
		case kindApproval:
			if ok, _ := e.Data["approved"].(bool); ok {
				c.Approvals++
			} else {
				c.Rejections++
			}
		case kindPieceEscalated:
			c.Escalations++
		case kindMergeConflict:
			c.MergeConflicts++
		case kindSessionRelaunch:
			c.Relaunches++
		}
	}
	for _, n := range perPiece {
		c.ReviewRoundsMaxPerPiece = max(c.ReviewRoundsMaxPerPiece, n)
	}
	return c
}

// countCalls counts a job's work tool calls at or after from and before to.
func countCalls(calls []store.WorkToolCall, from, to time.Time) (n, failed int) {
	for _, c := range calls {
		if !inSpan(c.At, from, to) {
			continue
		}
		n++
		if !c.OK {
			failed++
		}
	}
	return n, failed
}

// JobSummaries returns one summary per job created at or after since, newest last.
func JobSummaries(st *store.Store, prices usage.Table, since time.Time) ([]JobSummary, error) {
	return jobSummaries(st, prices, since, time.Now())
}

// farFuture bounds an open window.
var farFuture = time.Unix(1<<40, 0)

func jobSummaries(st *store.Store, prices usage.Table, since, now time.Time) ([]JobSummary, error) {
	set, err := loadJobSet(st, prices, "")
	if err != nil {
		return nil, err
	}
	works, err := st.ListWork(true)
	if err != nil {
		return nil, err
	}
	out := []JobSummary{}
	for _, w := range works {
		if !since.IsZero() && w.CreatedAt.Before(since) {
			continue
		}
		j, err := set.readJob(w)
		if err != nil {
			return nil, err
		}
		s, err := set.summarize(j, now)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].CreatedAt < out[b].CreatedAt })
	return out, nil
}

// summarize builds one job's summary. Stages, estimates and spend come from the reading the business
// report uses (newReqFact), but spend prices the rows without a stored cost the way the events do.
func (set *jobSet) summarize(j *job, now time.Time) (JobSummary, error) {
	w := j.w
	// A session the sessions table no longer has still counts, through the ledger and its usage.
	var sess []store.Session
	for _, id := range j.sessions {
		if s, ok := set.sessions[id]; ok {
			sess = append(sess, s)
			continue
		}
		in := j.info[id]
		sess = append(sess, store.Session{ID: id, WorkID: w.ID, Role: in.role, Model: in.model, Effort: in.effort, Tool: in.tool})
	}
	price := func(u store.Usage) (int64, bool) {
		micros, how := set.usageCost(u)
		return micros, how != ""
	}
	f, err := newReqFact(set.st, w, j.entries, sess, set.usage, now, price)
	if err != nil {
		return JobSummary{}, err
	}
	raw := set.jobEvents(j, false)

	s := JobSummary{WorkID: w.ID, Title: w.Title, Repo: w.Repo, Shape: w.Shape, Type: w.Type, Autonomy: w.Autonomy,
		ReviewRoundsSetting: w.ReviewRounds, CreatedAt: stamp(w.CreatedAt), FinalPhase: w.Phase, Pieces: len(f.pieces)}
	if f.state != StateInProgress {
		s.EndedAt = stamp(f.end)
	}
	s.LeadTimeSec = secondsOf(f.end.Sub(f.created))
	st := f.stages(time.Time{}, farFuture)
	s.PlanningSec = secondsOf(st.Planning)
	s.AwaitingApprovalSec = secondsOf(st.AwaitingApproval)
	s.BuildingSec = secondsOf(st.Building)
	s.CheckingSec = secondsOf(st.Checking)
	s.WaitingOnYouSec = secondsOf(st.WaitingOnYou)

	plans, err := set.st.ListPlans(w.ID)
	if err != nil {
		return JobSummary{}, err
	}
	s.PlanVersions = len(plans)
	if g, ok, err := set.st.LatestGraph(w.ID, 0); err == nil && ok {
		s.PlanGrade = g.PlanGrade
	}
	if f.hasEst {
		lo, hi := f.estLow, f.estHigh
		s.EstLowUSD, s.EstHighUSD = &lo, &hi
	}
	spend := f.spend(time.Time{}, farFuture)
	s.SpendUSD = sumStages(spend)
	s.ReworkSpendUSD = spend[stageRework]

	c := countEntries(j.entries, time.Time{}, farFuture)
	s.ReviewRoundsTotal, s.ReviewRoundsMaxPerPiece = c.ReviewRounds, c.ReviewRoundsMaxPerPiece
	s.ReviewsChangesRequested, s.Consults, s.ConsultsHeld = c.ReviewsChangesRequested, c.Consults, c.ConsultsHeld
	s.DirectivesToBuilders, s.OwnerQuestions, s.OwnerAnswers = c.DirectivesToBuilders, c.OwnerQuestions, c.OwnerAnswers
	s.Approvals, s.Rejections, s.Escalations = c.Approvals, c.Rejections, c.Escalations
	s.MergeConflicts, s.Relaunches = c.MergeConflicts, c.Relaunches
	s.ToolCalls, s.ToolCallErrors = countCalls(j.calls, time.Time{}, farFuture)

	var waits []float64
	for _, r := range raw {
		e := r.ev
		switch {
		case e.Kind == kindOwnerAnswer && e.DurationMS > 0:
			waits = append(waits, float64(e.DurationMS)/1000)
		case e.Source == sourceNames[sourceUsage]:
			s.InputTokens += e.InputTokens
			s.OutputTokens += e.OutputTokens
		case e.Kind == "session.prompt":
			s.AgentTurns++
		}
	}
	s.MedianOwnerWaitSec = median(waits)
	s.ModelsByRole = modelsByRole(j.info)
	return s, nil
}

// secondsOf rounds a duration to milliseconds, in seconds.
func secondsOf(d time.Duration) float64 {
	return float64(d.Round(time.Millisecond)) / float64(time.Second)
}

func median(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	sort.Float64s(xs)
	n := len(xs)
	if n%2 == 1 {
		return xs[n/2]
	}
	return (xs[n/2-1] + xs[n/2]) / 2
}

// modelsByRole lists the models each role's sessions ran, as "manager=m1;worker=m2,m3".
func modelsByRole(info map[string]*sessionInfo) string {
	by := map[string]map[string]bool{}
	for _, in := range info {
		if in.role == "" || in.model == "" {
			continue
		}
		if by[in.role] == nil {
			by[in.role] = map[string]bool{}
		}
		by[in.role][in.model] = true
	}
	roles := make([]string, 0, len(by))
	for r := range by {
		roles = append(roles, r)
	}
	rank := map[string]int{roleManager: 0, roleWorker: 1, roleReviewer: 2}
	sort.Slice(roles, func(a, b int) bool {
		ra, oka := rank[roles[a]]
		rb, okb := rank[roles[b]]
		switch {
		case oka && okb:
			return ra < rb
		case oka != okb:
			return oka
		}
		return roles[a] < roles[b]
	})
	parts := make([]string, 0, len(roles))
	for _, r := range roles {
		models := make([]string, 0, len(by[r]))
		for m := range by[r] {
			models = append(models, m)
		}
		sort.Strings(models)
		parts = append(parts, fmt.Sprintf("%s=%s", r, strings.Join(models, ",")))
	}
	return strings.Join(parts, ";")
}
