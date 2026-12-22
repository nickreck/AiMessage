package analytics

import (
	"math"
	"sort"
	"time"

	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/store"
)

// The quality report: the bugs found in delivered commissions, how fast and at what cost they were
// fixed, how well triage guessed, where bugs come from, and how pull requests went from done to
// merged. A rate, median or 90th percentile with nothing to measure is absent (null), never 0.

// QualityReport is GET /v1/analytics/quality.
type QualityReport struct {
	Period     string             `json:"period"`
	From       string             `json:"from"`
	To         string             `json:"to"`
	Counts     QualityCounts      `json:"counts"`
	Times      QualityTimes       `json:"times"`
	Cost       QualityCost        `json:"cost"`
	Triage     QualityTriage      `json:"triage"`
	Breakdowns []QualityBreakdown `json:"breakdowns"`
	// ByCategory sets the kinds of bug side by side (deployment bugs apart from user-facing ones), in
	// the store's order with the bugs of no kind last; only kinds with bugs found in the window.
	ByCategory []QualityCategory `json:"by_category"`
	Weekly     []QualityWeek     `json:"weekly"`
	// TopCommissions are the commissions with the most bugs found in the window, most first (at most 10).
	TopCommissions []QualityCommission `json:"top_commissions"`
	PRFlow         QualityPRFlow       `json:"pr_flow"`
	Notes          []string            `json:"notes"`
}

// QualityCounts counts the bugs found in the window by where they are now, and sets them against the
// commissions merged in the window.
type QualityCounts struct {
	// Found is the bugs found in the window; Fixed, Fixing, AwaitingDeploy (fix merged, not deployed
	// yet), Open, WontFix and Duplicate split them by their status now.
	Found          int `json:"found"`
	Fixed          int `json:"fixed"`
	Fixing         int `json:"fixing"`
	AwaitingDeploy int `json:"awaiting_deploy"`
	Open           int `json:"open"`
	WontFix        int `json:"wont_fix"`
	Duplicate      int `json:"duplicate"`
	// FixedInWindow is the bugs fixed in the window, whenever they were found.
	FixedInWindow int `json:"fixed_in_window"`
	// FixRatePct is Fixed over Found: a bug waiting for its fix to deploy is not fixed yet.
	FixRatePct *float64 `json:"fix_rate_pct"`
	// Reopens is how many times the bugs found were reopened; ReopenedBugs how many were, at least
	// once, and ReopenRatePct that over Found.
	Reopens       int      `json:"reopens"`
	ReopenedBugs  int      `json:"reopened_bugs"`
	ReopenRatePct *float64 `json:"reopen_rate_pct"`
	// MergedCommissions is the commissions whose pull request was merged in the window, and
	// CommissionsWithBugs those of them with at least one bug (found at any time, duplicates not
	// counted). EscapeRatePct is the second over the first.
	MergedCommissions   int      `json:"merged_commissions"`
	CommissionsWithBugs int      `json:"commissions_with_bugs"`
	EscapeRatePct       *float64 `json:"escape_rate_pct"`
	// BugsInMerged is the bugs (found at any time, duplicates not counted) of the commissions merged
	// in the window, and BugsPerMergedCommission that over MergedCommissions.
	BugsInMerged            int      `json:"bugs_in_merged"`
	BugsPerMergedCommission *float64 `json:"bugs_per_merged_commission"`
	// ChangedLines is the lines the merged commissions whose size is known changed, and
	// BugsPerThousandLines their bugs per thousand of those lines.
	ChangedLines         int      `json:"changed_lines"`
	BugsPerThousandLines *float64 `json:"bugs_per_thousand_lines"`
}

// Spread is the median and 90th percentile of durations, in seconds; absent with nothing to measure.
type Spread struct {
	Count     int      `json:"count"`
	MedianSec *float64 `json:"median_sec"`
	P90Sec    *float64 `json:"p90_sec"`
}

