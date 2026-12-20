package analytics

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/usage"
)

// Dim is something rows can be grouped or filtered by.
type Dim struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	// Time marks dimensions that are points on a calendar; they sort in order
	// rather than by size.
	Time bool `json:"time,omitempty"`
}

// Measure is a number that is summed (or derived from sums) per group.
type Measure struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	// Unit is sec, count, tokens, usd, pct, chars or lines.
	Unit string `json:"unit"`
	// Derived measures are computed from the group's other sums.
	Derived bool `json:"derived,omitempty"`
}

// Dataset is one kind of row the explorer can slice.
type Dataset struct {
	Key      string    `json:"key"`
	Label    string    `json:"label"`
	About    string    `json:"about"`
	Dims     []Dim     `json:"dims"`
	Measures []Measure `json:"measures"`
}

// Schema lists what Explore accepts.
type Schema struct {
	Datasets []Dataset `json:"datasets"`
}

// Where narrows rows: the dimension's value is (or, with Not, is not) one of Values.
type Where struct {
	Dim    string
	Values []string
	Not    bool
}

// Query asks for one table: rows of Dataset in the window, filtered, grouped
// by By, with Measures summed per group.
type Query struct {
	Dataset  string
	By       []string
	Measures []string
	Where    []Where
	// Sort is a measure or dimension key, "-" prefixed for descending. Empty
	// sorts calendar dimensions in order and everything else by the first
	// measure, largest first.
	Sort  string
	Limit int
	// Facets names dimensions whose distinct values (ignoring Where) to list.
	Facets    []string
	From, To  time.Time
	NoHistory bool
}

// Group is one row of the answer.
type Group struct {
	Keys   map[string]string  `json:"keys"`
	Values map[string]float64 `json:"values"`
}

// FacetValue is one value of a dimension and how many rows carry it.
type FacetValue struct {
	Value string `json:"value"`
	Rows  int    `json:"rows"`
}

// Result is the body of GET /v1/analytics/explore.
type Result struct {
	Dataset  string                  `json:"dataset"`
	From     time.Time               `json:"from"`
	To       time.Time               `json:"to"`
	By       []string                `json:"by"`
	Measures []Measure               `json:"measures"`
	Groups   []Group                 `json:"groups"`
	Totals   map[string]float64      `json:"totals"`
	Total    int                     `json:"group_count"`
	Facets   map[string][]FacetValue `json:"facets,omitempty"`
	Notes    []string                `json:"notes,omitempty"`
}

// None is how an empty dimension value is shown and filtered.
const None = "(none)"

type frow struct {
	d map[string]string
	m map[string]float64
}

func (r *frow) add(k string, v float64) {
	if v != 0 {
		r.m[k] += v
	}
}

func newRow() *frow { return &frow{d: map[string]string{}, m: map[string]float64{}} }

// stamp fills the calendar dimensions from t.
func (r *frow) stamp(t time.Time) {
	wd := int(t.Weekday())
	if wd == 0 {
		wd = 7
	}
	monday := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location()).AddDate(0, 0, 1-wd)
	r.d["day"] = t.Format("2006-01-02")
	r.d["week"] = monday.Format("2006-01-02")
	r.d["month"] = t.Format("2006-01")
	r.d["hour"] = fmt.Sprintf("%02d", t.Hour())
	r.d["weekday"] = t.Weekday().String()[:3]
}

var calendarDims = []Dim{
	{"day", "Day", true}, {"week", "Week (Monday)", true}, {"month", "Month", true},
	{"hour", "Hour of day", true}, {"weekday", "Day of week", true},
}

func dims(extra ...Dim) []Dim { return append(append([]Dim{}, calendarDims...), extra...) }

