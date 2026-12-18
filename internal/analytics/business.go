package analytics

import (
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/nickreck/aimessage/internal/config"
	"github.com/nickreck/aimessage/internal/store"
)

// Metric is a number for the window and the same number for the window before it.
type Metric struct {
	Value    float64 `json:"value"`
	Previous float64 `json:"previous"`
}

// BusinessHeadline is the top row of the business report.
type BusinessHeadline struct {
	Delivered            Metric `json:"delivered"`
	Cancelled            Metric `json:"cancelled"`
	InProgress           Metric `json:"in_progress"`
	SpendUSD             Metric `json:"spend_usd"`
	CostPerDeliveredUSD  Metric `json:"cost_per_delivered_usd"`
	AvgLeadTimeSec       Metric `json:"avg_lead_time_sec"`
	OwnerSec             Metric `json:"owner_sec"`
	AgentSec             Metric `json:"agent_sec"`
	AgentHoursPerOwnerHr Metric `json:"agent_hours_per_owner_hour"`
	WaitingOnYouSec      Metric `json:"waiting_on_you_sec"`
}

// BusinessBudget is this calendar month's spend against the budget.
type BusinessBudget struct {
	MonthSpendUSD      float64  `json:"month_spend_usd"`
	MonthProjectionUSD float64  `json:"month_projection_usd"`
	MonthBudgetUSD     *float64 `json:"month_budget_usd"`
}

// SpendGroup is spend (and how many requests) for one project or type.
type SpendGroup struct {
	Key      string  `json:"key"`
	Label    string  `json:"label"`
	SpendUSD float64 `json:"spend_usd"`
	Requests int     `json:"requests"`
}

// StageSpend is spend in one stage of the work.
type StageSpend struct {
	Key      string  `json:"key"`
	Label    string  `json:"label"`
	SpendUSD float64 `json:"spend_usd"`
}

// BusinessRework is how much of the spend was redoing work.
type BusinessRework struct {
	SpendUSD float64 `json:"spend_usd"`
	SharePct float64 `json:"share_pct"`
}

// StageSeconds is the average time a request of a type spent in each stage.
type StageSeconds struct {
	PlanningSec         int `json:"planning_sec"`
	AwaitingApprovalSec int `json:"awaiting_approval_sec"`
	BuildingSec         int `json:"building_sec"`
	CheckingSec         int `json:"checking_sec"`
	WaitingOnYouSec     int `json:"waiting_on_you_sec"`
}

// TypeTime is lead time and its stages for one request type.
type TypeTime struct {
	Key            string       `json:"key"`
	Label          string       `json:"label"`
	Requests       int          `json:"requests"`
	AvgLeadTimeSec int          `json:"avg_lead_time_sec"`
	Stages         StageSeconds `json:"stages"`
}

// WeekStat is one week of the window.
type WeekStat struct {
	WeekStart      string  `json:"week_start"`
	Delivered      int     `json:"delivered"`
	SpendUSD       float64 `json:"spend_usd"`
	AvgLeadTimeSec int     `json:"avg_lead_time_sec"`
}

// Predictability is how well estimates and first attempts held.
type Predictability struct {
	Estimated int     `json:"estimated"`
	Within    int     `json:"within"`
	Over      int     `json:"over"`
	Under     int     `json:"under"`
	FirstTry  float64 `json:"first_try_pct"`
	MergedPct float64 `json:"merged_pct"`
}

// BusinessRequest is one row of the request list (and the CSV).
type BusinessRequest struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Project     string   `json:"project"`
	Type        string   `json:"type"`
	TypeLabel   string   `json:"type_label"`
	TypeSource  string   `json:"type_source"`
	State       string   `json:"state"`
	StartedAt   string   `json:"started_at"`
	DeliveredAt *string  `json:"delivered_at"`
	LeadTimeSec int      `json:"lead_time_sec"`
	OwnerSec    int      `json:"owner_sec"`
	AgentSec    int      `json:"agent_sec"`
	SpendUSD    float64  `json:"spend_usd"`
	EstLowUSD   *float64 `json:"est_low_usd"`
	EstHighUSD  *float64 `json:"est_high_usd"`
	PRURL       string   `json:"pr_url"`
	PRNumber    int      `json:"pr_number"`
	PRMerged    bool     `json:"pr_merged"`
}

