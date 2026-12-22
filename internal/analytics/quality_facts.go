package analytics

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/store"
)

// Ledger kinds the quality report reads: the pull request flow the work package writes after done,
// and the size of a merged pull request the daemon notes. They are the work package's (and the
// daemon's) strings, repeated because neither is a dependency of analytics.
const (
	kindCIFailed       = "ci_failed"
	kindCIPassed       = "ci_passed"
	kindPRReady        = "pr_ready"
	kindMergeRequested = "merge_requested"
	kindMendStarted    = "mend_started"
	kindPRClosed       = "pr_closed"
	kindPRSize         = "pr_size"

	phaseDraftReady = "draft_ready"
	phaseInReview   = "in_review"
)

// The bug dimensions the quality report breaks bugs down by, and the explorer's bugs dataset groups
// them by, in the order they are shown.
var bugDims = []Dim{
	{"severity", "Severity", false},
	{"category", "Kind of bug", false},
	{"impact", "Who it hits", false},
	{"area", "Area", false},
	{"source", "Where it came from", false},
	{"project", "Project", false},
	{"type", "Request type", false},
	{"planner_model", "Planner model", false},
	{"builder_model", "Builder model", false},
	{"autonomy", "Autonomy level", false},
	{"plan_grade", "Plan grade", false},
	{"pieces", "Number of tasks", false},
	{"needed_mend", "Needed a Mend run", false},
	{"fix_kind", "Fixed as", false},
}

// Labels of dimension values a reader would otherwise see as blank.
const (
	labelNotSet     = "Not set"
	labelNotStarted = "Not started"
	// labelNoCommission is the commission of a bug found in an errand, or linked to nothing.
	labelNoCommission = "No commission"
)

// bugFact is everything the quality report knows about one bug.
type bugFact struct {
	b store.Bug
	// feature is the commission the bug was found in; nil when it is gone, or the bug has none (it was
	// found in an errand, or linked to nothing).
	feature *reqFact
	// dims are the bug's values of each bugDims key; a feature built by several models has several.
	dims map[string][]string
	// fixCost is what every fix the bug had cost (errand sessions and fix commissions), in dollars;
	// hasFix says a fix was ever started.
	fixCost float64
	hasFix  bool
	events  []store.BugEvent
}

// qualityData is what the quality report and the bugs dataset are built from.
type qualityData struct {
	bugs  []*bugFact
	facts []*reqFact
	// byWork indexes facts by work id.
	byWork map[string]*reqFact
	// lines is the changed lines of each merged commission whose size is known.
	lines map[string]int
}

// loadQuality reads every bug with its feature and fixes, and every request. now bounds open requests.
func loadQuality(st *store.Store, cfg config.Config, now time.Time) (qualityData, error) {
	facts, err := loadFacts(st, cfg, now)
	if err != nil {
		return qualityData{}, err
	}
	bugs, err := st.ListBugs(store.BugQuery{})
	if err != nil {
		return qualityData{}, err
	}
	events, err := st.BugEvents()
	if err != nil {
		return qualityData{}, err
	}
	sessions, err := st.AllSessions()
	if err != nil {
		return qualityData{}, err
	}
	usageRows, err := st.ListUsage("", time.Unix(0, 0))
	if err != nil {
		return qualityData{}, err
	}
	d := qualityData{facts: facts, byWork: map[string]*reqFact{}, lines: map[string]int{}}
	for _, f := range facts {
		d.byWork[f.w.ID] = f
	}
	sessByID := map[string]store.Session{}
	for _, s := range sessions {
		sessByID[s.ID] = s
	}
	sessionCost := map[string]float64{}
	for _, u := range usageRows {
		if micros, ok := storedCost(u); ok {
			sessionCost[u.SessionID] += float64(micros) / 1e6
		}
	}
	eventsOf := map[string][]store.BugEvent{}
	for _, e := range events {
		eventsOf[e.BugID] = append(eventsOf[e.BugID], e)
	}
	for _, b := range bugs {
		bf := &bugFact{b: b, feature: d.byWork[b.WorkID], events: eventsOf[b.ID]}
		bf.fixCost, bf.hasFix = fixCost(bf.events, sessionCost, d.byWork)
		bf.dims = bugDimValues(st, bf, sessByID)
		d.bugs = append(d.bugs, bf)
	}
	for _, f := range facts {
		if lines, ok := prSize(f.entries); ok {
			d.lines[f.w.ID] = lines
		}
	}
	for _, bf := range d.bugs { // a size copied onto a bug fills in for a commission merged before sizes were noted
		if n := bf.b.FeatureChangedLines; n != nil && *n > 0 && bf.b.WorkID != "" {
			if _, ok := d.lines[bf.b.WorkID]; !ok {
				d.lines[bf.b.WorkID] = *n
			}
		}
	}
	return d, nil
}

// fixCost sums what every fix a bug had cost: each fix_started event names an errand session or a fix
// commission, and an abandoned fix cost money too.
func fixCost(events []store.BugEvent, sessionCost map[string]float64, byWork map[string]*reqFact) (float64, bool) {
	var usd float64
	started := false
	for _, e := range events {
		if e.Kind != store.BugEventFixStarted {
			continue
		}
		started = true
		if sid, _ := e.Data["session_id"].(string); sid != "" {
			usd += sessionCost[sid]
		}
		if wid, _ := e.Data["work_id"].(string); wid != "" {
			if f := byWork[wid]; f != nil {
				usd += sumStages(f.spend(time.Unix(0, 0), now0))
			}
		}
	}
	return usd, started
}