// QualityTimes are how long the bugs found in the window took.
type QualityTimes struct {
	// MergeToFound is from the feature's merge to the bug being found (bugs of merged features).
	MergeToFound Spread `json:"merge_to_found"`
	// FoundToFixStarted is from found to the first fix starting.
	FoundToFixStarted Spread `json:"found_to_fix_started"`
	// FoundToFixed is from found to fixed (bugs fixed now).
	FoundToFixed Spread `json:"found_to_fixed"`
	// MergeToDeployed is from a deployment bug's fix merging to it deploying (bugs deployed).
	MergeToDeployed Spread `json:"merge_to_deployed"`
	// InStatus is the time a bug spent waiting (open), being fixed (fixing) and waiting for its fix to
	// deploy (awaiting_deploy), over every time it was. Only these: fixed, wont_fix and duplicate are
	// ends, whose time only grows until a reopen.
	InStatus []StatusTime `json:"in_status"`
}

// StatusTime is the time bugs spent in one status.
type StatusTime struct {
	Status string `json:"status"`
	Label  string `json:"label"`
	Spread
}

// QualityCost is what fixing the bugs found in the window cost, every attempt included.
type QualityCost struct {
	TotalUSD float64 `json:"total_usd"`
	// BugsWithFix is how many bugs had a fix started; MedianUSD is the median cost of their fixes.
	BugsWithFix int      `json:"bugs_with_fix"`
	MedianUSD   *float64 `json:"median_usd"`
	// FeatureCostUSD is what the features those bugs were found in cost (each feature once), and
	// FixSharePct the fixes' cost as a share of it.
	FeatureCostUSD float64  `json:"feature_cost_usd"`
	FixSharePct    *float64 `json:"fix_share_pct"`
}

// QualityTriage is how the cheap model's suggestions compared with what the owner chose.
type QualityTriage struct {
	// Triaged got a suggestion; Failed got none.
	Triaged int `json:"triaged"`
	Failed  int `json:"failed"`
	// KindCompared is the bugs with a suggested and a chosen way to fix them; KindAgreed those where
	// they were the same.
	KindCompared     int      `json:"kind_compared"`
	KindAgreed       int      `json:"kind_agreed"`
	KindAgreementPct *float64 `json:"kind_agreement_pct"`
	// SeverityCompared is the bugs with a suggested severity; SeverityAgreed those whose severity is
	// still the suggested one.
	SeverityCompared     int      `json:"severity_compared"`
	SeverityAgreed       int      `json:"severity_agreed"`
	SeverityAgreementPct *float64 `json:"severity_agreement_pct"`
	// CategoryCompared and ImpactCompared are the bugs with a suggested kind of bug and impact;
	// CategoryAgreed and ImpactAgreed those whose value is still the suggested one.
	CategoryCompared     int      `json:"category_compared"`
	CategoryAgreed       int      `json:"category_agreed"`
	CategoryAgreementPct *float64 `json:"category_agreement_pct"`
	ImpactCompared       int      `json:"impact_compared"`
	ImpactAgreed         int      `json:"impact_agreed"`
	ImpactAgreementPct   *float64 `json:"impact_agreement_pct"`
}

// QualityBreakdown is the bugs found in the window grouped by one dimension.
type QualityBreakdown struct {
	Key    string         `json:"key"`
	Label  string         `json:"label"`
	Groups []QualityGroup `json:"groups"`
}

// QualityGroup is one value of a breakdown: its bugs, how many are fixed, and their fixes' cost.
type QualityGroup struct {
	Value      string  `json:"value"`
	Bugs       int     `json:"bugs"`
	Fixed      int     `json:"fixed"`
	FixCostUSD float64 `json:"fix_cost_usd"`
}