// BusinessReport is GET /v1/analytics/business.
type BusinessReport struct {
	Period       string            `json:"period"`
	From         string            `json:"from"`
	To           string            `json:"to"`
	PreviousFrom string            `json:"previous_from"`
	PreviousTo   string            `json:"previous_to"`
	Headline     BusinessHeadline  `json:"headline"`
	Budget       BusinessBudget    `json:"budget"`
	ByProject    []SpendGroup      `json:"spend_by_project"`
	ByType       []SpendGroup      `json:"spend_by_type"`
	ByStage      []StageSpend      `json:"spend_by_stage"`
	Rework       BusinessRework    `json:"rework"`
	TimeByType   []TypeTime        `json:"time_by_type"`
	Weekly       []WeekStat        `json:"weekly"`
	Predict      Predictability    `json:"predictability"`
	Requests     []BusinessRequest `json:"requests"`
	Notes        []string          `json:"notes"`
}

// BusinessRange is the window of a period (month, quarter or year, in the local time of now); page
// 0 is the current one, 1 the one before. to is exclusive.
func BusinessRange(period string, page int, now time.Time) (time.Time, time.Time, error) {
	if page < 0 {
		page = 0
	}
	loc := now.Location()
	switch period {
	case "", "month":
		start := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc).AddDate(0, -page, 0)
		return start, start.AddDate(0, 1, 0), nil
	case "quarter":
		q := time.Month((int(now.Month())-1)/3*3 + 1)
		start := time.Date(now.Year(), q, 1, 0, 0, 0, 0, loc).AddDate(0, -3*page, 0)
		return start, start.AddDate(0, 3, 0), nil
	case "year":
		start := time.Date(now.Year()-page, 1, 1, 0, 0, 0, 0, loc)
		return start, start.AddDate(1, 0, 0), nil
	}
	return time.Time{}, time.Time{}, fmt.Errorf("period must be month, quarter or year, not %q", period)
}

// winVals are the numbers of one window.
type winVals struct {
	delivered, cancelled, inProgress int
	spend                            float64
	stageSpend                       map[string]float64
	projSpend, typeSpend             map[string]float64
	projReqs, typeReqs               map[string]int
	deliveredSpend                   float64
	leadSum                          time.Duration
	ownerSec, agentSec               int
	waiting                          time.Duration
	// Delivered-request details.
	pred         Predictability
	firstTry     int
	piecesAcc    int
	prs, prMerge int
}

func compute(facts []*reqFact, from, to time.Time) winVals {
	v := winVals{stageSpend: map[string]float64{}, projSpend: map[string]float64{}, typeSpend: map[string]float64{},
		projReqs: map[string]int{}, typeReqs: map[string]int{}}
	for _, f := range facts {
		sp := f.spend(from, to)
		total := sumStages(sp)
		v.spend += total
		for k, x := range sp {
			v.stageSpend[k] += x
		}
		inWin := f.inWindow(from, to)
		if total > 0 || inWin {
			v.projSpend[f.w.Repo] += total
			v.typeSpend[f.typ] += total
		}
		if inWin {
			v.projReqs[f.w.Repo]++
			v.typeReqs[f.typ]++
			o, a := f.owner(from, to)
			v.ownerSec += o
			v.agentSec += a
			st := f.stages(from, to)
			v.waiting += st.WaitingOnYou + st.AwaitingApproval
			for _, p := range f.pieces {
				if p.Status == "merged" || p.Accepted {
					v.piecesAcc++
					if p.Rejections == 0 && p.Attempts <= 1 && p.Escalations == 0 {
						v.firstTry++
					}
				}
			}
		}
		// A request that was open at the end of the window.
		open := f.state == StateInProgress
		endedAt := f.deliveredAt
		if f.state == StateCancelled {
			endedAt = f.cancelledAt
		}
		if f.created.Before(to) && (open || !endedAt.Before(to)) {
			v.inProgress++
		}
		switch f.state {
		case StateCancelled:
			if !f.cancelledAt.Before(from) && f.cancelledAt.Before(to) {
				v.cancelled++
			}
		case StateDelivered:
			if !f.deliveredAt.Before(from) && f.deliveredAt.Before(to) {
				v.delivered++
				v.leadSum += f.leadTime()
				v.deliveredSpend += sumStages(f.spend(time.Unix(0, 0), now0))
				if f.prURL != "" {
					v.prs++
					if f.prMerged {
						v.prMerge++
					}
				}
				if f.hasEst {
					v.pred.Estimated++
					actual := sumStages(f.spend(time.Unix(0, 0), now0))
					switch {
					case actual > f.estHigh:
						v.pred.Over++
					case actual < f.estLow:
						v.pred.Under++
					default:
						v.pred.Within++
					}
				}
			}
		}
	}
	return v
}

