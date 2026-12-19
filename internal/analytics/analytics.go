// Package analytics builds the timesheet and the analytics tabs from activity,
// usage, and imported meetings.
package analytics

import (
	"encoding/csv"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/nickreck/aimessage/internal/config"
	"github.com/nickreck/aimessage/internal/pricing"
	"github.com/nickreck/aimessage/internal/store"
	"github.com/nickreck/aimessage/internal/usage"
)

// Report is the JSON body of GET /v1/analytics. Fields are only ever added.
type Report struct {
	From     time.Time         `json:"from"`
	To       time.Time         `json:"to"`
	Repo     string            `json:"repo,omitempty"`
	Overview Overview          `json:"overview"`
	Time     []DayStat         `json:"time"`
	Repos    []RepoStat        `json:"repos"`
	Agents   []AgentStat       `json:"agents"`
	Sessions []SessionStat     `json:"sessions"`
	Spend    usage.MonthReport `json:"spend"`
	HoursCSV string            `json:"hours_csv"`
	// History is true when time reconstructed from Claude Code transcripts,
	// grok logs and git is included (it is left out by no_history).
	History bool `json:"history"`
	// IdleMin is the idle threshold this report used, in minutes.
	IdleMin int `json:"idle_min"`
	// Branches and PullRequests split each repo's time by branch and by pull
	// request, largest first. Time with no known branch is left out.
	Branches     []BranchStat `json:"branches"`
	PullRequests []PRStat     `json:"pull_requests"`
	// Hours always has 24 entries (hour of day, 0-23) and Weekdays 7
	// (0 is Sunday), in the local time zone.
	Hours    []HourStat    `json:"hours"`
	Weekdays []WeekdayStat `json:"weekdays"`
	// Categories splits time by timesheet category (the timesheet_categories
	// setting maps repos to them): work, meetings and out of office, largest
	// first. A repo with no entry is its own category.
	Categories []CategoryStat `json:"categories"`
}

// Category names that are not repos.
const (
	OOOCategory = "Out of office"
	NoCategory  = "Meetings (no category)"
)

// CategoryStat is one timesheet category's seconds.
type CategoryStat struct {
	Category   string `json:"category"`
	WorkSec    int    `json:"work_sec"`
	MeetingSec int    `json:"meeting_sec"`
	OOOSec     int    `json:"ooo_sec"`
	TotalSec   int    `json:"total_sec"`
}

// Overview is the first analytics tab.
type Overview struct {
	TypedSec  int `json:"typed_sec"`
	ViewedSec int `json:"viewed_sec"`
	AgentSec  int `json:"agent_sec"`
	MeetSec   int `json:"meeting_sec"`
	// HistorySec is wall-clock time that came from imported history; it is
	// already counted in the other fields.
	HistorySec int `json:"history_sec"`
	// OverlapSec is your work inside meetings. It is counted once, as the
	// meeting, so it is not in the repo hours.
	OverlapSec int `json:"overlap_sec"`
	// OOOSec is out-of-office time you did not work through.
	OOOSec int `json:"out_of_office_sec"`
	// WorkedOOOSec is work done during out-of-office blocks; it counts as work.
	WorkedOOOSec int `json:"worked_out_of_office_sec"`
	// Prompts and ToolCalls come from Claude Code and grok history (they need
	// history on). A prompt starts a turn.
	Prompts   int `json:"prompts"`
	ToolCalls int `json:"tool_calls"`
}

// DayStat is one calendar day.
type DayStat struct {
	Day       string `json:"day"`
	TypedSec  int    `json:"typed_sec"`
	ViewedSec int    `json:"viewed_sec"`
	AgentSec  int    `json:"agent_sec"`
	MeetSec   int    `json:"meeting_sec"`
	// HistorySec is the part of the day's wall-clock time that came from
	// imported history.
	HistorySec int `json:"history_sec"`
	// OOOSec is the day's out-of-office time.
	OOOSec int `json:"ooo_sec"`
}

// RepoStat groups time by repository.
type RepoStat struct {
	Repo      string `json:"repo"`
	TypedSec  int    `json:"typed_sec"`
	ViewedSec int    `json:"viewed_sec"`
	AgentSec  int    `json:"agent_sec"`
	MeetSec   int    `json:"meeting_sec"`
	// OverlapSec is work inside meetings, counted as the meeting instead.
	OverlapSec int `json:"overlap_sec"`
}