// QualityCategory is one kind of bug's bugs found in the window: Open counts those still to fix (open,
// being fixed or waiting for a deploy), FoundToFixed the time its fixed bugs took, and Severities
// splits its bugs by severity like a breakdown, most bugs first.
type QualityCategory struct {
	// Category is the store's value, empty for bugs of no kind; Label says it in words.
	Category     string         `json:"category"`
	Label        string         `json:"label"`
	Found        int            `json:"found"`
	Fixed        int            `json:"fixed"`
	Open         int            `json:"open"`
	FoundToFixed Spread         `json:"found_to_fixed"`
	Severities   []QualityGroup `json:"severities"`
}

// QualityWeek is the bugs found and fixed in one calendar week (Monday start) of the window.
type QualityWeek struct {
	WeekStart string `json:"week_start"`
	Found     int    `json:"found"`
	Fixed     int    `json:"fixed"`
}

// QualityCommission is one commission's bugs found in the window.
type QualityCommission struct {
	WorkID     string  `json:"work_id"`
	Title      string  `json:"title"`
	Project    string  `json:"project"`
	Bugs       int     `json:"bugs"`
	Open       int     `json:"open"`
	FixCostUSD float64 `json:"fix_cost_usd"`
}

// QualityPRFlow is how pull requests went from done to merged, from what happened in the window.
type QualityPRFlow struct {
	// DoneToDraftReady is from the master's done to the draft first being ready for the owner.
	DoneToDraftReady Spread `json:"done_to_draft_ready"`
	// CIFailures counts failed CI results; CommissionsWithCI the commissions with any CI result, and
	// CIFailuresPerCommission the first over the second.
	CIFailures              int      `json:"ci_failures"`
	CommissionsWithCI       int      `json:"commissions_with_ci"`
	CIFailuresPerCommission *float64 `json:"ci_failures_per_commission"`
	// AutoMend and ManualMend are the Mend runs Guild started because CI failed and those the owner
	// started.
	AutoMend   MendStat `json:"auto_mend"`
	ManualMend MendStat `json:"manual_mend"`
	// DraftReadyToReady is from the draft being ready to the owner marking it ready for review.
	DraftReadyToReady Spread `json:"draft_ready_to_ready"`
	// ReadyToMerged is from ready for review to merged.
	ReadyToMerged Spread `json:"ready_to_merged"`
	// MergeWait is from the owner asking to merge to the merge.
	MergeWait Spread `json:"merge_wait"`
	// Merged and NotMerged count pull requests merged and closed without merging; NotMergedPct is
	// NotMerged over both.
	Merged       int      `json:"merged"`
	NotMerged    int      `json:"not_merged"`
	NotMergedPct *float64 `json:"not_merged_pct"`
}

// MendStat counts Mend runs and their success: Judged runs were followed by a CI result on a newer
// commit, and Succeeded ones by a passing one.
type MendStat struct {
	Runs       int      `json:"runs"`
	Judged     int      `json:"judged"`
	Succeeded  int      `json:"succeeded"`
	SuccessPct *float64 `json:"success_pct"`
}

// Quality builds the quality report for a period at now (the windows of the business report).
func Quality(st *store.Store, cfg config.Config, period string, page int, now time.Time) (QualityReport, error) {
	from, to, err := BusinessRange(period, page, now)
	if err != nil {
		return QualityReport{}, err
	}
	if period == "" {
		period = "month"
	}
	d, err := loadQuality(st, cfg, now)
	if err != nil {
		return QualityReport{}, err
	}
	return d.report(period, from, to, now), nil
}