var activityMeasures = []Measure{
	{"typed_sec", "You typed", "sec", false},
	{"viewed_sec", "You watched", "sec", false},
	{"agent_sec", "Agent working", "sec", false},
	{"active_sec", "Active time (longest of typed, watched, agent)", "sec", false},
	{"prompts", "Prompts", "count", false},
	{"prompt_chars", "Prompt length", "chars", false},
	{"messages", "Agent replies", "count", false},
	{"turns", "Turns", "count", false},
	{"turn_sec", "Turn time", "sec", false},
	{"thinking_sec", "Thinking time", "sec", false},
	{"tool_calls", "Tool calls", "count", false},
	{"tool_errors", "Tool errors", "count", false},
	{"tool_denied", "Tool calls refused", "count", false},
	{"api_errors", "API errors", "count", false},
	{"compactions", "Context compactions", "count", false},
	{"input_tokens", "Input tokens", "tokens", false},
	{"output_tokens", "Output tokens", "tokens", false},
	{"cache_read_tokens", "Cache read tokens", "tokens", false},
	{"cache_write_tokens", "Cache write tokens", "tokens", false},
	{"thinking_tokens", "Thinking tokens", "tokens", false},
	{"total_tokens", "All tokens", "tokens", false},
	{"cost", "Estimated spend", "usd", false},
	{"web_searches", "Web searches", "count", false},
	{"web_fetches", "Web fetches", "count", false},
	{"lines_added", "Lines written", "lines", false},
	{"lines_removed", "Lines replaced", "lines", false},
	{"commits", "Your commits (git)", "count", false},
	{"net_lines", "Net lines", "lines", true},
	{"cache_hit_rate", "Cache hit rate", "pct", true},
	{"tool_error_rate", "Tool error rate", "pct", true},
	{"cost_per_prompt", "Spend per prompt", "usd", true},
	{"cost_per_agent_hour", "Spend per agent hour", "usd", true},
	{"tokens_per_prompt", "Tokens per prompt", "tokens", true},
	{"output_per_reply", "Output tokens per reply", "tokens", true},
	{"avg_turn_sec", "Average turn", "sec", true},
}

var sessionMeasures = []Measure{
	{"sessions", "Sessions", "count", false},
	{"lifetime_sec", "Session lifetime", "sec", false},
	{"working_sec", "Time the agent was working", "sec", false},
	{"waiting_sec", "Time waiting on you", "sec", false},
	{"approval_sec", "Time waiting for approval", "sec", false},
	{"prompts_sent", "Prompts sent through Guild", "count", false},
	{"prompts", "Prompts (transcript)", "count", false},
	{"tool_calls", "Tool calls", "count", false},
	{"total_tokens", "All tokens", "tokens", false},
	{"cost", "Estimated spend", "usd", false},
	{"lines_added", "Lines written", "lines", false},
	{"commits", "Commits", "count", false},
	{"additions", "Lines added (commits)", "lines", false},
	{"deletions", "Lines removed (commits)", "lines", false},
	{"prs", "Pull requests", "count", false},
	{"prs_merged", "Pull requests merged", "count", false},
	{"pr_comments", "PR comments and reviews", "count", false},
	{"ci_failing", "PRs with failing CI", "count", false},
	{"fallbacks", "Model fallbacks", "count", false},
	{"avg_lifetime_sec", "Average lifetime", "sec", true},
	{"waiting_share", "Share of time waiting on you", "pct", true},
	{"cost_per_session", "Spend per session", "usd", true},
}

var commitMeasures = []Measure{
	{"commits", "Commits", "count", false},
	{"additions", "Lines added", "lines", false},
	{"deletions", "Lines removed", "lines", false},
	{"files", "Files changed", "count", false},
	{"net_lines", "Net lines", "lines", true},
	{"avg_commit_size", "Average lines changed per commit", "lines", true},
}

var prMeasures = []Measure{
	{"prs", "Pull requests", "count", false},
	{"merged", "Merged", "count", false},
	{"closed_unmerged", "Closed without merging", "count", false},
	{"open", "Still open", "count", false},
	{"additions", "Lines added", "lines", false},
	{"deletions", "Lines removed", "lines", false},
	{"changed_files", "Files changed", "count", false},
	{"commits", "Commits", "count", false},
	{"comments", "Comments and reviews", "count", false},
	{"inline_comments", "Inline review comments", "count", false},
	{"ci_failing", "With failing CI", "count", false},
	{"failing_checks", "Failing checks", "count", false},
	{"time_to_merge_sec", "Time to merge (total)", "sec", false},
	{"avg_time_to_merge_sec", "Average time to merge", "sec", true},
	{"merge_rate", "Merge rate", "pct", true},
	{"avg_size", "Average lines changed", "lines", true},
}

