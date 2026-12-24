package cloudsync

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nickreck/guild/internal/chat"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/work"
)

// The record bodies this machine sends. Their JSON keys are the wire contract the Mac and iOS
// apps decode; each is a snapshot of the item, never a local path, a secret or a Keychain value
// (every string goes through clean before it is sent).

// WorkBody is the body of a work record: a commission.
type WorkBody struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Objective string `json:"objective"`
	RepoSlug  string `json:"repo_slug"`
	// Kind is "commission"; errands are sessions, sent as session records with no work_id.
	Kind      string         `json:"kind"`
	Phase     string         `json:"phase"`
	Status    string         `json:"status"`
	SpendUSD  float64        `json:"spend_usd"`
	Autonomy  int            `json:"autonomy"`
	Plan      *PlanBody      `json:"plan"`
	Questions []QuestionBody `json:"questions"`
	Entries   []EntryBody    `json:"entries"`
	UpdatedAt time.Time      `json:"updated_at"`
	// Paused is set while the commission is paused, closed or not.
	Paused bool `json:"paused"`
	// Pieces are the pieces of the newest plan graph, in its order, at most MaxListed. PiecesDone
	// (merged or skipped) and PiecesTotal count the pieces being built.
	Pieces      []PieceBody `json:"pieces"`
	PiecesDone  int         `json:"pieces_done"`
	PiecesTotal int         `json:"pieces_total"`
	// CapUSD is the cost cap in force, the item's own or the setting's; 0 is no cap.
	CapUSD float64 `json:"cap_usd"`
	// PullRequest is the commission's pull request, nil until one is opened.
	PullRequest *PullRequestBody `json:"pull_request"`
	// Overlaps are the other open work of the repo that changes the same files, at most MaxListed.
	Overlaps []OverlapBody `json:"overlaps"`
	// Consults are the builders' questions the master has not answered, at most MaxListed.
	Consults []ConsultBody `json:"consults"`
	// Health is what the Mac's orchestrator counts of how the commission is going.
	Health work.Health `json:"health"`
	// PlanWaiting is the plan version waiting for the owner's approval, 0 for none.
	PlanWaiting int `json:"plan_waiting"`
	// BudgetWaiting is the budget approval waiting for the owner, nil for none. work.approve and
	// work.reject answer it by its version, as they answer a plan.
	BudgetWaiting *BudgetBody `json:"budget_waiting"`
	// FinalReport is the master's closing report, nil until the commission is delivered.
	FinalReport *ReportBody `json:"final_report"`
	// Agents are the commission's sessions, open or closed, at most MaxListed.
	Agents []AgentBody `json:"agents"`
	// Bugs are the bugs found in the commission, newest first, at most MaxListed.
	Bugs []BugBody `json:"bugs"`
	// Dials are the commission's eight resolved job dials, as GET /v1/work/{id} gives them in
	// policy.dials; the phone tells a fine-tuned commission from its preset by comparing them.
	Dials work.Dials `json:"dials"`
}

// MaxListed is how many pieces, overlaps, consults, agents and bugs a work body lists at most, so
// a long-running commission stays well under the cloud's 1 MiB.
const MaxListed = 50

// PieceBody is one piece of a commission's plan. State is the piece's status (planned, building,
// merged...); Model is what its builder runs on; DependsOn are the ids of the pieces it waits for,
// at most MaxListed, an empty array when none.
type PieceBody struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	State     string   `json:"state"`
	Model     string   `json:"model"`
	CostUSD   float64  `json:"cost_usd"`
	DependsOn []string `json:"depends_on"`
}

// PullRequestBody is a commission's pull request. Checks is its CI as the Mac last read it
// (passing, failing, pending or none), empty before the first read. Draft is GitHub's draft flag
// as last read, false before the first read; MergeWaiting says the owner's merge waits on GitHub,
// from whichever device asked; MendRunning says a Mend run is working on it.
type PullRequestBody struct {
	URL          string `json:"url"`
	Number       int    `json:"number"`
	State        string `json:"state"`
	Checks       string `json:"checks"`
	Draft        bool   `json:"draft"`
	MergeWaiting bool   `json:"merge_waiting"`
	MendRunning  bool   `json:"mend_running"`
}