// AgentStat groups agent time and tokens by tool.
type AgentStat struct {
	Tool        string `json:"tool"`
	AgentSec    int    `json:"agent_sec"`
	TotalTokens int64  `json:"total_tokens"`
	Spend       string `json:"spend"`
	// UnpricedModels have tokens but no price; Spend then leaves them out and
	// is a lower bound.
	UnpricedModels []string `json:"unpriced_models,omitempty"`
	LowerBound     bool     `json:"lower_bound,omitempty"`
	// Prompts and ToolCalls count your prompts (turns) and the agent's tool
	// calls in the window, from imported transcripts.
	Prompts   int `json:"prompts"`
	ToolCalls int `json:"tool_calls"`
}

// SessionStat is one session's time in the window.
type SessionStat struct {
	SessionID string `json:"session_id"`
	Repo      string `json:"repo"`
	Tool      string `json:"tool"`
	AgentSec  int    `json:"agent_sec"`
	TypedSec  int    `json:"typed_sec"`
	ViewedSec int    `json:"viewed_sec"`
	Prompts   int    `json:"prompts"`
	ToolCalls int    `json:"tool_calls"`
	Branch    string `json:"branch,omitempty"`
	PRNumber  int    `json:"pr_number,omitempty"`
	// History marks a conversation that only exists in imported history.
	History bool `json:"history,omitempty"`
}

// BranchStat is one branch's time.
type BranchStat struct {
	Repo      string `json:"repo"`
	Branch    string `json:"branch"`
	TypedSec  int    `json:"typed_sec"`
	ViewedSec int    `json:"viewed_sec"`
	AgentSec  int    `json:"agent_sec"`
}

// PRStat is one pull request's time, plus its GitHub state and size when the
// daemon has recorded them. A PR appears when it has time in the window or
// when GitHub says it was created, merged, closed or updated in the window.
type PRStat struct {
	Repo         string    `json:"repo"`
	Number       int       `json:"number"`
	Title        string    `json:"title,omitempty"`
	Branch       string    `json:"branch,omitempty"`
	URL          string    `json:"url,omitempty"`
	State        string    `json:"state,omitempty"` // OPEN, MERGED or CLOSED
	Draft        bool      `json:"draft,omitempty"`
	Review       string    `json:"review,omitempty"`
	CI           string    `json:"ci,omitempty"`
	Additions    int       `json:"additions,omitempty"`
	Deletions    int       `json:"deletions,omitempty"`
	ChangedFiles int       `json:"changed_files,omitempty"`
	Commits      int       `json:"commits,omitempty"`
	Author       string    `json:"author,omitempty"`
	CreatedAt    time.Time `json:"created_at,omitzero"`
	MergedAt     time.Time `json:"merged_at,omitzero"`
	TypedSec     int       `json:"typed_sec"`
	ViewedSec    int       `json:"viewed_sec"`
	AgentSec     int       `json:"agent_sec"`
}

// applyRecord copies what the daemon recorded about a pull request.
func (p *PRStat) applyRecord(pr store.SessionPR) {
	p.Title = pr.Title
	p.State = pr.State
	p.Draft = pr.Draft
	p.Review = pr.Review
	p.CI = pr.CI
	p.Additions = pr.Additions
	p.Deletions = pr.Deletions
	p.ChangedFiles = pr.ChangedFiles
	p.Commits = pr.CommitCount
	p.Author = pr.Author
	p.CreatedAt = pr.CreatedAt
	p.MergedAt = pr.MergedAt
	if pr.URL != "" {
		p.URL = pr.URL
	}
	if pr.Head != "" {
		p.Branch = pr.Head
	}
}

// lastActive is when the pull request last moved, for sorting: its merge or,
// failing that, its creation.
func (p PRStat) lastActive() time.Time {
	if p.MergedAt.After(p.CreatedAt) {
		return p.MergedAt
	}
	return p.CreatedAt
}

// inWindow reports whether any of the times falls in [from, to).
func inWindow(from, to time.Time, at ...time.Time) bool {
	for _, t := range at {
		if !t.IsZero() && !t.Before(from) && t.Before(to) {
			return true
		}
	}
	return false
}