// now0 is the far end of "all time" for per-request totals.
var now0 = time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)

func round(v float64, places int) float64 {
	p := math.Pow(10, float64(places))
	return math.Round(v*p) / p
}

func pct(a, b int) float64 {
	if b == 0 {
		return 0
	}
	return round(100*float64(a)/float64(b), 1)
}

func secs(d time.Duration) float64 { return math.Round(d.Seconds()) }

func ratioF(a, b float64) float64 {
	if b == 0 {
		return 0
	}
	return a / b
}

var stageLabels = []struct{ key, label string }{
	{stagePlanning, "Planning"}, {stageBuilding, "Building"}, {stageChecking, "Checking"}, {stageRework, "Redoing work"},
}

// Business builds the business report for a period at now.
func Business(st *store.Store, cfg config.Config, period string, page int, now time.Time) (BusinessReport, error) {
	from, to, err := BusinessRange(period, page, now)
	if err != nil {
		return BusinessReport{}, err
	}
	if period == "" {
		period = "month"
	}
	pfrom, pto, _ := BusinessRange(period, page+1, now)
	facts, err := loadFacts(st, cfg, now)
	if err != nil {
		return BusinessReport{}, err
	}
	cur, prev := compute(facts, from, to), compute(facts, pfrom, pto)
	day := "2006-01-02"
	rep := BusinessReport{Period: period, From: from.Format(day), To: to.AddDate(0, 0, -1).Format(day),
		PreviousFrom: pfrom.Format(day), PreviousTo: pto.AddDate(0, 0, -1).Format(day),
		ByProject: []SpendGroup{}, ByType: []SpendGroup{}, ByStage: []StageSpend{}, TimeByType: []TypeTime{}, Weekly: []WeekStat{},
		Requests: []BusinessRequest{}, Notes: []string{}}

	m := func(c, p float64) Metric { return Metric{Value: c, Previous: p} }
	perDelivered := func(v winVals) float64 { return round(ratioF(v.deliveredSpend, float64(v.delivered)), 2) }
	avgLead := func(v winVals) float64 { return math.Round(ratioF(v.leadSum.Seconds(), float64(v.delivered))) }
	ratioHrs := func(v winVals) float64 {
		return round(ratioF(float64(v.agentSec), float64(v.ownerSec)), 1)
	}
	rep.Headline = BusinessHeadline{
		Delivered:            m(float64(cur.delivered), float64(prev.delivered)),
		Cancelled:            m(float64(cur.cancelled), float64(prev.cancelled)),
		InProgress:           m(float64(cur.inProgress), float64(prev.inProgress)),
		SpendUSD:             m(round(cur.spend, 2), round(prev.spend, 2)),
		CostPerDeliveredUSD:  m(perDelivered(cur), perDelivered(prev)),
		AvgLeadTimeSec:       m(avgLead(cur), avgLead(prev)),
		OwnerSec:             m(float64(cur.ownerSec), float64(prev.ownerSec)),
		AgentSec:             m(float64(cur.agentSec), float64(prev.agentSec)),
		AgentHoursPerOwnerHr: m(ratioHrs(cur), ratioHrs(prev)),
		WaitingOnYouSec:      m(secs(cur.waiting), secs(prev.waiting)),
	}

	rep.Budget = budget(facts, cfg, now)

	// Spend by project and type.
	for k, v := range cur.projSpend {
		if v > 0 || cur.projReqs[k] > 0 {
			rep.ByProject = append(rep.ByProject, SpendGroup{Key: k, Label: projectLabel(facts, k), SpendUSD: round(v, 2), Requests: cur.projReqs[k]})
		}
	}
	for k, v := range cur.typeSpend {
		if v > 0 || cur.typeReqs[k] > 0 {
			rep.ByType = append(rep.ByType, SpendGroup{Key: k, Label: store.WorkTypeLabel(k), SpendUSD: round(v, 2), Requests: cur.typeReqs[k]})
		}
	}
	for _, g := range [][]SpendGroup{rep.ByProject, rep.ByType} {
		sort.Slice(g, func(i, j int) bool {
			if g[i].SpendUSD != g[j].SpendUSD {
				return g[i].SpendUSD > g[j].SpendUSD
			}
			return g[i].Label < g[j].Label
		})
	}

	// Spend by stage; rework comes out of building and checking, so the four add up to the total.
	for _, s := range stageLabels {
		rep.ByStage = append(rep.ByStage, StageSpend{Key: s.key, Label: s.label, SpendUSD: round(cur.stageSpend[s.key], 2)})
	}
	rep.Rework = BusinessRework{SpendUSD: round(cur.stageSpend[stageRework], 2), SharePct: round(100*ratioF(cur.stageSpend[stageRework], cur.spend), 1)}

	rep.TimeByType = timeByType(facts, from, to)
	rep.Weekly = weekly(facts, from, to, now)

	rep.Predict = cur.pred
	rep.Predict.FirstTry = pct(cur.firstTry, cur.piecesAcc)
	rep.Predict.MergedPct = pct(cur.prMerge, cur.prs)

	for _, f := range facts {
		if f.inWindow(from, to) {
			rep.Requests = append(rep.Requests, f.row())
		}
	}
	sort.SliceStable(rep.Requests, func(i, j int) bool { return rep.Requests[i].StartedAt > rep.Requests[j].StartedAt })

	rep.Notes = notes(facts, from, to)
	return rep, nil
}