// report is the quality report of the window [from, to).
func (d qualityData) report(period string, from, to, now time.Time) QualityReport {
	day := "2006-01-02"
	rep := QualityReport{Period: period, From: from.Format(day), To: to.AddDate(0, 0, -1).Format(day), Weekly: []QualityWeek{}}
	var found []*bugFact
	for _, bf := range d.bugs {
		if inSpan(bf.b.FoundAt, from, to) {
			found = append(found, bf)
		}
		if bf.b.FixedAt != nil && inSpan(*bf.b.FixedAt, from, to) {
			rep.Counts.FixedInWindow++
		}
	}
	d.counts(&rep.Counts, found, from, to)
	rep.Times = bugTimes(found, now)
	rep.Cost = d.cost(found)
	rep.Triage = triage(found)
	rep.Breakdowns = breakdowns(found)
	rep.ByCategory = byCategory(found)
	for _, ws := range weekStarts(from, to, now) {
		lo, hi := maxTime(ws, from), minTime(ws.AddDate(0, 0, 7), to)
		w := QualityWeek{WeekStart: ws.Format(day)}
		for _, bf := range d.bugs {
			if inSpan(bf.b.FoundAt, lo, hi) {
				w.Found++
			}
			if bf.b.FixedAt != nil && inSpan(*bf.b.FixedAt, lo, hi) {
				w.Fixed++
			}
		}
		rep.Weekly = append(rep.Weekly, w)
	}
	rep.TopCommissions = d.topCommissions(found)
	rep.PRFlow = prFlow(d.facts, from, to)
	rep.Notes = []string{
		"Bugs are counted in the window they were found in; their status is the one they have now.",
		"Escape rate and bugs per commission set the commissions merged in the window against all their bugs, found at any time.",
		"Fix cost counts every fix that was started, also the ones abandoned.",
		"Deployment bugs count as fixed when their fix deployed, not when it merged.",
	}
	return rep
}

func (d qualityData) counts(c *QualityCounts, found []*bugFact, from, to time.Time) {
	c.Found = len(found)
	for _, bf := range found {
		switch bf.b.Status {
		case store.BugFixed:
			c.Fixed++
		case store.BugFixing:
			c.Fixing++
		case store.BugAwaitingDeploy:
			c.AwaitingDeploy++
		case store.BugOpen:
			c.Open++
		case store.BugWontFix:
			c.WontFix++
		case store.BugDuplicate:
			c.Duplicate++
		}
		c.Reopens += bf.b.ReopenCount
		if bf.b.ReopenCount > 0 {
			c.ReopenedBugs++
		}
	}
	c.FixRatePct = pctOf(c.Fixed, c.Found)
	c.ReopenRatePct = pctOf(c.ReopenedBugs, c.Found)
	bugsOf := map[string]int{} // distinct bugs: a duplicate is the bug it duplicates
	for _, bf := range d.bugs {
		if bf.b.Status != store.BugDuplicate && bf.b.WorkID != "" {
			bugsOf[bf.b.WorkID]++
		}
	}
	bugsInSized := 0
	for _, f := range d.facts {
		at, ok := mergedAt(f.entries)
		if !ok || !inSpan(at, from, to) {
			continue
		}
		n := bugsOf[f.w.ID]
		c.MergedCommissions++
		c.BugsInMerged += n
		if n > 0 {
			c.CommissionsWithBugs++
		}
		if lines, ok := d.lines[f.w.ID]; ok && lines > 0 {
			c.ChangedLines += lines
			bugsInSized += n
		}
	}
	c.EscapeRatePct = pctOf(c.CommissionsWithBugs, c.MergedCommissions)
	c.BugsPerMergedCommission = ratioOf(float64(c.BugsInMerged), float64(c.MergedCommissions), 2)
	c.BugsPerThousandLines = ratioOf(float64(bugsInSized), float64(c.ChangedLines)/1000, 2)
}

