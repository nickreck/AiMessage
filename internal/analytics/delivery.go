package analytics

import (
	"encoding/csv"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/store"
)

// Ledger kinds the delivery report reads beyond the stage timeline's.
const (
	kindPlanRevised   = "plan_revised"
	kindStalled       = "stalled"
	kindOwnerAnswer   = "owner_answer"
	kindPieceEscalate = "piece_escalated"
	kindMergeConflict = "merge_conflict"
)

// Health of a request (and of a project, the worst of its requests).
const (
	HealthOnTrack = "on_track"
	HealthAtRisk  = "at_risk"
	HealthBlocked = "blocked"
)

// In-flight stages.
const (
	flightPlanning         = "planning"
	flightAwaitingApproval = "awaiting_approval"
	flightBuilding         = "building"
	flightChecking         = "checking"
	flightWaitingOnAnswer  = "waiting_on_you"
)

var flightLabels = map[string]string{
	flightPlanning: "Planning", flightAwaitingApproval: "Waiting for your approval", flightBuilding: "Building",
	flightChecking: "Checking", flightWaitingOnAnswer: "Waiting on your answer",
}

// minHistory is how many delivered requests it takes to say when something will land.
const minHistory = 3

// DeliveryInFlight is one open request.
type DeliveryInFlight struct {
	ID                string   `json:"id"`
	Title             string   `json:"title"`
	Project           string   `json:"project"`
	Type              string   `json:"type"`
	TypeLabel         string   `json:"type_label"`
	Stage             string   `json:"stage"`
	StageLabel        string   `json:"stage_label"`
	AgeSec            int      `json:"age_sec"`
	TasksTotal        int      `json:"tasks_total"`
	TasksDone         int      `json:"tasks_done"`
	ExpectedFinishP50 *string  `json:"expected_finish_p50"`
	ExpectedFinishP85 *string  `json:"expected_finish_p85"`
	Health            string   `json:"health"`
	HealthReasons     []string `json:"health_reasons"`
}

// WaitingItem is one approval or question waiting for the owner.
type WaitingItem struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Project string `json:"project"`
	Kind    string `json:"kind"` // approval or question
	Since   string `json:"since"`
	WaitSec int    `json:"wait_sec"`
}

// WaitingOnYou is everything waiting for the owner right now.
type WaitingOnYou struct {
	Count     int           `json:"count"`
	OldestSec int           `json:"oldest_sec"`
	Items     []WaitingItem `json:"items"`
}

// DeliveryProject is one project's open and delivered work.
type DeliveryProject struct {
	Key               string `json:"key"`
	Label             string `json:"label"`
	Active            int    `json:"active"`
	Blocked           int    `json:"blocked"`
	AtRisk            int    `json:"at_risk"`
	WaitingOnYou      int    `json:"waiting_on_you"`
	DeliveredInWindow int    `json:"delivered_in_window"`
	AvgCycleSec       int    `json:"avg_cycle_sec"`
	Health            string `json:"health"`
}

// DeliveryNow is the state of the work as of now (not tied to the window).
type DeliveryNow struct {
	InFlight     []DeliveryInFlight `json:"in_flight"`
	WaitingOnYou WaitingOnYou       `json:"waiting_on_you"`
	Projects     []DeliveryProject  `json:"projects"`
}

// DeliveryHeadline is the window's flow numbers, each with the window before.
type DeliveryHeadline struct {
	Started                  Metric `json:"started"`
	Finished                 Metric `json:"finished"`
	ThroughputPerWeek        Metric `json:"throughput_per_week"`
	CycleTimeP50Sec          Metric `json:"cycle_time_p50_sec"`
	CycleTimeP85Sec          Metric `json:"cycle_time_p85_sec"`
	AvgApprovalResponseSec   Metric `json:"avg_approval_response_sec"`
	AvgAnswerResponseSec     Metric `json:"avg_answer_response_sec"`
	PlanChangesAfterApproval Metric `json:"plan_changes_after_approval"`
	FirstTryPct              Metric `json:"first_try_pct"`
	DeliveredNotMerged       Metric `json:"delivered_not_merged"`
}