func projectLabel(facts []*reqFact, repo string) string {
	for _, f := range facts {
		if f.w.Repo == repo {
			return f.project
		}
	}
	return repo
}

// row is the request's line in the list: totals over its whole life.
func (f *reqFact) row() BusinessRequest {
	o, a := f.owner(time.Unix(0, 0), now0)
	r := BusinessRequest{ID: f.w.ID, Title: f.w.Title, Project: f.project, Type: f.typ, TypeLabel: store.WorkTypeLabel(f.typ), TypeSource: f.typeSource,
		State: f.state, StartedAt: f.created.UTC().Format(time.RFC3339), LeadTimeSec: int(math.Round(f.leadTime().Seconds())),
		OwnerSec: o, AgentSec: a, SpendUSD: round(sumStages(f.spend(time.Unix(0, 0), now0)), 2), PRURL: f.prURL, PRNumber: f.prNumber, PRMerged: f.prMerged}
	if f.state == StateDelivered {
		d := f.deliveredAt.UTC().Format(time.RFC3339)
		r.DeliveredAt = &d
	}
	if f.hasEst {
		lo, hi := round(f.estLow, 2), round(f.estHigh, 2)
		r.EstLowUSD, r.EstHighUSD = &lo, &hi
	}
	return r
}

// budget is this month's spend and where it is heading.
func budget(facts []*reqFact, cfg config.Config, now time.Time) BusinessBudget {
	start := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	end := start.AddDate(0, 1, 0)
	var spend float64
	for _, f := range facts {
		spend += sumStages(f.spend(start, end))
	}
	elapsed := math.Max(now.Sub(start).Hours()/24, 1)
	days := end.Sub(start).Hours() / 24
	b := BusinessBudget{MonthSpendUSD: round(spend, 2), MonthProjectionUSD: round(spend/elapsed*days, 2)}
	if now.Sub(start) >= end.Sub(start) {
		b.MonthProjectionUSD = b.MonthSpendUSD
	}
	var total float64
	for _, v := range cfg.MonthlyBudget {
		total += v
	}
	if total > 0 {
		b.MonthBudgetUSD = &total
	}
	return b
}

