package cloudsync

import (
	"fmt"
	"strings"
	"time"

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

// EntryBody is one ledger entry, without its structured data (which can hold local paths).
type EntryBody struct {
	ID       int64     `json:"id"`
	At       time.Time `json:"at"`
	Kind     string    `json:"kind"`
	FromRole string    `json:"from_role"`
	ToRole   string    `json:"to_role"`
	Title    string    `json:"title"`
	Class    string    `json:"class"`
	Body     string    `json:"body"`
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
	waiting := make([]PermissionBody, len(b.PendingPermissions))
	for i, p := range b.PendingPermissions {
		p.Summary = s.cleanThenCut(p.Summary, toolCut)
		waiting[i] = p
	}
	b.PendingPermissions = waiting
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

// How the texts of a work body are cut, so a long ledger stays well under the cloud's 1 MiB.
var (
	entryCut = cut{n: 4000}
	planCut  = cut{n: 200_000}
)

// WorkWith is what a work body is made of: the item, its newest plan (nil before the first), its
// open owner items, its newest entries (oldest first) and what it has cost so far.
type WorkWith struct {
	Work     store.Work
	Plan     *store.WorkPlan
	Open     []store.WorkEntry
	Recent   []store.WorkEntry
	SpendUSD float64
}

// NewWorkBody makes the body of a commission in the repo slug. The plan and each entry are kept
// whole: clean cuts them once they are cleaned.
func NewWorkBody(slug string, in WorkWith) WorkBody {
	w := in.Work
	b := WorkBody{ID: w.ID, Title: w.Title, Objective: w.Objective, RepoSlug: slug, Kind: KindCommission, Phase: w.Phase,
		Status: workStatus(w), SpendUSD: in.SpendUSD, Autonomy: w.Autonomy, Questions: []QuestionBody{}, Entries: []EntryBody{},
		UpdatedAt: w.UpdatedAt}
	if in.Plan != nil {
		b.Plan = &PlanBody{Version: in.Plan.Version, Body: in.Plan.Body}
	}
	for _, e := range in.Open {
		if e.Kind == work.KindOwnerQuestion {
			b.Questions = append(b.Questions, questionsOf(e)...)
		}
	}
	for _, e := range in.Recent {
		b.Entries = append(b.Entries, EntryBody{ID: e.ID, At: e.At, Kind: e.Kind, FromRole: e.FromRole, ToRole: e.ToRole,
			Title: e.Title, Class: e.Class, Body: e.Body})
	}
	return b
}

// cleanedThenCut is the body with its plan and the bodies of its entries cleaned and cut.
func (b WorkBody) cleanedThenCut(s scrubber) any {
	if b.Plan != nil {
		plan := *b.Plan
		plan.Body = s.cleanThenCut(plan.Body, planCut)
		b.Plan = &plan
	}
	entries := make([]EntryBody, len(b.Entries))
	for i, e := range b.Entries {
		e.Body = s.cleanThenCut(e.Body, entryCut)
		entries[i] = e
	}
	b.Entries = entries
	return b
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

// NewSessionBody makes the body of a session that waits on the permissions. A permission that asks
// the owner questions (Claude's AskUserQuestion) is left out: it is answered on the Mac, with
// answers rather than allow or deny. Each summary is kept whole: clean cuts it once it is cleaned.
func NewSessionBody(s store.Session, waiting []chat.Permission) SessionBody {
	b := SessionBody{ID: s.ID, Name: s.Name, Status: s.Status, Agent: s.Tool, Model: s.Model, WorkID: s.WorkID, UpdatedAt: s.StateAt,
		PendingPermissions: []PermissionBody{}}
	for _, p := range waiting {
		if len(p.Questions) == 0 {
			b.PendingPermissions = append(b.PendingPermissions, PermissionBody{ID: p.ID, Tool: p.Tool, Summary: p.Summary})
		}
	}
	return b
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

// truncate cuts s to at most n runes, marking the cut.
func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