// HourStat is the time spent in one hour of the day, summed over the window.
type HourStat struct {
	Hour      int `json:"hour"`
	TypedSec  int `json:"typed_sec"`
	ViewedSec int `json:"viewed_sec"`
	AgentSec  int `json:"agent_sec"`
}

// WeekdayStat is the time spent on one day of the week, summed over the window.
type WeekdayStat struct {
	Weekday   int    `json:"weekday"`
	Name      string `json:"name"`
	TypedSec  int    `json:"typed_sec"`
	ViewedSec int    `json:"viewed_sec"`
	AgentSec  int    `json:"agent_sec"`
}

// Options tunes a report.
type Options struct {
	Repo      string
	NoHistory bool
	// IdleMin overrides the timesheet idle setting when non-nil.
	IdleMin *int
}

// Periods are the windows every analytics report accepts, shortest first.
var Periods = []string{"day", "week", "month", "quarter", "year"}

// Range picks a window. period is day, week, month, quarter or year; anything else is a month.
// page 0 is the current window, 1 the one before. to is exclusive.
func Range(period string, page int, now time.Time) (time.Time, time.Time) {
	from, to, ok := window(period, page, now)
	if !ok {
		from, to, _ = window("month", page, now)
	}
	return from, to
}

// window is the calendar window of a period in now's local time: a day, a week starting Monday,
// a month, a quarter (Jan, Apr, Jul, Oct) or a year. page counts back from the current one, so
// page+1 is always the previous window of the same length. ok is false for an unknown period.
func window(period string, page int, now time.Time) (from, to time.Time, ok bool) {
	if page < 0 {
		page = 0
	}
	loc := now.Location()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	switch period {
	case "day":
		start := today.AddDate(0, 0, -page)
		return start, start.AddDate(0, 0, 1), true
	case "week":
		wd := int(now.Weekday())
		if wd == 0 {
			wd = 7
		}
		start := today.AddDate(0, 0, -(wd-1)-7*page)
		return start, start.AddDate(0, 0, 7), true
	case "month":
		start := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc).AddDate(0, -page, 0)
		return start, start.AddDate(0, 1, 0), true
	case "quarter":
		q := time.Month((int(now.Month())-1)/3*3 + 1)
		start := time.Date(now.Year(), q, 1, 0, 0, 0, 0, loc).AddDate(0, -3*page, 0)
		return start, start.AddDate(0, 3, 0), true
	case "year":
		start := time.Date(now.Year()-page, 1, 1, 0, 0, 0, 0, loc)
		return start, start.AddDate(1, 0, 0), true
	}
	return time.Time{}, time.Time{}, false
}

// Build assembles a report with history included. repo filters activity and
// meetings when set.
func Build(st *store.Store, cfg config.Config, from, to time.Time, repo string, prices usage.Table) (Report, error) {
	return BuildOpts(st, cfg, from, to, prices, Options{Repo: repo})
}

// minute is one activity minute from the live log or from imported history.
type minute struct {
	bucket               int64
	session, repo, tool  string
	branch               string
	pr                   int
	typed, viewed, agent int
	prompts, toolCalls   int
	history, git         bool
	linked               bool // history of a session aimessage ran
}

// wall is the wall-clock time of a minute. The three counters overlap (you
// watch while the agent works), so the largest is the time that passed.
func (m minute) wall() int { return max(m.typed, m.viewed, m.agent) }