var todoMeasures = []Measure{
	{"todos", "To-dos", "count", false},
	{"done", "Done", "count", false},
	{"open", "Open", "count", false},
	{"cycle_sec", "Time to finish (total)", "sec", false},
	{"avg_cycle_sec", "Average time to finish", "sec", true},
	{"done_rate", "Done rate", "pct", true},
}

var meetingMeasures = []Measure{
	{"meetings", "Meetings", "count", false},
	{"meeting_sec", "Meeting time", "sec", false},
	{"avg_meeting_sec", "Average length", "sec", true},
}

var jobStepMeasures = []Measure{
	{"steps", "Steps", "count", false},
	{"timed_steps", "Steps with a time", "count", false},
	{"duration_sec", "Time taken", "sec", false},
	{"avg_duration_sec", "Average time per step", "sec", true},
	{"cost", "Estimated spend", "usd", false},
	{"input_tokens", "Input tokens", "tokens", false},
	{"output_tokens", "Output tokens", "tokens", false},
	{"tool_calls", "Tool calls", "count", false},
	{"tool_errors", "Tool calls that failed", "count", false},
	{"review_rounds", "Review rounds", "count", false},
	{"consults", "Consults", "count", false},
	{"relaunches", "Relaunches", "count", false},
}

var memoryMeasures = []Measure{
	{"events", "Memory lookups", "count", false},
	{"recalls", "Recalled by hook", "count", false},
	{"searches", "Searched by the agent", "count", false},
	{"explores", "Graph explored by the agent", "count", false},
	{"records", "Saved", "count", false},
	{"hits", "Items returned", "count", false},
	{"empty", "Lookups that found nothing", "count", false},
	{"injected_tokens", "Tokens handed to the agent", "tokens", false},
	{"hit_rate", "Lookups that found something", "pct", true},
	{"avg_hits", "Items per lookup", "count", true},
	{"saves_per_lookup", "Saves per agent search", "count", true},
}