// PullRequestState is what the Mac's pull request page shows of a commission's pull request beyond
// the ledger: its project, its CI and draft flag as the watcher last read them, the owner's waiting
// merge and an open Mend run.
type PullRequestState struct {
	// Repo is the project of the pull request, as the commission's pieces name it ("" the main one).
	Repo         string
	CI           string
	Draft        bool
	MergeWaiting bool
	MendRunning  bool
}

// OverlapBody is other work of the repo that meets a commission: its title, whether it is a
// commission or an errand, and the files both change.
type OverlapBody struct {
	Name  string   `json:"name"`
	Kind  string   `json:"kind"`
	Files []string `json:"files"`
}

// ConsultBody is a builder's question to the master; Kind is the consult's kind (ambiguity,
// blocker...), Entry its ledger entry.
type ConsultBody struct {
	Entry    int64  `json:"entry"`
	Kind     string `json:"kind"`
	Question string `json:"question"`
}

// Budget approval kinds: the worker starting over the budget warning, or the cost cap reached.
const (
	BudgetStart = "start"
	BudgetCap   = "cap"
)

// BudgetBody is a budget approval waiting for the owner. CapUSD is the cap reached (0 for a start).
type BudgetBody struct {
	Version int     `json:"version"`
	Kind    string  `json:"kind"`
	CapUSD  float64 `json:"cap_usd"`
}

// BugBody is a bug found in a commission. State is its status (open, fixing, awaiting_deploy,
// fixed, wont_fix or duplicate); Severity (low to critical) and Impact, who it hits (one, some or
// everyone), are empty until triage or the owner sets them. FixKindSuggested is triage's way to fix
// it (errand or commission), empty for none. DeployedAt is when its fix deployed, nil until then.
type BugBody struct {
	ID               string     `json:"id"`
	Title            string     `json:"title"`
	Description      string     `json:"description"`
	State            string     `json:"state"`
	Severity         string     `json:"severity"`
	Impact           string     `json:"impact"`
	FixKindSuggested string     `json:"fix_kind_suggested"`
	CreatedAt        time.Time  `json:"created_at"`
	DeployedAt       *time.Time `json:"deployed_at"`
}

// ReportBody is the master's closing report of a delivered commission.
type ReportBody struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}

// AgentBody is one session of a commission: the master, a builder or a reviewer.
type AgentBody struct {
	SessionID string `json:"session_id"`
	Role      string `json:"role"`
	Name      string `json:"name"`
	Model     string `json:"model"`
}

// KindCommission is the work body kind of a commission.
const KindCommission = "commission"

// Work statuses.
const (
	StatusOpen   = "open"
	StatusPaused = "paused"
	StatusClosed = "closed"
)

// PlanBody is a work item's newest plan.
type PlanBody struct {
	Version int    `json:"version"`
	Body    string `json:"body"`
}

// QuestionBody is one open question to the owner. Entry is the ledger entry a work.answer names;
// an answer to it is keyed by Text.
type QuestionBody struct {
	Entry   int64    `json:"entry"`
	Text    string   `json:"text"`
	Context string   `json:"context"`
	Options []string `json:"options"`
	Class   string   `json:"class"`
}

// EntryBody is one ledger entry. Data is the part of its structured data the apps word the entry
// by (see entryData), left out when there is none: the rest can hold local paths or free text.
type EntryBody struct {
	ID       int64          `json:"id"`
	At       time.Time      `json:"at"`
	Kind     string         `json:"kind"`
	FromRole string         `json:"from_role"`
	ToRole   string         `json:"to_role"`
	Title    string         `json:"title"`
	Class    string         `json:"class"`
	Body     string         `json:"body"`
	Data     map[string]any `json:"data,omitempty"`
}

// entryFlags are the keys of an entry's data a body copies when they hold a bool or a number.
var entryFlags = []string{"approved", "auto", "paused", "closed", "completion", "you_decide", "cost_cap", "mirrored",
	"refreshed", "done", "pr_ended", "version"}