// FlowWeek is requests started and finished in one week.
type FlowWeek struct {
	WeekStart string `json:"week_start"`
	Started   int    `json:"started"`
	Finished  int    `json:"finished"`
}

// WIPDay is how many requests were in each stage at the end of a day.
type WIPDay struct {
	Day          string `json:"day"`
	Planning     int    `json:"planning"`
	WaitingOnYou int    `json:"waiting_on_you"`
	Building     int    `json:"building"`
	Checking     int    `json:"checking"`
}

// DeliveryFlow is the weekly and daily flow charts.
type DeliveryFlow struct {
	Weekly   []FlowWeek `json:"weekly"`
	WIPDaily []WIPDay   `json:"wip_daily"`
}

// CycleType is the time to finish for one request type.
type CycleType struct {
	Key       string `json:"key"`
	Label     string `json:"label"`
	Delivered int    `json:"delivered"`
	P50Sec    int    `json:"p50_sec"`
	P85Sec    int    `json:"p85_sec"`
}

// Bottleneck is where requests wait: one stage's share of the time to finish.
type Bottleneck struct {
	Key      string  `json:"key"`
	Label    string  `json:"label"`
	AvgSec   int     `json:"avg_sec"`
	SharePct float64 `json:"share_pct"`
}

// ScopeQuality is how much the plan moved and how clean the work was.
type ScopeQuality struct {
	AvgTasksPerRequest      float64 `json:"avg_tasks_per_request"`
	TasksAddedAfterApproval int     `json:"tasks_added_after_approval"`
	AvgReviewRoundsPerTask  float64 `json:"avg_review_rounds_per_task"`
	MergeConflicts          int     `json:"merge_conflicts"`
	FailedTasks             int     `json:"failed_tasks"`
	EscalatedTasks          int     `json:"escalated_tasks"`
	PlanRevisions           int     `json:"plan_revisions"`
}

// DeliveryReport is GET /v1/analytics/delivery.
type DeliveryReport struct {
	Period         string           `json:"period"`
	From           string           `json:"from"`
	To             string           `json:"to"`
	PreviousFrom   string           `json:"previous_from"`
	PreviousTo     string           `json:"previous_to"`
	Now            DeliveryNow      `json:"now"`
	Headline       DeliveryHeadline `json:"headline"`
	Flow           DeliveryFlow     `json:"flow"`
	CycleByType    []CycleType      `json:"cycle_by_type"`
	Bottlenecks    []Bottleneck     `json:"bottlenecks"`
	BlockedTaskSec int              `json:"blocked_task_sec"`
	Scope          ScopeQuality     `json:"scope_quality"`
	Notes          []string         `json:"notes"`
}

// percentile is the nearest-rank percentile (p in 0..1) of vals; 0 for none.
func percentile(vals []float64, p float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	s := append([]float64(nil), vals...)
	sort.Float64s(s)
	rank := int(math.Ceil(p*float64(len(s)))) - 1
	if rank < 0 {
		rank = 0
	}
	if rank >= len(s) {
		rank = len(s) - 1
	}
	return s[rank]
}

func durSecs(ds []time.Duration) []float64 {
	out := make([]float64, len(ds))
	for i, d := range ds {
		out[i] = d.Seconds()
	}
	return out
}

// pickHistory returns the lead times to forecast from: those of the same type when there are
// enough, else those of all types, else nothing.
func pickHistory(same, all []time.Duration) ([]time.Duration, bool) {
	if len(same) >= minHistory {
		return same, true
	}
	if len(all) >= minHistory {
		return all, true
	}
	return nil, false
}

// Forecast is when a request is likely and at the latest expected to land.
type Forecast struct {
	P50, P85 *string
	// P85Dur is the typical longest lead time (zero when there was too little history).
	P85Dur time.Duration
}

// LeadTimeQuantiles is the median and the 85th percentile lead time of the history a forecast
// learns from (see pickHistory), and how many lead times that history holds. ok is false, with
// everything zero, when neither list has enough delivered requests.
func LeadTimeQuantiles(same, all []time.Duration) (p50, p85 time.Duration, n int, ok bool) {
	h, ok := pickHistory(same, all)
	if !ok {
		return 0, 0, 0, false
	}
	secs := durSecs(h)
	return time.Duration(percentile(secs, 0.5) * float64(time.Second)), time.Duration(percentile(secs, 0.85) * float64(time.Second)), len(h), true
}