// minutes merges the live log with history. A minute the live log saw in a
// repo is never replaced by history, and a commit is dropped when an agent was
// working in the repo around it, since the agent made it.
func minutes(st *store.Store, from, to time.Time, noHistory bool) ([]minute, error) {
	acts, err := st.ListActivity(from, to)
	if err != nil {
		return nil, err
	}
	sess := map[string]store.Session{}
	provider := map[string]store.Session{} // provider (transcript) session id -> aimessage session
	for _, closed := range []bool{false, true} {
		list, err := st.ListSessions(closed)
		if err != nil {
			return nil, err
		}
		for _, s := range list {
			sess[s.ID] = s
			if s.ProviderSession != "" {
				provider[s.ProviderSession] = s
			}
		}
	}
	out := make([]minute, 0, len(acts))
	liveAt := map[[2]any]bool{}
	for _, a := range acts {
		m := minute{bucket: a.Bucket, session: a.SessionID, repo: a.Repo, tool: a.Tool,
			typed: a.TypedSec, viewed: a.ViewedSec, agent: a.AgentSec}
		if s, ok := sess[a.SessionID]; ok {
			m.branch, m.pr = s.Branch, s.PRNumber
		}
		liveAt[[2]any{a.Bucket, a.Repo}] = true
		out = append(out, m)
	}
	if noHistory {
		return out, nil
	}
	hist, err := st.ListHistory(from, to)
	if err != nil {
		return nil, err
	}
	busy := map[string][]int64{} // repo -> minutes with non-git activity
	for _, m := range out {
		busy[m.repo] = append(busy[m.repo], m.bucket)
	}
	var commits []store.HistoryRow
	for _, h := range hist {
		m := minute{bucket: h.Bucket, session: h.SessionID, repo: h.Repo, tool: h.Tool, branch: h.Branch,
			pr: h.PR, typed: h.TypedSec, viewed: h.ViewedSec, agent: h.AgentSec,
			prompts: h.Prompts, toolCalls: h.ToolCalls, history: true}
		// A transcript of a session aimessage ran belongs to that session.
		if live, ok := provider[strings.TrimPrefix(h.SessionID, h.Source+":")]; ok && h.Source != "git" {
			m.session, m.linked = live.ID, true
			if m.branch == "" {
				m.branch = live.Branch
			}
			if m.pr == 0 {
				m.pr = live.PRNumber
			}
		}
		if liveAt[[2]any{h.Bucket, h.Repo}] {
			// The live log has the time; the transcript still has the counts.
			if h.Prompts+h.ToolCalls > 0 {
				out = append(out, minute{bucket: h.Bucket, session: m.session, repo: h.Repo, tool: h.Tool,
					branch: m.branch, pr: m.pr, prompts: h.Prompts, toolCalls: h.ToolCalls, history: true, linked: m.linked})
			}
			continue
		}
		if h.Source == "git" {
			commits = append(commits, h)
			continue
		}
		busy[h.Repo] = append(busy[h.Repo], h.Bucket)
		out = append(out, m)
	}
	for _, v := range busy {
		sort.Slice(v, func(i, j int) bool { return v[i] < v[j] })
	}
	for _, h := range commits {
		if near(busy[h.Repo], h.Bucket, gitNearMin) {
			continue
		}
		out = append(out, minute{bucket: h.Bucket, session: h.SessionID, repo: h.Repo, tool: h.Tool, branch: h.Branch,
			pr: h.PR, typed: h.TypedSec, history: true, git: true})
	}
	return out, nil
}

// near reports whether sorted holds a value within radius of v.
func near(sorted []int64, v, radius int64) bool {
	i := sort.Search(len(sorted), func(i int) bool { return sorted[i] >= v-radius })
	return i < len(sorted) && sorted[i] <= v+radius
}