// DatasetSchema is what Explore accepts.
func DatasetSchema() Schema {
	return Schema{Datasets: []Dataset{
		{Key: "activity", Label: "Activity", About: "Your time, tokens, spend, tool calls and edits, minute by minute. Group by anything: repo, model, tool, day, hour, branch.",
			Dims: dims(Dim{"repo", "Repo", false}, Dim{"category", "Timesheet category", false}, Dim{"branch", "Branch", false}, Dim{"pr", "Pull request", false},
				Dim{"session", "Session", false}, Dim{"work", "Work item", false}, Dim{"role", "Session role", false}, Dim{"agent", "Agent", false}, Dim{"model", "Model", false}, Dim{"tool_name", "Tool call", false},
				Dim{"effort", "Effort", false}, Dim{"entrypoint", "Entry point", false}, Dim{"subagent", "Sub-agent", false},
				Dim{"source", "Source", false}, Dim{"permission_mode", "Permission mode", false}, Dim{"tier", "Service tier", false}),
			Measures: activityMeasures},
		{Key: "sessions", Label: "Sessions", About: "One row per session started in the window: how long it lived, how long it waited on you, what it produced and cost.",
			Dims: dims(Dim{"repo", "Repo", false}, Dim{"branch", "Branch", false}, Dim{"session", "Session", false}, Dim{"work", "Work item", false}, Dim{"role", "Session role", false}, Dim{"agent", "Agent", false},
				Dim{"model", "Model", false}, Dim{"effort", "Effort", false}, Dim{"status", "Status", false}, Dim{"state", "Open or closed", false},
				Dim{"pr_state", "Pull request state", false}, Dim{"has_pr", "Has a pull request", false}),
			Measures: sessionMeasures},
		{Key: "commits", Label: "Commits", About: "Commits made on session branches, with lines and files changed.",
			Dims:     dims(Dim{"repo", "Repo", false}, Dim{"branch", "Branch", false}, Dim{"session", "Session", false}, Dim{"agent", "Agent", false}, Dim{"author", "Author", false}),
			Measures: commitMeasures},
		{Key: "prs", Label: "Pull requests", About: "Pull requests recorded against sessions: size, review, CI and time to merge.",
			Dims: dims(Dim{"repo", "Repo", false}, Dim{"session", "Session", false}, Dim{"agent", "Agent", false}, Dim{"state", "State", false}, Dim{"draft", "Draft", false},
				Dim{"review", "Review decision", false}, Dim{"ci", "CI", false}, Dim{"author", "Author", false}, Dim{"base", "Base branch", false}, Dim{"labels", "Labels", false}),
			Measures: prMeasures},
		{Key: "git", Label: "Git", About: "Every commit, pull request opened, merged or closed, comment, review and issue, dated when it happened. Group by repo and day to see all of it together.",
			Dims: gitDims, Measures: gitMeasures},
		{Key: "todos", Label: "To-dos", About: "To-dos created in the window, and how fast they got done.",
			Dims:     dims(Dim{"repo", "Repo", false}, Dim{"priority", "Priority", false}, Dim{"state", "Done or open", false}, Dim{"tag", "Tag", false}, Dim{"has_session", "Linked to a session", false}),
			Measures: todoMeasures},
		{Key: "meetings", Label: "Meetings", About: "Imported meetings and out-of-office blocks.",
			Dims:     dims(Dim{"repo", "Repo", false}, Dim{"category", "Category", false}, Dim{"kind", "Kind", false}, Dim{"title", "Title", false}),
			Measures: meetingMeasures},
		{Key: "requests", Label: "Requests", About: "One row per request (work item) in the window, with the numbers of the business report: spend, redone work, lead time, time by stage, your time and the agents' time, estimate accuracy.",
			Dims: dims(Dim{"project", "Project", false}, Dim{"type", "Request type", false}, Dim{"type_source", "Type chosen by", false}, Dim{"state", "State", false},
				Dim{"shape", "Shape", false}, Dim{"request", "Request", false}),
			Measures: requestMeasures},
		{Key: "job_steps", Label: "Job steps", About: "Every step of every job: who did it, with which model, how long it took and what it cost.",
			Dims: dims(Dim{"job", "Job", false}, Dim{"project", "Project", false}, Dim{"kind", "Step", false}, Dim{"role", "Role", false},
				Dim{"model", "Model", false}, Dim{"effort", "Effort", false}, Dim{"piece", "Piece", false}, Dim{"source", "Where it was recorded", false},
				Dim{"ok", "Succeeded", false}),
			Measures: jobStepMeasures},
		{Key: "memory", Label: "Memory", About: "Every time memory was consulted: the recall a hook injected, and the searches and saves an agent made itself.",
			Dims: dims(Dim{"repo", "Repo", false}, Dim{"session", "Session", false}, Dim{"kind", "Kind", false}, Dim{"source", "Hook or agent", false},
				Dim{"event", "Hook event or tool", false}, Dim{"result", "Found something", false}, Dim{"query", "Query", false}),
			Measures: memoryMeasures},
		bugDataset(),
	}}
}

func (d Dataset) dim(key string) (Dim, bool) {
	for _, x := range d.Dims {
		if x.Key == key {
			return x, true
		}
	}
	return Dim{}, false
}

func (d Dataset) measure(key string) (Measure, bool) {
	for _, x := range d.Measures {
		if x.Key == key {
			return x, true
		}
	}
	return Measure{}, false
}

// ratio is a/b, or 0 when b is 0.
func ratio(a, b float64) float64 {
	if b == 0 {
		return 0
	}
	return a / b
}