// bugTimes are the durations of the bugs found; time in a status runs to now for a bug still in it.
func bugTimes(found []*bugFact, now time.Time) QualityTimes {
	var toFound, toStart, toFixed, toDeployed []time.Duration
	inStatus := map[string][]time.Duration{}
	for _, bf := range found {
		b := bf.b
		if b.FeatureMergedAt != nil && !b.FoundAt.Before(*b.FeatureMergedAt) {
			toFound = append(toFound, b.FoundAt.Sub(*b.FeatureMergedAt))
		}
		if b.FixingAt != nil {
			toStart = append(toStart, b.FixingAt.Sub(b.FoundAt))
		}
		if b.Status == store.BugFixed && b.FixedAt != nil {
			toFixed = append(toFixed, b.FixedAt.Sub(b.FoundAt))
		}
		if wait, ok := deployWait(b); ok {
			toDeployed = append(toDeployed, wait)
		}
		for status, dur := range statusTimes(bf.events, now) {
			inStatus[status] = append(inStatus[status], dur)
		}
	}
	t := QualityTimes{MergeToFound: spreadOf(toFound), FoundToFixStarted: spreadOf(toStart), FoundToFixed: spreadOf(toFixed), MergeToDeployed: spreadOf(toDeployed)}
	for _, s := range []struct{ status, label string }{{store.BugOpen, "Waiting for a fix"}, {store.BugFixing, "Being fixed"}, {store.BugAwaitingDeploy, "Waiting for a deploy"}} {
		t.InStatus = append(t.InStatus, StatusTime{Status: s.status, Label: s.label, Spread: spreadOf(inStatus[s.status])})
	}
	return t
}

// statusTimes is the total time a bug spent in each status, from its events (oldest first): each
// event's status lasts until the next event that changes it, the last one until now.
func statusTimes(events []store.BugEvent, now time.Time) map[string]time.Duration {
	out := map[string]time.Duration{}
	status, since := "", time.Time{}
	for _, e := range events {
		if e.ToStatus == status {
			continue
		}
		if status != "" {
			out[status] += e.At.Sub(since)
		}
		status, since = e.ToStatus, e.At
	}
	if status != "" && now.After(since) {
		out[status] += now.Sub(since)
	}
	return out
}

func (d qualityData) cost(found []*bugFact) QualityCost {
	var c QualityCost
	var costs []float64
	features := map[string]bool{}
	for _, bf := range found {
		if !bf.hasFix {
			continue
		}
		c.BugsWithFix++
		c.TotalUSD += bf.fixCost
		costs = append(costs, bf.fixCost)
		if bf.b.WorkID != "" && !features[bf.b.WorkID] && bf.b.FeatureCostMicros != nil {
			features[bf.b.WorkID] = true
			c.FeatureCostUSD += float64(*bf.b.FeatureCostMicros) / 1e6
		}
	}
	if len(costs) > 0 {
		m := round(median(costs), 2)
		c.MedianUSD = &m
	}
	if c.FeatureCostUSD > 0 {
		c.FixSharePct = ratioOf(100*c.TotalUSD, c.FeatureCostUSD, 1)
	}
	c.TotalUSD, c.FeatureCostUSD = round(c.TotalUSD, 2), round(c.FeatureCostUSD, 2)
	return c
}

func triage(found []*bugFact) QualityTriage {
	var t QualityTriage
	for _, bf := range found {
		b := bf.b
		switch {
		case b.TriageFailed:
			t.Failed++
		case b.TriageKind != "":
			t.Triaged++
		}
		if b.TriageKind != "" && b.FixKind != "" {
			t.KindCompared++
			if b.TriageKind == b.FixKind {
				t.KindAgreed++
			}
		}
		compareSuggestion(b.SuggestedSeverity, b.Severity, &t.SeverityCompared, &t.SeverityAgreed)
		compareSuggestion(b.SuggestedCategory, b.Category, &t.CategoryCompared, &t.CategoryAgreed)
		compareSuggestion(b.SuggestedImpact, b.Impact, &t.ImpactCompared, &t.ImpactAgreed)
	}
	t.KindAgreementPct = pctOf(t.KindAgreed, t.KindCompared)
	t.SeverityAgreementPct = pctOf(t.SeverityAgreed, t.SeverityCompared)
	t.CategoryAgreementPct = pctOf(t.CategoryAgreed, t.CategoryCompared)
	t.ImpactAgreementPct = pctOf(t.ImpactAgreed, t.ImpactCompared)
	return t
}

// compareSuggestion counts a bug triage suggested a value for, and whether the value is still it.
func compareSuggestion(suggested, value string, compared, agreed *int) {
	if suggested == "" {
		return
	}
	*compared++
	if value == suggested {
		*agreed++
	}
}