// BuildOpts assembles a report.
func BuildOpts(st *store.Store, cfg config.Config, from, to time.Time, prices usage.Table, opt Options) (Report, error) {
	repo := opt.Repo
	rows, err := minutes(st, from, to, opt.NoHistory)
	if err != nil {
		return Report{}, err
	}
	meets, err := st.ListMeetings()
	if err != nil {
		return Report{}, err
	}
	monthStart := time.Date(from.Year(), from.Month(), 1, 0, 0, 0, 0, from.Location())
	events, err := st.ListUsage("", monthStart)
	if err != nil {
		return Report{}, err
	}
	idle := cfg.TimesheetIdleMin
	if opt.IdleMin != nil {
		idle = max(*opt.IdleMin, 0)
	}
	rep := Report{From: from, To: to, Repo: repo, History: !opt.NoHistory, IdleMin: idle}
	active := map[string]map[string][]int64{}
	days := map[string]*DayStat{}
	repos := map[string]*RepoStat{}
	repoDay := map[string]map[string]int{}
	agents := map[string]*AgentStat{}
	sessions := map[string]*SessionStat{}
	branches := map[[2]string]*BranchStat{}
	prs := map[prKey]*PRStat{}
	var hours [24]HourStat
	var weekdays [7]WeekdayStat
	prMeta := map[prKey]store.Session{}
	sessByID := map[string]store.Session{}
	for _, closed := range []bool{false, true} {
		if list, err := st.ListSessions(closed); err == nil {
			for _, s := range list {
				sessByID[s.ID] = s
				if s.PRNumber > 0 {
					prMeta[prKey{s.Repo, s.PRNumber}] = s
				}
			}
		}
	}
	// Meetings are counted once, as the meeting, for exactly the seconds they
	// cover. cover is each minute's meeting seconds still unclaimed by work;
	// work that lands in it is overlap and comes off the repo hours.
	cover := map[int64]int{}
	catMeet := map[string]int{}   // category -> meeting seconds
	meetRepo := map[string]int{}  // repo key -> meeting seconds in repoDay
	var oooBlocks []store.Meeting // out-of-office blocks, handled after meetings
	for _, m := range meets {
		if m.Kind == "ooo" {
			oooBlocks = append(oooBlocks, m)
			continue
		}
		start, end := max(m.Start.Unix(), from.Unix()), min(m.End.Unix(), to.Unix())
		counted := repo == "" || m.Repo == repo
		key := m.Repo
		if key == "" {
			key = "(meetings)"
		}
		for b := start / 60; b*60 < end; b++ {
			sec := int(min(end, b*60+60) - max(start, b*60))
			sec = min(sec, 60-cover[b])
			if sec <= 0 {
				continue
			}
			cover[b] += sec
			if !counted {
				continue
			}
			day := time.Unix(b*60, 0).In(from.Location()).Format("2006-01-02")
			rep.Overview.MeetSec += sec
			catMeet[meetingCategory(m, cfg.TimesheetCategories)] += sec
			meetRepo[key] += sec
			d := days[day]
			if d == nil {
				d = &DayStat{Day: day}
				days[day] = d
			}
			d.MeetSec += sec
			rs := repos[key]
			if rs == nil {
				rs = &RepoStat{Repo: key}
				repos[key] = rs
			}
			rs.MeetSec += sec
			if repoDay[key] == nil {
				repoDay[key] = map[string]int{}
			}
			repoDay[key][day] += sec
		}
	}
	// Out of office takes the seconds no meeting claimed. Work inside it still
	// counts as work, so only what is left unworked is out of office.
	oooLeft := map[int64]int{}
	for _, m := range oooBlocks {
		start, end := max(m.Start.Unix(), from.Unix()), min(m.End.Unix(), to.Unix())
		for b := start / 60; b*60 < end; b++ {
			sec := int(min(end, b*60+60) - max(start, b*60))
			sec = min(sec, 60-cover[b]-oooLeft[b])
			if sec > 0 {
				oooLeft[b] += sec
			}
		}
	}
	left := make(map[int64]int, len(cover))
	for b, sec := range cover {
		left[b] = sec
	}
	for _, a := range rows {
		// Work during a meeting is the meeting; agent time is not touched.
		inMeeting := 0
		wall := a.wall()
		if wall > 0 && left[a.bucket] > 0 {
			inMeeting = min(wall, left[a.bucket])
			left[a.bucket] -= inMeeting
		}
		if rest := wall - inMeeting; rest > 0 && oooLeft[a.bucket] > 0 {
			worked := min(rest, oooLeft[a.bucket])
			oooLeft[a.bucket] -= worked
			if repo == "" {
				rep.Overview.WorkedOOOSec += worked
			}
		}
		if repo != "" && a.repo != repo {
			continue
		}
		rep.Overview.TypedSec += a.typed
		rep.Overview.ViewedSec += a.viewed
		rep.Overview.AgentSec += a.agent
		rep.Overview.OverlapSec += inMeeting
		rep.Overview.Prompts += a.prompts
		rep.Overview.ToolCalls += a.toolCalls
		at := time.Unix(a.bucket*60, 0).In(from.Location())
		day := at.Format("2006-01-02")
		d := days[day]
		if d == nil {
			d = &DayStat{Day: day}
			days[day] = d
		}
		d.TypedSec += a.typed
		d.ViewedSec += a.viewed
		d.AgentSec += a.agent
		if a.history {
			rep.Overview.HistorySec += a.wall()
			d.HistorySec += a.wall()
		}
		h, w := &hours[at.Hour()], &weekdays[at.Weekday()]
		h.TypedSec += a.typed
		h.ViewedSec += a.viewed
		h.AgentSec += a.agent
		w.TypedSec += a.typed
		w.ViewedSec += a.viewed
		w.AgentSec += a.agent
		rs := repos[a.repo]
		if rs == nil {
			rs = &RepoStat{Repo: a.repo}
			repos[a.repo] = rs
		}
		rs.TypedSec += a.typed
		rs.ViewedSec += a.viewed
		rs.AgentSec += a.agent
		rs.OverlapSec += inMeeting
		if repoDay[a.repo] == nil {
			repoDay[a.repo] = map[string]int{}
		}
		if active[a.repo] == nil {
			active[a.repo] = map[string][]int64{}
		}
		repoDay[a.repo][day] += a.wall() - inMeeting
		if a.wall() > 0 {
			active[a.repo][day] = append(active[a.repo][day], a.bucket)
		}
		if a.branch != "" {
			k := [2]string{a.repo, a.branch}
			bs := branches[k]
			if bs == nil {
				bs = &BranchStat{Repo: a.repo, Branch: a.branch}
				branches[k] = bs
			}
			bs.TypedSec += a.typed
			bs.ViewedSec += a.viewed
			bs.AgentSec += a.agent
		}
		if a.pr > 0 {
			k := prKey{a.repo, a.pr}
			ps := prs[k]
			if ps == nil {
				ps = &PRStat{Repo: a.repo, Number: a.pr, Branch: a.branch}
				if m, ok := prMeta[k]; ok {
					ps.URL = m.PRURL
					if m.PRHead != "" {
						ps.Branch = m.PRHead
					}
				}
				prs[k] = ps
			}
			ps.TypedSec += a.typed
			ps.ViewedSec += a.viewed
			ps.AgentSec += a.agent
		}
		if a.git {
			continue // commits are not conversations or agent work
		}
		ag := agents[a.tool]
		if ag == nil {
			ag = &AgentStat{Tool: a.tool, Spend: "unavailable"}
			agents[a.tool] = ag
		}
		ag.AgentSec += a.agent
		ag.Prompts += a.prompts
		ag.ToolCalls += a.toolCalls
		ss := sessions[a.session]
		if ss == nil {
			ss = &SessionStat{SessionID: a.session, Repo: a.repo, Tool: a.tool, History: a.history && !a.linked}
			sessions[a.session] = ss
		} else if !a.history || a.linked {
			ss.History = false
		}
		ss.Prompts += a.prompts
		ss.ToolCalls += a.toolCalls
		if a.branch != "" {
			ss.Branch = a.branch
		}
		if a.pr > 0 {
			ss.PRNumber = a.pr
		}
		ss.TypedSec += a.typed
		ss.ViewedSec += a.viewed
		ss.AgentSec += a.agent
	}
	fillIdleGaps(repoDay, active, idle, func(b int64) int { return cover[b] })
	oooDay := map[string]int{}
	if repo == "" {
		for b, sec := range oooLeft {
			if sec <= 0 {
				continue
			}
			day := time.Unix(b*60, 0).In(from.Location()).Format("2006-01-02")
			oooDay[day] += sec
			rep.Overview.OOOSec += sec
		}
		for day, sec := range oooDay {
			d := days[day]
			if d == nil {
				d = &DayStat{Day: day}
				days[day] = d
			}
			d.OOOSec = sec
		}
	}
	rep.Categories = categories(repoDay, meetRepo, catMeet, rep.Overview.OOOSec, cfg.TimesheetCategories)
	rep.Spend = usage.Summarize(events, cfg, from)
	spent := map[string]*int64{}
	unpriced := map[string]map[string]bool{}
	for _, e := range events {
		if e.At.Before(from) || !e.At.Before(to) {
			continue
		}
		ag := agents[e.Tool]
		if ag == nil {
			ag = &AgentStat{Tool: e.Tool, Spend: "unavailable"}
			agents[e.Tool] = ag
		}
		var in, out, cached int64
		if e.InputTokens != nil {
			in = *e.InputTokens
		}
		if e.OutputTokens != nil {
			out = *e.OutputTokens
		}
		if e.CachedTokens != nil {
			cached = *e.CachedTokens
		}
		ag.TotalTokens += in + out + cached
		cost := e.CostMicros
		if cost == nil && e.InputTokens != nil {
			if micros, _, ok := prices.Price(e.Tool, e.Model, in, out, cached); ok {
				cost = &micros
			} else if micros, ok, missing := priceRow(pricing.MustDefault(), e); ok {
				cost = &micros
			} else if missing != "" && in+out+cached > 0 {
				if unpriced[e.Tool] == nil {
					unpriced[e.Tool] = map[string]bool{}
				}
				unpriced[e.Tool][missing] = true
			}
		}
		if cost != nil {
			if spent[e.Tool] == nil {
				spent[e.Tool] = new(int64)
			}
			*spent[e.Tool] += *cost
		}
	}
	for tool, micros := range spent {
		agents[tool].Spend = usage.Dollars(*micros)
	}
	for tool, models := range unpriced {
		agents[tool].UnpricedModels = sortedKeys(models)
		agents[tool].LowerBound = spent[tool] != nil
	}
	for _, d := range days {
		rep.Time = append(rep.Time, *d)
	}
	sort.Slice(rep.Time, func(i, j int) bool { return rep.Time[i].Day < rep.Time[j].Day })
	for _, r := range repos {
		rep.Repos = append(rep.Repos, *r)
	}
	sort.Slice(rep.Repos, func(i, j int) bool { return rep.Repos[i].Repo < rep.Repos[j].Repo })
	for _, a := range agents {
		if a.Tool == "" {
			continue
		}
		rep.Agents = append(rep.Agents, *a)
	}
	sort.Slice(rep.Agents, func(i, j int) bool { return rep.Agents[i].Tool < rep.Agents[j].Tool })
	for _, s := range sessions {
		rep.Sessions = append(rep.Sessions, *s)
	}
	sort.Slice(rep.Sessions, func(i, j int) bool { return rep.Sessions[i].SessionID < rep.Sessions[j].SessionID })
	if rep.Time == nil {
		rep.Time = []DayStat{}
	}
	if rep.Repos == nil {
		rep.Repos = []RepoStat{}
	}
	if rep.Agents == nil {
		rep.Agents = []AgentStat{}
	}
	if rep.Sessions == nil {
		rep.Sessions = []SessionStat{}
	}
	rep.Branches = make([]BranchStat, 0, len(branches))
	for _, b := range branches {
		rep.Branches = append(rep.Branches, *b)
	}
	sort.Slice(rep.Branches, func(i, j int) bool {
		a, b := rep.Branches[i], rep.Branches[j]
		if ta, tb := a.TypedSec+a.AgentSec, b.TypedSec+b.AgentSec; ta != tb {
			return ta > tb
		}
		return a.Repo+"\x00"+a.Branch < b.Repo+"\x00"+b.Branch
	})
	// Pull requests recorded by the daemon also count when they have no time in
	// the window, as long as GitHub dates them inside it. The newest record for
	// a PR wins when several sessions saw it.
	recorded, err := st.AllPRs()
	if err != nil {
		return Report{}, err
	}
	latest := map[prKey]store.SessionPR{}
	for sid, list := range recorded {
		s, ok := sessByID[sid]
		if !ok || s.Repo == "" || (repo != "" && s.Repo != repo) {
			continue
		}
		for _, pr := range list {
			k := prKey{s.Repo, pr.Number}
			if cur, ok := latest[k]; !ok || pr.UpdatedAt.After(cur.UpdatedAt) {
				latest[k] = pr
			}
		}
	}
	for k, pr := range latest {
		if prs[k] == nil {
			if !inWindow(from, to, pr.CreatedAt, pr.MergedAt, pr.ClosedAt, pr.UpdatedAt) {
				continue
			}
			prs[k] = &PRStat{Repo: k.repo, Number: k.n}
			if m, ok := prMeta[k]; ok {
				prs[k].URL = m.PRURL
			}
		}
		prs[k].applyRecord(pr)
	}
	rep.PullRequests = make([]PRStat, 0, len(prs))
	for _, p := range prs {
		rep.PullRequests = append(rep.PullRequests, *p)
	}
	sort.Slice(rep.PullRequests, func(i, j int) bool {
		a, b := rep.PullRequests[i], rep.PullRequests[j]
		if la, lb := a.lastActive(), b.lastActive(); !la.Equal(lb) {
			return la.After(lb)
		}
		if ta, tb := a.TypedSec+a.AgentSec, b.TypedSec+b.AgentSec; ta != tb {
			return ta > tb
		}
		return a.Repo < b.Repo || (a.Repo == b.Repo && a.Number < b.Number)
	})
	rep.Hours = hours[:]
	for h := range hours {
		rep.Hours[h].Hour = h
	}
	rep.Weekdays = weekdays[:]
	for d := range weekdays {
		rep.Weekdays[d].Weekday = d
		rep.Weekdays[d].Name = time.Weekday(d).String()
	}
	rep.HoursCSV = hoursCSV(rep, repoDay, oooDay)
	return rep, nil
}