// derive computes the derived measures of a group from its sums.
func derive(dataset string, m map[string]float64) {
	switch dataset {
	case "activity":
		m["net_lines"] = m["lines_added"] - m["lines_removed"]
		m["cache_hit_rate"] = 100 * ratio(m["cache_read_tokens"], m["input_tokens"]+m["cache_read_tokens"]+m["cache_write_tokens"])
		m["tool_error_rate"] = 100 * ratio(m["tool_errors"], m["tool_calls"])
		m["cost_per_prompt"] = ratio(m["cost"], m["prompts"])
		m["cost_per_agent_hour"] = ratio(m["cost"], m["agent_sec"]/3600)
		m["tokens_per_prompt"] = ratio(m["total_tokens"], m["prompts"])
		m["output_per_reply"] = ratio(m["output_tokens"], m["messages"])
		m["avg_turn_sec"] = ratio(m["turn_sec"], m["turns"])
	case "sessions":
		m["avg_lifetime_sec"] = ratio(m["lifetime_sec"], m["sessions"])
		m["waiting_share"] = 100 * ratio(m["waiting_sec"], m["working_sec"]+m["waiting_sec"]+m["approval_sec"])
		m["cost_per_session"] = ratio(m["cost"], m["sessions"])
	case "commits", "git":
		m["net_lines"] = m["additions"] - m["deletions"]
		m["avg_commit_size"] = ratio(m["additions"]+m["deletions"], m["commits"])
	case "prs":
		m["avg_time_to_merge_sec"] = ratio(m["time_to_merge_sec"], m["merged"])
		m["merge_rate"] = 100 * ratio(m["merged"], m["merged"]+m["closed_unmerged"])
		m["avg_size"] = ratio(m["additions"]+m["deletions"], m["prs"])
	case "todos":
		m["avg_cycle_sec"] = ratio(m["cycle_sec"], m["done"])
		m["done_rate"] = 100 * ratio(m["done"], m["todos"])
	case "requests":
		m["avg_lead_time_sec"] = ratio(m["lead_time"], m["delivered"])
		m["cost_per_request"] = ratio(m["spend"], m["requests"])
		m["rework_share"] = 100 * ratio(m["rework_spend"], m["spend"])
		m["estimate_accuracy"] = 100 * ratio(m["within_estimate"], m["estimated"])
	case "meetings":
		m["avg_meeting_sec"] = ratio(m["meeting_sec"], m["meetings"])
	case "job_steps":
		m["avg_duration_sec"] = ratio(m["duration_sec"], m["timed_steps"])
	case "bugs":
		m["fix_rate"] = 100 * ratio(m["fixed"], m["bugs"])
		m["avg_found_to_fixed_sec"] = ratio(m["found_to_fixed_sec"], m["fixed"])
		m["fix_cost_per_bug"] = ratio(m["fix_cost"], m["bugs"])
	case "memory":
		looked := m["recalls"] + m["searches"]
		m["hit_rate"] = 100 * ratio(looked-m["empty"], looked)
		m["avg_hits"] = ratio(m["hits"], looked)
		m["saves_per_lookup"] = ratio(m["records"], m["searches"])
	}
}

