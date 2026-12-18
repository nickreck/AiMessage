package analytics

import (
	"fmt"
	"strconv"
	"time"

	"github.com/nickreck/aimessage/internal/status"
	"github.com/nickreck/aimessage/internal/store"
)

var gitMeasures = []Measure{
	{"events", "Git events", "count", false},
	{"commits", "Commits", "count", false},
	{"additions", "Lines added (commits)", "lines", false},
	{"deletions", "Lines removed (commits)", "lines", false},
	{"files", "Files changed (commits)", "count", false},
	{"prs_opened", "Pull requests opened", "count", false},
	{"prs_merged", "Pull requests merged", "count", false},
	{"prs_closed", "Pull requests closed without merging", "count", false},
	{"pr_additions", "Lines added (PRs opened)", "lines", false},
	{"pr_deletions", "Lines removed (PRs opened)", "lines", false},
	{"comments", "PR comments", "count", false},
	{"reviews", "PR reviews", "count", false},
	{"inline_comments", "Inline review comments", "count", false},
	{"issues_opened", "Issues opened", "count", false},
	{"issues_closed", "Issues closed", "count", false},
	{"net_lines", "Net lines (commits)", "lines", true},
	{"avg_commit_size", "Average lines changed per commit", "lines", true},
}

var gitDims = dims(Dim{"repo", "Repo", false}, Dim{"kind", "Kind of event", false}, Dim{"author", "Author", false},
	Dim{"agent", "Agent", false}, Dim{"session", "Session", false}, Dim{"branch", "Branch", false}, Dim{"pr", "Pull request", false})

// gitRows turns every commit, pull request step, comment and issue change in
// the window into one row stamped at the moment it happened, so any of them
// can be grouped by repo and day together. Commits and pull requests are the
// ones recorded against aimessage sessions; issues are the ones synced into
// to-dos (an issue counts as opened when it first synced).
func gitRows(st *store.Store, q Query) ([]frow, []string, error) {
	x, err := newSessionIndex(st)
	if err != nil {
		return nil, nil, err
	}
	commits, err := st.AllCommits()
	if err != nil {
		return nil, nil, err
	}
	prs, err := st.AllPRs()
	if err != nil {
		return nil, nil, err
	}
	todos, err := st.ListTodos("")
	if err != nil {
		return nil, nil, err
	}
	loc := q.From.Location()
	in := func(t time.Time) bool { return !t.IsZero() && !t.Before(q.From) && t.Before(q.To) }
	var rows []frow
	event := func(at time.Time, s store.Session, known bool, kind string) *frow {
		r := newRow()
		r.stamp(at.In(loc))
		if known {
			r.d["repo"], r.d["branch"], r.d["agent"] = s.Repo, s.Branch, s.Tool
			r.d["session"] = fmt.Sprintf("%s (%s)", s.Name, short(s.ID))
		}
		r.d["kind"] = kind
		r.add("events", 1)
		return r
	}
	for id, list := range commits {
		s, known := x.byID[id]
		for _, c := range list {
			if !in(c.At) {
				continue
			}
			r := event(c.At, s, known, "commit")
			r.d["author"] = c.Author
			r.add("commits", 1)
			r.add("additions", float64(c.Additions))
			r.add("deletions", float64(c.Deletions))
			r.add("files", float64(c.Files))
			rows = append(rows, *r)
		}
	}
	for id, list := range prs {
		s, known := x.byID[id]
		for _, p := range list {
			opened := p.CreatedAt
			if opened.IsZero() {
				opened = p.UpdatedAt
			}
			num := prLabel(p.Number)
			step := func(at time.Time, kind, measure string) {
				if !in(at) {
					return
				}
				r := event(at, s, known, kind)
				r.d["author"], r.d["pr"] = p.Author, num
				r.add(measure, 1)
				if kind == "pr opened" {
					r.add("pr_additions", float64(p.Additions))
					r.add("pr_deletions", float64(p.Deletions))
				}
				rows = append(rows, *r)
			}
			step(opened, "pr opened", "prs_opened")
			step(p.MergedAt, "pr merged", "prs_merged")
			if status.ParsePRState(p.State) == status.PRClosed {
				step(p.ClosedAt, "pr closed", "prs_closed")
			}
			for _, c := range p.Comments {
				if !in(c.At) {
					continue
				}
				r := event(c.At, s, known, "pr "+c.Kind)
				r.d["author"], r.d["pr"] = c.Author, num
				switch c.Kind {
				case "review":
					r.add("reviews", 1)
				case "inline":
					r.add("inline_comments", 1)
					r.add("comments", 1)
				default:
					r.add("comments", 1)
				}
				rows = append(rows, *r)
			}
		}
	}
	for _, t := range todos {
		if t.IssueNumber <= 0 {
			continue
		}
		num := "#" + strconv.Itoa(t.IssueNumber)
		issue := func(at time.Time, kind, measure string) {
			if !in(at) {
				return
			}
			r := event(at, store.Session{}, false, kind)
			r.d["repo"], r.d["pr"] = t.Repo, num
			r.add(measure, 1)
			rows = append(rows, *r)
		}
		issue(t.CreatedAt, "issue opened", "issues_opened")
		if t.IssueState == "CLOSED" {
			issue(t.DoneAt, "issue closed", "issues_closed")
		}
	}
	return rows, nil, nil
}