// bugDimValues are a bug's values of every bugDims key.
func bugDimValues(st *store.Store, bf *bugFact, sessByID map[string]store.Session) map[string][]string {
	b := bf.b
	one := func(v string) []string { return []string{v} }
	m := map[string][]string{
		"severity": one(orLabel(severityLabel(b.Severity), labelNotSet)),
		"category": one(orLabel(categoryLabels[b.Category], labelNotSet)),
		"impact":   one(orLabel(impactLabels[b.Impact], labelNotSet)),
		"area":     one(orLabel(b.Area, labelNotSet)),
		"source":   one(sourceLabel(b.Source)),
		"project":  one(b.Repo),
		"fix_kind": one(fixKindLabel(b.FixKind)),
	}
	f := bf.feature
	if f == nil {
		for _, k := range []string{"type", "planner_model", "builder_model", "autonomy", "plan_grade", "pieces", "needed_mend"} {
			m[k] = one(labelNotSet)
		}
		return m
	}
	m["project"] = one(f.project)
	m["type"] = one(orLabel(store.WorkTypeLabel(f.typ), labelNotSet))
	m["planner_model"] = one(orLabel(sessByID[f.w.ManagerSession].Model, labelNotSet))
	m["builder_model"] = builderModels(f, sessByID)
	m["autonomy"] = one(fmt.Sprint(f.w.Autonomy))
	grade := labelNotSet
	if g, ok, err := st.LatestGraph(f.w.ID, 0); err == nil && ok && g.PlanGrade > 0 {
		grade = fmt.Sprint(g.PlanGrade)
	}
	m["plan_grade"] = one(grade)
	m["pieces"] = one(fmt.Sprint(len(f.pieces)))
	m["needed_mend"] = one(yesNo(hasKind(f.entries, kindMendStarted)))
	return m
}

// builderModels are the models that built the feature: its tasks' models, else its single builder's.
func builderModels(f *reqFact, sessByID map[string]store.Session) []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range f.pieces {
		if p.Model != "" && !seen[p.Model] {
			seen[p.Model] = true
			out = append(out, p.Model)
		}
	}
	if len(out) == 0 && sessByID[f.w.WorkerSession].Model != "" {
		out = append(out, sessByID[f.w.WorkerSession].Model)
	}
	if len(out) == 0 {
		return []string{labelNotSet}
	}
	sort.Strings(out)
	return out
}

func hasKind(entries []store.WorkEntry, kind string) bool {
	for _, e := range entries {
		if e.Kind == kind {
			return true
		}
	}
	return false
}

func orLabel(v, empty string) string {
	if v == "" {
		return empty
	}
	return v
}

func severityLabel(s string) string {
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// categoryLabels and impactLabels name the store's bug categories and impacts in plain words.
var (
	categoryLabels = map[string]string{
		store.CategoryUserFacing: "User-facing", store.CategoryDeployment: "Deployment", store.CategoryData: "Data",
		store.CategorySecurity: "Security", store.CategoryPerformance: "Performance", store.CategoryDeveloper: "Developer",
	}
	impactLabels = map[string]string{store.ImpactOne: "One person", store.ImpactSome: "Some people", store.ImpactEveryone: "Everyone"}
)

// stillToFix says a bug in status is not fixed yet and not given up on: open, being fixed or waiting
// for its fix to deploy.
func stillToFix(status string) bool {
	switch status {
	case store.BugOpen, store.BugFixing, store.BugAwaitingDeploy:
		return true
	}
	return false
}

// deployWait is how long a deployed bug's fix waited from merging to deploying.
func deployWait(b store.Bug) (time.Duration, bool) {
	if b.DeployWaitingAt == nil || b.DeployedAt == nil {
		return 0, false
	}
	return b.DeployedAt.Sub(*b.DeployWaitingAt), true
}

func sourceLabel(s string) string {
	if s == store.BugSourceIssue {
		return "GitHub issue"
	}
	return "Described by you"
}

func fixKindLabel(k string) string {
	switch k {
	case store.BugFixErrand:
		return "Errand"
	case store.BugFixCommission:
		return "Commission"
	}
	return labelNotStarted
}

// mergedAt is when a request's pull request was merged, from its ledger: the first merged note, end
// state or phase.
func mergedAt(entries []store.WorkEntry) (time.Time, bool) {
	for _, e := range entries {
		state, _ := e.Data["state"].(string)
		to, _ := e.Data["to"].(string)
		switch {
		case e.Kind == kindPRMerged,
			e.Kind == kindDeliverableState && strings.EqualFold(state, "merged"),
			e.Kind == kindPhase && to == phaseMerged:
			return e.At, true
		}
	}
	return time.Time{}, false
}

// prSize is the changed lines (additions plus deletions) of a request's merged pull request, from its
// newest size note.
func prSize(entries []store.WorkEntry) (int, bool) {
	for i := len(entries) - 1; i >= 0; i-- {
		if e := entries[i]; e.Kind == kindPRSize {
			add, _ := e.Data["additions"].(float64)
			del, _ := e.Data["deletions"].(float64)
			return int(add + del), true
		}
	}
	return 0, false
}