type prKey struct {
	repo string
	n    int
}

// fillIdleGaps counts short pauses inside a work stretch as work: when two
// active minutes in the same repo and day are at most idleMin apart, the
// minutes between them are added.
func fillIdleGaps(repoDay map[string]map[string]int, active map[string]map[string][]int64, idleMin int, covered func(int64) int) {
	if idleMin <= 0 {
		return
	}
	for repo, days := range active {
		for day, buckets := range days {
			sort.Slice(buckets, func(i, j int) bool { return buckets[i] < buckets[j] })
			for i := 1; i < len(buckets); i++ {
				gap := buckets[i] - buckets[i-1] - 1
				if gap > 0 && gap <= int64(idleMin) {
					// Gap minutes inside a meeting are the meeting's.
					for b := buckets[i-1] + 1; b < buckets[i]; b++ {
						repoDay[repo][day] += 60 - covered(b)
					}
				}
			}
		}
	}
}

func hoursCSV(rep Report, repoDay map[string]map[string]int, oooDay map[string]int) string {
	days := make([]string, 0, len(rep.Time))
	for _, d := range rep.Time {
		days = append(days, d.Day)
	}
	var b strings.Builder
	w := csv.NewWriter(&b)
	_ = w.Write(append([]string{"repo"}, days...))
	for _, r := range rep.Repos {
		row := []string{r.Repo}
		for _, day := range days {
			row = append(row, FormatSec(repoDay[r.Repo][day]))
		}
		_ = w.Write(row)
	}
	if len(oooDay) > 0 {
		row := []string{"(out of office)"}
		for _, day := range days {
			row = append(row, FormatSec(oooDay[day]))
		}
		_ = w.Write(row)
	}
	w.Flush()
	return b.String()
}