// byCategory sets the bugs found side by side by kind of bug.
func byCategory(found []*bugFact) []QualityCategory {
	bugsOf := map[string][]*bugFact{}
	for _, bf := range found {
		bugsOf[bf.b.Category] = append(bugsOf[bf.b.Category], bf)
	}
	out := []QualityCategory{}
	for _, c := range append(append([]string{}, store.Categories...), "") {
		bugs := bugsOf[c]
		if len(bugs) == 0 {
			continue
		}
		row := QualityCategory{Category: c, Label: orLabel(categoryLabels[c], labelNotSet), Found: len(bugs), Severities: groupsOf(bugs, "severity")}
		var toFixed []time.Duration
		for _, bf := range bugs {
			switch b := bf.b; {
			case b.Status == store.BugFixed:
				row.Fixed++
				if b.FixedAt != nil {
					toFixed = append(toFixed, b.FixedAt.Sub(b.FoundAt))
				}
			case stillToFix(b.Status):
				row.Open++
			}
		}
		row.FoundToFixed = spreadOf(toFixed)
		out = append(out, row)
	}
	return out
}

// breakdowns group the bugs found by every bug dimension.
func breakdowns(found []*bugFact) []QualityBreakdown {
	out := make([]QualityBreakdown, 0, len(bugDims))
	for _, dim := range bugDims {
		out = append(out, QualityBreakdown{Key: dim.Key, Label: dim.Label, Groups: groupsOf(found, dim.Key)})
	}
	return out
}

// groupsOf groups bugs by their values of one bug dimension, most bugs first.
func groupsOf(bugs []*bugFact, key string) []QualityGroup {
	groups := map[string]*QualityGroup{}
	for _, bf := range bugs {
		for _, v := range bf.dims[key] {
			g := groups[v]
			if g == nil {
				g = &QualityGroup{Value: v}
				groups[v] = g
			}
			g.Bugs++
			if bf.b.Status == store.BugFixed {
				g.Fixed++
			}
			g.FixCostUSD += bf.fixCost
		}
	}
	out := []QualityGroup{}
	for _, g := range groups {
		g.FixCostUSD = round(g.FixCostUSD, 2)
		out = append(out, *g)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Bugs != b.Bugs {
			return a.Bugs > b.Bugs
		}
		return a.Value < b.Value
	})
	return out
}

// maxTopCommissions caps the list of commissions with the most bugs.
const maxTopCommissions = 10

func (d qualityData) topCommissions(found []*bugFact) []QualityCommission {
	by := map[string]*QualityCommission{}
	for _, bf := range found {
		if bf.b.WorkID == "" {
			continue // found in an errand, or linked to nothing: no commission to list
		}
		c := by[bf.b.WorkID]
		if c == nil {
			c = &QualityCommission{WorkID: bf.b.WorkID, Project: bf.b.Repo}
			if f := bf.feature; f != nil {
				c.Title, c.Project = f.w.Title, f.project
			}
			by[bf.b.WorkID] = c
		}
		c.Bugs++
		if stillToFix(bf.b.Status) {
			c.Open++
		}
		c.FixCostUSD += bf.fixCost
	}
	out := []QualityCommission{}
	for _, c := range by {
		c.FixCostUSD = round(c.FixCostUSD, 2)
		out = append(out, *c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Bugs != out[j].Bugs {
			return out[i].Bugs > out[j].Bugs
		}
		return out[i].WorkID < out[j].WorkID
	})
	if len(out) > maxTopCommissions {
		out = out[:maxTopCommissions]
	}
	return out
}