// timeByType averages lead time and the stages of the requests delivered in the window, by type.
func timeByType(facts []*reqFact, from, to time.Time) []TypeTime {
	type acc struct {
		n      int
		lead   time.Duration
		stages Stages
	}
	byType := map[string]*acc{}
	for _, f := range facts {
		if f.state != StateDelivered || f.deliveredAt.Before(from) || !f.deliveredAt.Before(to) {
			continue
		}
		a := byType[f.typ]
		if a == nil {
			a = &acc{}
			byType[f.typ] = a
		}
		a.n++
		a.lead += f.leadTime()
		a.stages = a.stages.Add(f.stages(time.Unix(0, 0), now0))
	}
	out := []TypeTime{}
	for _, k := range append(append([]string{}, store.WorkTypeKeys...), "") {
		a := byType[k]
		if a == nil {
			continue
		}
		n := time.Duration(a.n)
		sec := func(d time.Duration) int { return int(math.Round((d / n).Seconds())) }
		out = append(out, TypeTime{Key: k, Label: store.WorkTypeLabel(k), Requests: a.n, AvgLeadTimeSec: sec(a.lead),
			Stages: StageSeconds{PlanningSec: sec(a.stages.Planning), AwaitingApprovalSec: sec(a.stages.AwaitingApproval),
				BuildingSec: sec(a.stages.Building), CheckingSec: sec(a.stages.Checking), WaitingOnYouSec: sec(a.stages.WaitingOnYou)}})
	}
	return out
}

// weekly is delivered requests, spend and lead time per calendar week (Monday start) of the window.
func weekly(facts []*reqFact, from, to, now time.Time) []WeekStat {
	out := []WeekStat{}
	for _, ws := range weekStarts(from, to, now) {
		we := ws.AddDate(0, 0, 7)
		lo, hi := maxTime(ws, from), minTime(we, to)
		st := WeekStat{WeekStart: ws.Format("2006-01-02")}
		var lead time.Duration
		for _, f := range facts {
			st.SpendUSD += sumStages(f.spend(lo, hi))
			if f.state == StateDelivered && !f.deliveredAt.Before(lo) && f.deliveredAt.Before(hi) {
				st.Delivered++
				lead += f.leadTime()
			}
		}
		st.SpendUSD = round(st.SpendUSD, 2)
		if st.Delivered > 0 {
			st.AvgLeadTimeSec = int(math.Round(lead.Seconds() / float64(st.Delivered)))
		}
		out = append(out, st)
	}
	return out
}

// weekStarts are the Mondays of the calendar weeks that touch [from, to) and have begun by now.
func weekStarts(from, to, now time.Time) []time.Time {
	wd := int(from.Weekday())
	if wd == 0 {
		wd = 7
	}
	start := time.Date(from.Year(), from.Month(), from.Day()-(wd-1), 0, 0, 0, 0, from.Location())
	var out []time.Time
	for ws := start; ws.Before(to) && !ws.After(now); ws = ws.AddDate(0, 0, 7) {
		out = append(out, ws)
	}
	return out
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// notes are the caveats a reader needs next to the numbers.
func notes(facts []*reqFact, from, to time.Time) []string {
	out := []string{}
	var noLog, guessed, unpriced int
	for _, f := range facts {
		if !f.inWindow(from, to) {
			continue
		}
		if !f.hasStageLog {
			noLog++
		}
		if f.typeSource == store.TypeSourceGuessed {
			guessed++
		}
		if f.unpriced {
			unpriced++
		}
	}
	if noLog > 0 {
		out = append(out, "Time by stage is only known for requests run since the request log recorded it.")
	}
	if guessed > 0 {
		out = append(out, fmt.Sprintf("%d request(s) ended without a type from the planner; their type is a guess from the kind of work done.", guessed))
	}
	if unpriced > 0 {
		out = append(out, fmt.Sprintf("%d request(s) used models with no known price; their spend is a lower bound.", unpriced))
	}
	return out
}