// entryWords are the keys of an entry's data a body copies when they hold one of the listed words.
var entryWords = map[string][]string{
	"kind": append([]string{"handoff", "plan_revision", "budget", "loop_guard", "session_closed", "piece_blocked",
		"piece_failed", "merge_conflict", "pr_failed", "pr"}, work.ConsultKinds...),
	"checkpoint_kind": {"finding", "hypothesis", "risk", "alternative", "decision", "direction", "shape", "cost_cap", "completion"},
	"disposition":     {string(work.Decide), string(work.Inform), string(work.Ask)},
	"state":           {store.PlanCurrent, store.PlanProposed, store.PlanSuperseded, store.PlanRejected},
}

// entryData is the allow-listed copy of an entry's data: the flags that hold a bool or a number and
// the words that are one of their listed values. No text is copied, so no path or secret can leave;
// nil when nothing is left.
func entryData(data map[string]any) map[string]any {
	out := map[string]any{}
	for _, k := range entryFlags {
		switch v := data[k].(type) {
		case bool, int, int64, float64:
			out[k] = v
		}
	}
	for k, allowed := range entryWords {
		if v, ok := data[k].(string); ok && slices.Contains(allowed, v) {
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// SessionBody is the body of a session record: an errand, or a session of a commission.
type SessionBody struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Status    string    `json:"status"`
	Agent     string    `json:"agent"`
	Model     string    `json:"model"`
	WorkID    string    `json:"work_id"`
	UpdatedAt time.Time `json:"updated_at"`
	// PendingPermissions are the tool calls the running session waits to have allowed or denied,
	// [] when it waits on none.
	PendingPermissions []PermissionBody `json:"pending_permissions"`
	// CostUSD is what the session has cost at list prices.
	CostUSD float64 `json:"cost_usd"`
	// ContextLeftPct is how much of the context window is left, 0 to 100; null when the running
	// agent has not said (or the session is not running).
	ContextLeftPct *int `json:"context_left_pct"`
	// Branch is the branch the session works on, empty for none.
	Branch string `json:"branch"`
	// PRURL and PRState are the session's pull request, empty before it opens one.
	PRURL   string `json:"pr_url"`
	PRState string `json:"pr_state"`
	// Closed is set once the session is closed: it then stays published, read-only.
	Closed bool `json:"closed"`
	// PermissionMode is how the running agent decides whether to ask before a tool runs, empty
	// when it is not running.
	PermissionMode string `json:"permission_mode"`
}

// PermissionBody is a tool call waiting to be allowed or denied, which a chat.permission answers
// by ID. What the tool would be given is never sent, only the summary of it.
type PermissionBody struct {
	ID      string `json:"id"`
	Tool    string `json:"tool"`
	Summary string `json:"summary"`
}

// cleanedThenCut is the body with the summary of each permission cleaned and cut as a tool call's
// is in a chat message: a program wrote it.
func (b SessionBody) cleanedThenCut(s scrubber) any {
	b.PendingPermissions = cutEach(b.PendingPermissions, func(p PermissionBody) PermissionBody {
		p.Summary = s.cleanThenCut(p.Summary, toolCut)
		return p
	})
	return b
}

// TodoBody is the body of a todo record.
type TodoBody struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Notes     string    `json:"notes"`
	Done      bool      `json:"done"`
	WorkID    string    `json:"work_id"`
	SessionID string    `json:"session_id"`
	IssueURL  string    `json:"issue_url"`
	UpdatedAt time.Time `json:"updated_at"`
}

// RecentEntries is how many of a work item's newest ledger entries its body carries.
const RecentEntries = 50

// How the texts of a work body are cut, so a long ledger stays well under the cloud's 1 MiB. A
// name (a piece's title, an agent's, a file) reads as one short line. A bug's description is cut
// shorter than an entry: a commission lists up to MaxListed of them.
var (
	entryCut    = cut{bytes: 4000}
	bugCut      = cut{bytes: 1000}
	planCut     = cut{bytes: 200_000}
	questionCut = cut{bytes: 1000}
	nameCut     = cut{bytes: maxChatSummary, line: true}
)

// WorkWith is what a work body is made of: the item, its newest plan (nil before the first), its
// open owner items, its newest entries (oldest first) and what it has cost so far, with what the
// Mac's commission page shows of it.
type WorkWith struct {
	Work     store.Work
	Plan     *store.WorkPlan
	Open     []store.WorkEntry
	Recent   []store.WorkEntry
	SpendUSD float64
	// CapUSD is the cost cap in force, 0 for none.
	CapUSD float64
	// Pieces are the newest graph's pieces with what their builders cost; PiecesDone and
	// PiecesTotal count the pieces being built.
	Pieces      []work.PieceView
	PiecesDone  int
	PiecesTotal int
	// Deliverables are the commission's pull requests, its own first; PR is the state of the one
	// published, its own in PR.Repo.
	Deliverables []work.Deliverable
	PR           PullRequestState
	Overlaps     []work.Overlap
	// Consults are the open consults, Sessions every session of the commission.
	Consults []store.WorkEntry
	Sessions []store.Session
	Health   work.Health
	// Report is the master's closing report, empty before it completes the work.
	Report string
	// Bugs are the bugs found in the commission, newest first.
	Bugs []store.Bug
}

// NewWorkBody makes the body of a commission in the repo slug. The plan and each entry are kept
// whole: clean cuts them once they are cleaned.
func NewWorkBody(slug string, in WorkWith) WorkBody {
	w := in.Work
	b := WorkBody{ID: w.ID, Title: w.Title, Objective: w.Objective, RepoSlug: slug, Kind: KindCommission, Phase: w.Phase,
		Status: workStatus(w), SpendUSD: in.SpendUSD, Autonomy: w.Autonomy, Questions: []QuestionBody{}, Entries: []EntryBody{},
		UpdatedAt: w.UpdatedAt, Paused: w.Paused, PiecesDone: in.PiecesDone, PiecesTotal: in.PiecesTotal, CapUSD: in.CapUSD,
		PullRequest: pullRequestOf(in.Deliverables, in.PR), Health: in.Health, Pieces: []PieceBody{}, Overlaps: []OverlapBody{},
		Consults: []ConsultBody{}, Agents: []AgentBody{}, Bugs: []BugBody{}, Dials: work.ParsePolicy(w.PolicyJSON, w.Autonomy).Dials}
	if in.Plan != nil {
		b.Plan = &PlanBody{Version: in.Plan.Version, Body: in.Plan.Body}
	}
	for _, e := range in.Open {
		switch e.Kind {
		case work.KindOwnerQuestion:
			b.Questions = append(b.Questions, questionsOf(e)...)
		case work.KindApprovalRequest:
			b.notePendingApproval(e)
		}
	}
	for _, e := range in.Recent {
		b.Entries = append(b.Entries, EntryBody{ID: e.ID, At: e.At, Kind: e.Kind, FromRole: e.FromRole, ToRole: e.ToRole,
			Title: e.Title, Class: e.Class, Body: e.Body, Data: entryData(e.Data)})
	}
	for _, p := range firstListed(in.Pieces) {
		b.Pieces = append(b.Pieces, PieceBody{ID: p.ID, Title: p.Title, State: p.Status, Model: p.Model, CostUSD: p.CostUSD,
			DependsOn: append([]string{}, firstListed(p.DependsOn)...)})
	}
	for _, o := range firstListed(in.Overlaps) {
		b.Overlaps = append(b.Overlaps, OverlapBody{Name: o.Title, Kind: o.Kind, Files: slices.Clone(o.Paths)})
	}
	for _, c := range firstListed(in.Consults) {
		b.Consults = append(b.Consults, consultOf(c))
	}
	for _, s := range firstListed(in.Sessions) {
		b.Agents = append(b.Agents, AgentBody{SessionID: s.ID, Role: s.Role, Name: s.Name, Model: s.Model})
	}
	for _, bug := range firstListed(in.Bugs) {
		b.Bugs = append(b.Bugs, BugBody{ID: bug.ID, Title: bug.Title, Description: bug.Description, State: bug.Status,
			Severity: bug.Severity, Impact: bug.Impact, FixKindSuggested: bug.TriageKind, CreatedAt: bug.CreatedAt, DeployedAt: bug.DeployedAt})
	}
	if strings.TrimSpace(in.Report) != "" {
		b.FinalReport = &ReportBody{Title: w.Title, Body: in.Report}
	}
	return b
}

// firstListed is at most the first MaxListed of list.
func firstListed[T any](list []T) []T {
	return list[:min(len(list), MaxListed)]
}

// notePendingApproval sets what an open approval request waits on: a budget (the worker starting
// over the budget warning, or the cost cap reached) or a plan version.
func (b *WorkBody) notePendingApproval(e store.WorkEntry) {
	version, _ := e.Data["version"].(float64)
	if !work.IsBudgetRequest(e) {
		b.PlanWaiting = int(version)
		return
	}
	budget := &BudgetBody{Version: int(version), Kind: BudgetStart}
	if work.IsCostCapRequest(e) {
		budget.Kind = BudgetCap
		budget.CapUSD, _ = e.Data["cap_usd"].(float64)
	}
	b.BudgetWaiting = budget
}

// pullRequestOf is the first pull request of the deliverables in project st.Repo, in the state st;
// nil when there is none.
func pullRequestOf(deliverables []work.Deliverable, st PullRequestState) *PullRequestBody {
	for _, d := range deliverables {
		if d.Kind == "pr" && d.Repo == st.Repo {
			return &PullRequestBody{URL: d.URL, Number: d.Number, State: d.State, Checks: st.CI, Draft: st.Draft,
				MergeWaiting: st.MergeWaiting, MendRunning: st.MendRunning}
		}
	}
	return nil
}

// consultOf is an open consult: the question the builder asked, else the entry's body.
func consultOf(e store.WorkEntry) ConsultBody {
	kind, _ := e.Data["kind"].(string)
	question, _ := e.Data["question"].(string)
	if strings.TrimSpace(question) == "" {
		question = e.Body
	}
	return ConsultBody{Entry: e.ID, Kind: kind, Question: question}
}

// cleanedThenCut is the body with its plan, the bodies of its entries and every text the
// commission page names cleaned and cut.
func (b WorkBody) cleanedThenCut(s scrubber) any {
	if b.Plan != nil {
		plan := *b.Plan
		plan.Body = s.cleanThenCut(plan.Body, planCut)
		b.Plan = &plan
	}
	b.Entries = cutEach(b.Entries, func(e EntryBody) EntryBody {
		e.Body = s.cleanThenCut(e.Body, entryCut)
		return e
	})
	b.Pieces = cutEach(b.Pieces, func(p PieceBody) PieceBody {
		p.Title, p.Model = s.cleanThenCut(p.Title, nameCut), s.cleanThenCut(p.Model, nameCut)
		return p
	})
	b.Overlaps = cutEach(b.Overlaps, func(o OverlapBody) OverlapBody {
		o.Name = s.cleanThenCut(o.Name, nameCut)
		o.Files = cutEach(o.Files, func(f string) string { return s.cleanThenCut(f, nameCut) })
		return o
	})
	b.Consults = cutEach(b.Consults, func(c ConsultBody) ConsultBody {
		c.Question = s.cleanThenCut(c.Question, questionCut)
		return c
	})
	b.Agents = cutEach(b.Agents, func(a AgentBody) AgentBody {
		a.Name, a.Model = s.cleanThenCut(a.Name, nameCut), s.cleanThenCut(a.Model, nameCut)
		return a
	})
	b.Bugs = cutEach(b.Bugs, func(bug BugBody) BugBody {
		bug.Title, bug.Description = s.cleanThenCut(bug.Title, nameCut), s.cleanThenCut(bug.Description, bugCut)
		return bug
	})
	if b.FinalReport != nil {
		b.FinalReport = &ReportBody{Title: s.cleanThenCut(b.FinalReport.Title, nameCut), Body: s.cleanThenCut(b.FinalReport.Body, entryCut)}
	}
	return b
}

// cutEach is a copy of list with f applied to each item, so the body it came from is left as it was.
func cutEach[T any](list []T, f func(T) T) []T {
	out := make([]T, len(list))
	for i, v := range list {
		out[i] = f(v)
	}
	return out
}

func workStatus(w store.Work) string {
	switch {
	case w.Closed:
		return StatusClosed
	case w.Paused:
		return StatusPaused
	}
	return StatusOpen
}

// questionsOf lists an owner question's sub-questions, each with its option labels. A question
// stored without sub-questions is one, its text the entry's.
func questionsOf(e store.WorkEntry) []QuestionBody {
	context, _ := e.Data["context"].(string)
	var out []QuestionBody
	list, _ := e.Data["questions"].([]any)
	for _, item := range list {
		q, ok := item.(map[string]any)
		if !ok {
			continue
		}
		text, _ := q["question"].(string)
		if strings.TrimSpace(text) == "" {
			continue
		}
		out = append(out, QuestionBody{Entry: e.ID, Text: text, Context: context, Options: optionLabels(q["options"]), Class: e.Class})
	}
	if len(out) == 0 {
		text := e.Body
		if strings.TrimSpace(text) == "" {
			text = e.Title
		}
		out = append(out, QuestionBody{Entry: e.ID, Text: text, Context: context, Options: []string{}, Class: e.Class})
	}
	return out
}

// optionLabels reads the labels of a question's options, stored as strings or {label, description}.
func optionLabels(v any) []string {
	out := []string{}
	list, _ := v.([]any)
	for _, o := range list {
		switch t := o.(type) {
		case string:
			out = append(out, t)
		case map[string]any:
			if l, ok := t["label"]; ok {
				out = append(out, fmt.Sprint(l))
			}
		}
	}
	return out
}

// SessionWith is what a session body is made of: the session, its chat as it is now (the running
// chat's snapshot, else the saved thread), what it has cost and the branch it works on.
type SessionWith struct {
	Session store.Session
	Chat    chat.Snapshot
	CostUSD float64
	Branch  string
}

// NewSessionBody makes the body of a session. A permission that asks the owner questions (Claude's
// AskUserQuestion) is left out: it is answered on the Mac, with answers rather than allow or deny.
// Each summary is kept whole: clean cuts it once it is cleaned.
func NewSessionBody(in SessionWith) SessionBody {
	s := in.Session
	b := SessionBody{ID: s.ID, Name: s.Name, Status: s.Status, Agent: s.Tool, Model: s.Model, WorkID: s.WorkID, UpdatedAt: s.StateAt,
		PendingPermissions: []PermissionBody{}, CostUSD: in.CostUSD, ContextLeftPct: contextLeft(in.Chat), Branch: in.Branch,
		PRURL: s.PRURL, PRState: s.PRState, Closed: s.Closed, PermissionMode: in.Chat.PermissionMode}
	for _, p := range in.Chat.Permissions {
		if len(p.Questions) == 0 {
			b.PendingPermissions = append(b.PendingPermissions, PermissionBody{ID: p.ID, Tool: p.Tool, Summary: p.Summary})
		}
	}
	return b
}

// contextLeft is the share of the chat's context window still free, in percent, as the Mac's
// session header shows it; nil when the agent has not said how large its window is.
func contextLeft(c chat.Snapshot) *int {
	if c.ContextWindow <= 0 {
		return nil
	}
	used := min(1, max(0, float64(c.Context)/float64(c.ContextWindow)))
	left := int(math.Round((1 - used) * 100))
	return &left
}

// NewTodoBody makes the body of a todo. A todo keeps no edit time, so updated_at is when it was
// finished, else when it was made.
func NewTodoBody(t store.Todo) TodoBody {
	updated := t.CreatedAt
	if t.DoneAt.After(updated) {
		updated = t.DoneAt
	}
	return TodoBody{ID: t.ID, Title: t.Title, Notes: t.Notes, Done: t.Done, WorkID: t.WorkID, SessionID: t.SessionID,
		IssueURL: t.IssueURL, UpdatedAt: updated}
}

// truncate cuts s to at most n bytes, on a rune boundary, marking the cut.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}