// prFlow measures the pull request flow from the ledger entries of every request in the window.
func prFlow(facts []*reqFact, from, to time.Time) QualityPRFlow {
	var p QualityPRFlow
	var doneToReady, readyToReview, reviewToMerged, mergeWait []time.Duration
	for _, f := range facts {
		var doneAt, lastDraftReady, lastReady, lastInReview, lastMergeAsk time.Time
		ci := false
		for i, e := range f.entries {
			in := inSpan(e.At, from, to)
			switch e.Kind {
			case kindPhase:
				switch phase, _ := e.Data["to"].(string); phase {
				case phaseDone:
					if doneAt.IsZero() {
						doneAt = e.At
					}
				case phaseDraftReady:
					if lastDraftReady.IsZero() && !doneAt.IsZero() && in {
						doneToReady = append(doneToReady, e.At.Sub(doneAt))
					}
					lastDraftReady = e.At
				case phaseInReview:
					lastInReview = e.At
				}
			case kindCIFailed, kindCIPassed:
				if in {
					ci = true
					if e.Kind == kindCIFailed {
						p.CIFailures++
					}
				}
			case kindMendStarted:
				if in {
					judgeMend(&p, f.entries[i:])
				}
			case kindPRReady:
				if in && !lastDraftReady.IsZero() {
					readyToReview = append(readyToReview, e.At.Sub(lastDraftReady))
				}
				lastReady = e.At
			case kindMergeRequested:
				lastMergeAsk = e.At
			case kindPRMerged:
				if in {
					p.Merged++
					if ready := firstNonZero(lastReady, lastInReview); !ready.IsZero() {
						reviewToMerged = append(reviewToMerged, e.At.Sub(ready))
					}
					if !lastMergeAsk.IsZero() {
						mergeWait = append(mergeWait, e.At.Sub(lastMergeAsk))
					}
				}
			case kindPRClosed:
				if in {
					p.NotMerged++
				}
			}
		}
		if ci {
			p.CommissionsWithCI++
		}
	}
	p.DoneToDraftReady = spreadOf(doneToReady)
	p.DraftReadyToReady = spreadOf(readyToReview)
	p.ReadyToMerged = spreadOf(reviewToMerged)
	p.MergeWait = spreadOf(mergeWait)
	p.CIFailuresPerCommission = ratioOf(float64(p.CIFailures), float64(p.CommissionsWithCI), 2)
	p.NotMergedPct = pctOf(p.NotMerged, p.Merged+p.NotMerged)
	for _, m := range []*MendStat{&p.AutoMend, &p.ManualMend} {
		m.SuccessPct = pctOf(m.Succeeded, m.Judged)
	}
	return p
}

// judgeMend counts the Mend run that starts entries (its mend_started entry, then everything after
// it): it succeeded when the first CI result on a commit other than the one it started from passed.
func judgeMend(p *QualityPRFlow, entries []store.WorkEntry) {
	start := entries[0]
	stat := &p.ManualMend
	if auto, _ := start.Data["auto"].(bool); auto {
		stat = &p.AutoMend
	}
	stat.Runs++
	from, _ := start.Data["sha"].(string)
	for _, e := range entries[1:] {
		if e.Kind != kindCIFailed && e.Kind != kindCIPassed {
			continue
		}
		if sha, _ := e.Data["sha"].(string); sha == from {
			continue
		}
		stat.Judged++
		if e.Kind == kindCIPassed {
			stat.Succeeded++
		}
		return
	}
}

// spreadOf is the median and 90th (nearest-rank) percentile of ds.
func spreadOf(ds []time.Duration) Spread {
	sp := Spread{Count: len(ds)}
	if len(ds) == 0 {
		return sp
	}
	xs := make([]float64, len(ds))
	for i, d := range ds {
		xs[i] = d.Seconds()
	}
	med, p90 := math.Round(median(xs)), math.Round(percentile(xs, 0.9))
	sp.MedianSec, sp.P90Sec = &med, &p90
	return sp
}

// pctOf is a over b as a percentage (one decimal); absent when b is 0.
func pctOf(a, b int) *float64 {
	return ratioOf(100*float64(a), float64(b), 1)
}

// ratioOf is a over b rounded to places; absent when b is 0.
func ratioOf(a, b float64, places int) *float64 {
	if b == 0 {
		return nil
	}
	v := round(a/b, places)
	return &v
}