// meetingCategory is the category a meeting is reported under: its own, else
// its repo's, else the catch-all.
func meetingCategory(m store.Meeting, repoCategory map[string]string) string {
	if m.Category != "" {
		return m.Category
	}
	if c, ok := repoCategory[m.Repo]; ok && m.Repo != "" {
		return c
	}
	return NoCategory
}

// categories groups work, meetings and out of office by timesheet category,
// largest first. Work is each repo's hours without its meeting time.
func categories(repoDay map[string]map[string]int, meetRepo map[string]int, catMeet map[string]int, ooo int, repoCategory map[string]string) []CategoryStat {
	rows := map[string]*CategoryStat{}
	get := func(name string) *CategoryStat {
		if rows[name] == nil {
			rows[name] = &CategoryStat{Category: name}
		}
		return rows[name]
	}
	for repo, perDay := range repoDay {
		work := -meetRepo[repo]
		for _, sec := range perDay {
			work += sec
		}
		if work <= 0 {
			continue
		}
		name := repo
		if c, ok := repoCategory[repo]; ok {
			name = c
		}
		get(name).WorkSec += work
	}
	for name, sec := range catMeet {
		get(name).MeetingSec += sec
	}
	if ooo > 0 {
		get(OOOCategory).OOOSec += ooo
	}
	out := make([]CategoryStat, 0, len(rows))
	for _, r := range rows {
		r.TotalSec = r.WorkSec + r.MeetingSec + r.OOOSec
		if r.TotalSec > 0 {
			out = append(out, *r)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].TotalSec != out[j].TotalSec {
			return out[i].TotalSec > out[j].TotalSec
		}
		return out[i].Category < out[j].Category
	})
	return out
}

// FormatSec renders seconds as H:MM:SS without rounding.
func FormatSec(sec int) string {
	if sec < 0 {
		sec = 0
	}
	h := sec / 3600
	m := (sec % 3600) / 60
	s := sec % 60
	return fmt.Sprintf("%d:%02d:%02d", h, m, s)
}