// expectedFinish is now plus what is left of the p50 and p85 lead time of similar delivered
// requests after the request's age, never earlier than now. Dates are local YYYY-MM-DD; both are
// nil with fewer than three delivered requests to learn from.
func expectedFinish(now time.Time, age time.Duration, same, all []time.Duration) Forecast {
	p50, p85, _, ok := LeadTimeQuantiles(same, all)
	if !ok {
		return Forecast{}
	}
	at := func(lead time.Duration) *string {
		left := lead - age
		if left < 0 {
			left = 0
		}
		d := now.Add(left).Format("2006-01-02")
		return &d
	}
	return Forecast{P50: at(p50), P85: at(p85), P85Dur: p85}
}

// healthIn is what decides a request's health.
type healthIn struct {
	BlockedTasks, FailedTasks int
	BlockingQuestion          bool
	// Wait is how long the oldest approval or question has waited on the owner (0 for none).
	Wait          time.Duration
	StalledRecent bool
	Age, P85      time.Duration // P85 is 0 when unknown
	Spend         float64
	EstHigh       float64 // 0 when there is no estimate
}

// requestHealth is blocked (a blocked or failed task, or a question about one), at risk (waiting
// on you more than a day, stalled in the last day, older than most similar requests took, or
// spend above its estimate) or on track, with the reasons in plain words.
func requestHealth(in healthIn) (string, []string) {
	reasons := []string{}
	blocked := false
	if in.BlockedTasks > 0 {
		blocked = true
		reasons = append(reasons, plural(in.BlockedTasks, "task is", "tasks are")+" blocked")
	}
	if in.FailedTasks > 0 {
		blocked = true
		reasons = append(reasons, plural(in.FailedTasks, "task has", "tasks have")+" failed")
	}
	if in.BlockingQuestion && in.BlockedTasks == 0 && in.FailedTasks == 0 {
		blocked = true
		reasons = append(reasons, "Work is stuck until you decide what to do")
	}
	risk := false
	if in.Wait > 24*time.Hour {
		risk = true
		reasons = append(reasons, "Waiting on you for "+humanAge(in.Wait))
	}
	if in.StalledRecent {
		risk = true
		reasons = append(reasons, "Work stalled in the last day")
	}
	if in.P85 > 0 && in.Age > in.P85 {
		risk = true
		reasons = append(reasons, "Taking longer than most similar requests ("+humanAge(in.Age)+" so far)")
	}
	if in.EstHigh > 0 && in.Spend > in.EstHigh {
		risk = true
		reasons = append(reasons, "Spend is above the estimate")
	}
	switch {
	case blocked:
		return HealthBlocked, reasons
	case risk:
		return HealthAtRisk, reasons
	}
	return HealthOnTrack, reasons
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func humanAge(d time.Duration) string {
	if d >= 48*time.Hour {
		return fmt.Sprintf("%d days", int(d.Hours()/24))
	}
	if d >= time.Hour {
		return fmt.Sprintf("%d hours", int(d.Hours()))
	}
	return fmt.Sprintf("%d minutes", int(d.Minutes()))
}

func worseHealth(a, b string) string {
	rank := map[string]int{HealthOnTrack: 0, HealthAtRisk: 1, HealthBlocked: 2}
	if rank[b] > rank[a] {
		return b
	}
	return a
}

// openItem is an approval or question waiting for the owner.
type openItem struct {
	kind     string // approval or question
	dataKind string
	since    time.Time
}

// openItems are the approval requests not yet approved and the owner questions not yet answered.
func openItems(entries []store.WorkEntry) []openItem {
	approved := map[int64]bool{}
	for _, e := range entries {
		if e.Kind == kindApproval && e.ReplyTo != 0 {
			approved[e.ReplyTo] = true
		}
	}
	var out []openItem
	for _, e := range entries {
		dk, _ := e.Data["kind"].(string)
		switch {
		case e.Kind == kindOwnerQuestion && e.ResolvedAt == nil:
			out = append(out, openItem{"question", dk, e.At})
		case e.Kind == kindApprovalRequest && e.ResolvedAt == nil && !approved[e.ID]:
			out = append(out, openItem{"approval", dk, e.At})
		}
	}
	return out
}

// blockingQuestionKinds are owner questions that mean work cannot go on without a decision.
var blockingQuestionKinds = map[string]bool{"piece_blocked": true, "piece_failed": true, "merge_conflict": true, "pr_failed": true}

// stageNow is the stage of the request at moment t, from the stage timeline.
func stageNow(entries []store.WorkEntry, t time.Time) string {
	s := StageTimeline(entries, t.Add(-time.Second), t)
	switch {
	case s.WaitingOnYou > 0:
		return flightWaitingOnAnswer
	case s.AwaitingApproval > 0:
		return flightAwaitingApproval
	case s.Checking > 0:
		return flightChecking
	case s.Building > 0:
		return flightBuilding
	}
	return flightPlanning
}

// wipBucket maps a stage to the work-in-progress chart's four.
func wipBucket(stage string) string {
	switch stage {
	case flightAwaitingApproval, flightWaitingOnAnswer:
		return "waiting_on_you"
	}
	return stage
}

// wipDaily counts the requests in each stage at the end of each day of [from, to), up to now.
func wipDaily(facts []*reqFact, from, to, now time.Time) []WIPDay {
	out := []WIPDay{}
	for d := from; d.Before(to) && d.Before(now); d = d.AddDate(0, 0, 1) {
		t := d.AddDate(0, 0, 1)
		if t.After(now) {
			t = now
		}
		day := WIPDay{Day: d.Format("2006-01-02")}
		for _, f := range facts {
			if !f.created.Before(t) || (f.state != StateInProgress && !f.end.After(t)) {
				continue
			}
			switch wipBucket(stageNow(f.entries, t)) {
			case flightPlanning:
				day.Planning++
			case "waiting_on_you":
				day.WaitingOnYou++
			case flightBuilding:
				day.Building++
			case flightChecking:
				day.Checking++
			}
		}
		out = append(out, day)
	}
	return out
}

// firstApprovedVersion is the plan version of the owner's first approval of a plan, 0 if none.
func (f *reqFact) firstApprovedVersion() int {
	for _, e := range f.entries {
		if e.Kind != kindApproval {
			continue
		}
		if k, _ := e.Data["kind"].(string); k != "" && k != "handoff" {
			continue
		}
		if v, ok := e.Data["version"].(float64); ok && v > 0 {
			return int(v)
		}
	}
	return 0
}

// firstApprovalAt is when the plan was first approved (zero if never).
func (f *reqFact) firstApprovalAt() time.Time {
	for _, e := range f.entries {
		if e.Kind != kindApproval {
			continue
		}
		if k, _ := e.Data["kind"].(string); k != "" && k != "handoff" {
			continue
		}
		return e.At
	}
	return time.Time{}
}

// planChangedAfterApproval is whether the plan was revised after it was first approved.
func (f *reqFact) planChangedAfterApproval() bool {
	at := f.firstApprovalAt()
	if at.IsZero() {
		return false
	}
	for _, e := range f.entries {
		if e.Kind == kindPlanRevised && e.At.After(at) {
			return true
		}
	}
	return false
}

// responseTimes are how long the owner took to approve plans and answer questions asked in
// [from, to).
func (f *reqFact) responseTimes(from, to time.Time) (approvals, answers []time.Duration) {
	approvedAt, answeredAt := map[int64]time.Time{}, map[int64]time.Time{}
	for _, e := range f.entries {
		switch {
		case e.Kind == kindApproval && e.ReplyTo != 0:
			approvedAt[e.ReplyTo] = e.At
		case e.Kind == kindOwnerAnswer && e.ReplyTo != 0:
			answeredAt[e.ReplyTo] = e.At
		}
	}
	for _, e := range f.entries {
		if e.At.Before(from) || !e.At.Before(to) {
			continue
		}
		switch e.Kind {
		case kindApprovalRequest:
			if at, ok := approvedAt[e.ID]; ok && at.After(e.At) {
				approvals = append(approvals, at.Sub(e.At))
			}
		case kindOwnerQuestion:
			if at, ok := answeredAt[e.ID]; ok && at.After(e.At) {
				answers = append(answers, at.Sub(e.At))
			}
		}
	}
	return approvals, answers
}

// blockedTaskTime is how long tasks sat blocked (an open piece_blocked question) inside [from, to).
func (f *reqFact) blockedTaskTime(from, to time.Time) time.Duration {
	var total time.Duration
	for _, e := range f.entries {
		if dk, _ := e.Data["kind"].(string); e.Kind != kindOwnerQuestion || dk != "piece_blocked" {
			continue
		}
		end := f.end
		if e.ResolvedAt != nil {
			end = *e.ResolvedAt
		}
		lo, hi := maxTime(e.At, from), minTime(end, to)
		if hi.After(lo) {
			total += hi.Sub(lo)
		}
	}
	return total
}

func avgDur(ds []time.Duration) float64 {
	if len(ds) == 0 {
		return 0
	}
	var t time.Duration
	for _, d := range ds {
		t += d
	}
	return math.Round(t.Seconds() / float64(len(ds)))
}

// deliveryWin is the flow numbers of one window.
type deliveryWin struct {
	started, finished  int
	leads              []time.Duration
	approvals, answers []time.Duration
	planChanges        int
	firstTryPct        float64
	weeks              float64
}

func deliveryWindow(facts []*reqFact, from, to, now time.Time) deliveryWin {
	var w deliveryWin
	for _, f := range facts {
		if !f.created.Before(from) && f.created.Before(to) {
			w.started++
		}
		if f.state == StateDelivered && !f.deliveredAt.Before(from) && f.deliveredAt.Before(to) {
			w.finished++
			w.leads = append(w.leads, f.leadTime())
		}
		a, q := f.responseTimes(from, to)
		w.approvals = append(w.approvals, a...)
		w.answers = append(w.answers, q...)
		if f.inWindow(from, to) && f.planChangedAfterApproval() {
			w.planChanges++
		}
	}
	v := compute(facts, from, to)
	w.firstTryPct = pct(v.firstTry, v.piecesAcc)
	w.weeks = math.Max(minTime(to, now).Sub(from).Hours()/168, 1)
	return w
}

// Delivery builds the project manager's report for a period at now.
func Delivery(st *store.Store, cfg config.Config, period string, page int, now time.Time) (DeliveryReport, error) {
	from, to, err := BusinessRange(period, page, now)
	if err != nil {
		return DeliveryReport{}, err
	}
	if period == "" {
		period = "month"
	}
	pfrom, pto, _ := BusinessRange(period, page+1, now)
	facts, err := loadFacts(st, cfg, now)
	if err != nil {
		return DeliveryReport{}, err
	}
	return buildDelivery(facts, period, from, to, pfrom, pto, now), nil
}

func buildDelivery(facts []*reqFact, period string, from, to, pfrom, pto, now time.Time) DeliveryReport {
	day := "2006-01-02"
	rep := DeliveryReport{Period: period, From: from.Format(day), To: to.AddDate(0, 0, -1).Format(day),
		PreviousFrom: pfrom.Format(day), PreviousTo: pto.AddDate(0, 0, -1).Format(day),
		Flow: DeliveryFlow{Weekly: []FlowWeek{}, WIPDaily: []WIPDay{}}}
	rep.Now = deliveryNow(facts, from, to, now)

	cur, prev := deliveryWindow(facts, from, to, now), deliveryWindow(facts, pfrom, pto, now)
	m := func(c, p float64) Metric { return Metric{Value: c, Previous: p} }
	p50 := func(w deliveryWin) float64 { return math.Round(percentile(durSecs(w.leads), 0.5)) }
	p85 := func(w deliveryWin) float64 { return math.Round(percentile(durSecs(w.leads), 0.85)) }
	perWeek := func(w deliveryWin) float64 { return round(float64(w.finished)/w.weeks, 1) }
	cv, pv := compute(facts, from, to), compute(facts, pfrom, pto)
	rep.Headline = DeliveryHeadline{
		Started:                  m(float64(cur.started), float64(prev.started)),
		Finished:                 m(float64(cur.finished), float64(prev.finished)),
		ThroughputPerWeek:        m(perWeek(cur), perWeek(prev)),
		CycleTimeP50Sec:          m(p50(cur), p50(prev)),
		CycleTimeP85Sec:          m(p85(cur), p85(prev)),
		AvgApprovalResponseSec:   m(avgDur(cur.approvals), avgDur(prev.approvals)),
		AvgAnswerResponseSec:     m(avgDur(cur.answers), avgDur(prev.answers)),
		PlanChangesAfterApproval: m(float64(cur.planChanges), float64(prev.planChanges)),
		FirstTryPct:              m(cur.firstTryPct, prev.firstTryPct),
		DeliveredNotMerged:       m(float64(cv.prs-cv.prMerge), float64(pv.prs-pv.prMerge)),
	}

	for _, ws := range weekStarts(from, to, now) {
		lo, hi := maxTime(ws, from), minTime(ws.AddDate(0, 0, 7), to)
		wk := FlowWeek{WeekStart: ws.Format(day)}
		for _, f := range facts {
			if !f.created.Before(lo) && f.created.Before(hi) {
				wk.Started++
			}
			if f.state == StateDelivered && !f.deliveredAt.Before(lo) && f.deliveredAt.Before(hi) {
				wk.Finished++
			}
		}
		rep.Flow.Weekly = append(rep.Flow.Weekly, wk)
	}
	rep.Flow.WIPDaily = wipDaily(facts, from, to, now)
	rep.CycleByType, rep.Bottlenecks = cycleAndBottlenecks(facts, from, to)

	var blocked time.Duration
	scope := scopeAcc{}
	for _, f := range facts {
		if f.inWindow(from, to) {
			blocked += f.blockedTaskTime(from, minTime(to, now))
			scope.request(f)
		}
		scope.events(f, from, to)
	}
	rep.BlockedTaskSec = int(math.Round(blocked.Seconds()))
	rep.Scope = scope.result()
	rep.Notes = deliveryNotes(facts, from, to)
	return rep
}

func deliveryNow(facts []*reqFact, from, to, now time.Time) DeliveryNow {
	out := DeliveryNow{InFlight: []DeliveryInFlight{}, WaitingOnYou: WaitingOnYou{Items: []WaitingItem{}}, Projects: []DeliveryProject{}}
	byType, all := map[string][]time.Duration{}, []time.Duration{}
	for _, f := range facts {
		if f.state == StateDelivered {
			byType[f.typ] = append(byType[f.typ], f.leadTime())
			all = append(all, f.leadTime())
		}
	}
	projects := map[string]*DeliveryProject{}
	proj := func(f *reqFact) *DeliveryProject {
		p := projects[f.w.Repo]
		if p == nil {
			p = &DeliveryProject{Key: f.w.Repo, Label: f.project, Health: HealthOnTrack}
			projects[f.w.Repo] = p
		}
		return p
	}
	cycle := map[string][]time.Duration{}
	for _, f := range facts {
		if f.state == StateDelivered && !f.deliveredAt.Before(from) && f.deliveredAt.Before(to) {
			proj(f).DeliveredInWindow++
			cycle[f.w.Repo] = append(cycle[f.w.Repo], f.leadTime())
		}
		if f.state != StateInProgress {
			continue
		}
		age := now.Sub(f.created)
		var wait time.Duration
		waiting, blockingQ := false, false
		for _, it := range openItems(f.entries) {
			waiting = true
			if d := now.Sub(it.since); d > wait {
				wait = d
			}
			if it.kind == "question" && blockingQuestionKinds[it.dataKind] {
				blockingQ = true
			}
			out.WaitingOnYou.Items = append(out.WaitingOnYou.Items, WaitingItem{ID: f.w.ID, Title: f.w.Title, Project: f.project,
				Kind: it.kind, Since: it.since.UTC().Format(time.RFC3339), WaitSec: int(now.Sub(it.since).Seconds())})
		}
		var blockedT, failedT, done int
		for _, pc := range f.pieces {
			switch pc.Status {
			case store.PieceStatusBlocked:
				blockedT++
			case store.PieceStatusFailed:
				failedT++
			case store.PieceStatusMerged, store.PieceStatusSkipped:
				done++
			}
		}
		stalled := false
		for _, e := range f.entries {
			if e.Kind == kindStalled && !e.At.After(now) && now.Sub(e.At) <= 24*time.Hour {
				stalled = true
			}
		}
		fc := expectedFinish(now, age, byType[f.typ], all)
		hi := healthIn{BlockedTasks: blockedT, FailedTasks: failedT, BlockingQuestion: blockingQ, Wait: wait, StalledRecent: stalled,
			Age: age, P85: fc.P85Dur}
		if f.hasEst {
			hi.Spend, hi.EstHigh = sumStages(f.spend(time.Unix(0, 0), now0)), f.estHigh
		}
		health, reasons := requestHealth(hi)
		stage := stageNow(f.entries, now)
		out.InFlight = append(out.InFlight, DeliveryInFlight{ID: f.w.ID, Title: f.w.Title, Project: f.project, Type: f.typ,
			TypeLabel: store.WorkTypeLabel(f.typ), Stage: stage, StageLabel: flightLabels[stage], AgeSec: int(age.Seconds()),
			TasksTotal: len(f.pieces), TasksDone: done, ExpectedFinishP50: fc.P50, ExpectedFinishP85: fc.P85, Health: health, HealthReasons: reasons})
		p := proj(f)
		p.Active++
		p.Health = worseHealth(p.Health, health)
		switch health {
		case HealthBlocked:
			p.Blocked++
		case HealthAtRisk:
			p.AtRisk++
		}
		if waiting {
			p.WaitingOnYou++
		}
	}
	sort.SliceStable(out.InFlight, func(i, j int) bool {
		a, b := out.InFlight[i], out.InFlight[j]
		if a.Project != b.Project {
			return a.Project < b.Project
		}
		return a.AgeSec > b.AgeSec
	})
	sort.SliceStable(out.WaitingOnYou.Items, func(i, j int) bool { return out.WaitingOnYou.Items[i].WaitSec > out.WaitingOnYou.Items[j].WaitSec })
	out.WaitingOnYou.Count = len(out.WaitingOnYou.Items)
	if out.WaitingOnYou.Count > 0 {
		out.WaitingOnYou.OldestSec = out.WaitingOnYou.Items[0].WaitSec
	}
	for k, p := range projects {
		p.AvgCycleSec = int(avgDur(cycle[k]))
		out.Projects = append(out.Projects, *p)
	}
	sort.Slice(out.Projects, func(i, j int) bool { return out.Projects[i].Label < out.Projects[j].Label })
	return out
}

// cycleAndBottlenecks are the time to finish by type and where that time went, for the requests
// delivered in the window.
func cycleAndBottlenecks(facts []*reqFact, from, to time.Time) ([]CycleType, []Bottleneck) {
	byType := map[string][]time.Duration{}
	var total Stages
	n := 0
	for _, f := range facts {
		if f.state != StateDelivered || f.deliveredAt.Before(from) || !f.deliveredAt.Before(to) {
			continue
		}
		byType[f.typ] = append(byType[f.typ], f.leadTime())
		if f.hasStageLog {
			total = total.Add(f.stages(time.Unix(0, 0), now0))
			n++
		}
	}
	types := []CycleType{}
	for _, k := range append(append([]string{}, store.WorkTypeKeys...), "") {
		l := byType[k]
		if len(l) == 0 {
			continue
		}
		s := durSecs(l)
		types = append(types, CycleType{Key: k, Label: store.WorkTypeLabel(k), Delivered: len(l),
			P50Sec: int(math.Round(percentile(s, 0.5))), P85Sec: int(math.Round(percentile(s, 0.85)))})
	}
	bots := []Bottleneck{}
	if n > 0 && total.Total() > 0 {
		for _, b := range []struct {
			key, label string
			d          time.Duration
		}{
			{"planning", "Planning", total.Planning},
			{"awaiting_approval", "Waiting for your approval", total.AwaitingApproval},
			{"building", "Building", total.Building},
			{"checking", "Checking", total.Checking},
			{"waiting_on_you", "Waiting on your answers", total.WaitingOnYou},
		} {
			bots = append(bots, Bottleneck{Key: b.key, Label: b.label, AvgSec: int(math.Round((b.d / time.Duration(n)).Seconds())),
				SharePct: round(100*float64(b.d)/float64(total.Total()), 1)})
		}
	}
	return types, bots
}

// scopeAcc accumulates the scope and quality numbers.
type scopeAcc struct {
	withTasks, tasks, reviews, added int
	conflicts, revisions             int
	failed, escalated                map[string]bool
}

// request adds a request that was in the window.
func (a *scopeAcc) request(f *reqFact) {
	n := 0
	for _, p := range f.pieces {
		if p.Status != store.PieceStatusSkipped {
			n++
		}
	}
	if n > 0 {
		a.withTasks++
		a.tasks += n
	}
	if len(f.approvedPieces) > 0 {
		seen := map[string]bool{}
		for _, p := range f.approvedPieces {
			seen[p.ID] = true
		}
		for _, p := range f.pieces {
			if !seen[p.ID] {
				a.added++
			}
		}
	}
	for _, e := range f.entries {
		if integ, _ := e.Data["integration"].(bool); e.Kind == kindReview && !integ {
			a.reviews++
		}
	}
}

// events adds the ledger events of a request that happened in [from, to).
func (a *scopeAcc) events(f *reqFact, from, to time.Time) {
	for _, e := range f.entries {
		if e.At.Before(from) || !e.At.Before(to) {
			continue
		}
		piece, _ := e.Data["piece"].(string)
		switch e.Kind {
		case kindMergeConflict:
			a.conflicts++
		case kindPlanRevised:
			if v, _ := e.Data["version"].(float64); v > 1 {
				a.revisions++
			}
		case kindPieceFailed:
			if a.failed == nil {
				a.failed = map[string]bool{}
			}
			a.failed[f.w.ID+"/"+piece] = true
		case kindPieceEscalate:
			if a.escalated == nil {
				a.escalated = map[string]bool{}
			}
			a.escalated[f.w.ID+"/"+piece] = true
		}
	}
}

func (a *scopeAcc) result() ScopeQuality {
	return ScopeQuality{AvgTasksPerRequest: round(ratioF(float64(a.tasks), float64(a.withTasks)), 1), TasksAddedAfterApproval: a.added,
		AvgReviewRoundsPerTask: round(ratioF(float64(a.reviews), float64(a.tasks)), 1), MergeConflicts: a.conflicts,
		FailedTasks: len(a.failed), EscalatedTasks: len(a.escalated), PlanRevisions: a.revisions}
}

func deliveryNotes(facts []*reqFact, from, to time.Time) []string {
	out := []string{"Expected finish dates come from how long similar delivered requests took; they need at least 3 delivered requests to learn from."}
	for _, f := range facts {
		if f.inWindow(from, to) && !f.hasStageLog {
			out = append(out, "Where requests wait is only known for requests run since the request log recorded it.")
			break
		}
	}
	return out
}

// DeliveryCSVHeader is the column order of the in-flight CSV.
var DeliveryCSVHeader = []string{"id", "title", "project", "type_label", "stage", "age_sec", "tasks_total", "tasks_done",
	"expected_finish_p50", "expected_finish_p85", "health", "health_reasons"}

// InFlightCSV renders the open requests as CSV text.
func (r DeliveryReport) InFlightCSV() string {
	rows := [][]string{DeliveryCSVHeader}
	deref := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	for _, q := range r.Now.InFlight {
		rows = append(rows, []string{q.ID, q.Title, q.Project, q.TypeLabel, q.StageLabel, fmt.Sprint(q.AgeSec), fmt.Sprint(q.TasksTotal),
			fmt.Sprint(q.TasksDone), deref(q.ExpectedFinishP50), deref(q.ExpectedFinishP85), q.Health, strings.Join(q.HealthReasons, "; ")})
	}
	return csvText(rows)
}

// csvText writes rows as CSV.
func csvText(rows [][]string) string {
	var b strings.Builder
	w := csv.NewWriter(&b)
	_ = w.WriteAll(rows)
	return b.String()
}