// Explore answers a query.
func Explore(st *store.Store, cfg config.Config, prices usage.Table, q Query) (Result, error) {
	var ds Dataset
	found := false
	for _, d := range DatasetSchema().Datasets {
		if d.Key == q.Dataset {
			ds, found = d, true
		}
	}
	if !found {
		return Result{}, fmt.Errorf("unknown dataset %q", q.Dataset)
	}
	res := Result{Dataset: ds.Key, From: q.From, To: q.To, By: q.By, Groups: []Group{}}
	for _, b := range q.By {
		if _, ok := ds.dim(b); !ok {
			return res, fmt.Errorf("%s has no dimension %q", ds.Key, b)
		}
	}
	for _, w := range q.Where {
		if _, ok := ds.dim(w.Dim); !ok {
			return res, fmt.Errorf("%s has no dimension %q", ds.Key, w.Dim)
		}
	}
	for _, f := range q.Facets {
		if _, ok := ds.dim(f); !ok {
			return res, fmt.Errorf("%s has no dimension %q", ds.Key, f)
		}
	}
	keys := q.Measures
	if len(keys) == 0 {
		keys = []string{ds.Measures[0].Key}
	}
	for _, k := range keys {
		m, ok := ds.measure(k)
		if !ok {
			return res, fmt.Errorf("%s has no measure %q", ds.Key, k)
		}
		res.Measures = append(res.Measures, m)
	}
	if q.Sort != "" {
		key := strings.TrimPrefix(q.Sort, "-")
		ok := false
		for _, k := range append(append([]string{}, keys...), q.By...) {
			ok = ok || k == key
		}
		if !ok {
			return res, fmt.Errorf("sort by a measure or dimension that is in the table, not %q", key)
		}
	}
	rows, notes, err := buildRows(st, cfg, prices, ds.Key, q)
	if err != nil {
		return res, err
	}
	res.Notes = notes
	for i := range rows {
		for _, d := range ds.Dims {
			if rows[i].d[d.Key] == "" {
				rows[i].d[d.Key] = None
			}
		}
	}
	if len(q.Facets) > 0 {
		res.Facets = map[string][]FacetValue{}
		for _, f := range q.Facets {
			count := map[string]int{}
			for i := range rows {
				count[rows[i].d[f]]++
			}
			list := make([]FacetValue, 0, len(count))
			for v, n := range count {
				list = append(list, FacetValue{v, n})
			}
			sort.Slice(list, func(a, b int) bool {
				if list[a].Rows != list[b].Rows {
					return list[a].Rows > list[b].Rows
				}
				return list[a].Value < list[b].Value
			})
			if len(list) > 200 {
				list = list[:200]
			}
			res.Facets[f] = list
		}
	}
	kept := rows[:0:0]
	for i := range rows {
		if matches(&rows[i], q.Where) {
			kept = append(kept, rows[i])
		}
	}
	type bucket struct {
		keys map[string]string
		sums map[string]float64
	}
	groups := map[string]*bucket{}
	totals := map[string]float64{}
	var order []string
	for i := range kept {
		r := &kept[i]
		var sb strings.Builder
		for _, b := range q.By {
			sb.WriteString(r.d[b])
			sb.WriteByte(0)
		}
		id := sb.String()
		g := groups[id]
		if g == nil {
			g = &bucket{keys: map[string]string{}, sums: map[string]float64{}}
			for _, b := range q.By {
				g.keys[b] = r.d[b]
			}
			groups[id] = g
			order = append(order, id)
		}
		for k, v := range r.m {
			g.sums[k] += v
			totals[k] += v
		}
	}
	derive(ds.Key, totals)
	res.Totals = pick(totals, keys)
	for _, id := range order {
		g := groups[id]
		derive(ds.Key, g.sums)
		res.Groups = append(res.Groups, Group{Keys: g.keys, Values: pick(g.sums, keys)})
	}
	res.Total = len(res.Groups)
	sortGroups(res.Groups, ds, q, keys)
	limit := q.Limit
	if limit <= 0 {
		limit = 500
	}
	if len(res.Groups) > limit {
		res.Groups = res.Groups[:limit]
	}
	return res, nil
}

func pick(m map[string]float64, keys []string) map[string]float64 {
	out := make(map[string]float64, len(keys))
	for _, k := range keys {
		v := m[k]
		if math.IsNaN(v) || math.IsInf(v, 0) {
			v = 0
		}
		out[k] = v
	}
	return out
}

func matches(r *frow, where []Where) bool {
	for _, w := range where {
		v := r.d[w.Dim]
		hit := false
		for _, x := range w.Values {
			if x == "" {
				x = None
			}
			if x == v {
				hit = true
				break
			}
		}
		if hit == w.Not {
			return false
		}
	}
	return true
}

var weekdayOrder = map[string]int{"Mon": 1, "Tue": 2, "Wed": 3, "Thu": 4, "Fri": 5, "Sat": 6, "Sun": 7}

func sortGroups(gs []Group, ds Dataset, q Query, keys []string) {
	key, desc := q.Sort, false
	if strings.HasPrefix(key, "-") {
		key, desc = key[1:], true
	}
	if key == "" {
		if len(q.By) > 0 {
			if d, _ := ds.dim(q.By[0]); d.Time {
				key = q.By[0]
			}
		}
		if key == "" {
			key, desc = keys[0], true
		}
	}
	less := func(a, b Group) int {
		if _, ok := a.Values[key]; ok {
			switch {
			case a.Values[key] < b.Values[key]:
				return -1
			case a.Values[key] > b.Values[key]:
				return 1
			}
			return 0
		}
		av, bv := a.Keys[key], b.Keys[key]
		if key == "weekday" {
			return weekdayOrder[av] - weekdayOrder[bv]
		}
		return strings.Compare(av, bv)
	}
	sort.SliceStable(gs, func(i, j int) bool {
		c := less(gs[i], gs[j])
		if c == 0 {
			// Ties fall back to the group labels so output is stable.
			for _, b := range q.By {
				if d := strings.Compare(gs[i].Keys[b], gs[j].Keys[b]); d != 0 {
					return d < 0
				}
			}
			return false
		}
		if desc {
			return c > 0
		}
		return c < 0
	})
}
