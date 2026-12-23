package cloudsync

import (
	"encoding/json"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/nickreck/guild/internal/chat"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/work"
)

// keysOf marshals v and returns its top-level JSON keys, sorted.
func keysOf(t *testing.T, v any) []string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func wantKeys(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	sort.Strings(want)
	if !slices.Equal(got, want) {
		t.Errorf("%s keys %v, want exactly %v", what, got, want)
	}
}

var at = time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)

func sampleWork() WorkWith {
	q := store.WorkEntry{ID: 7, WorkID: "w1", At: at, Kind: work.KindOwnerQuestion, FromRole: "manager", ToRole: "owner", Title: "Which store?", Class: "design",
		Body: "Which store?", Data: map[string]any{"context": "We need one.", "questions": []any{
			map[string]any{"question": "Which store?", "options": []any{map[string]any{"label": "SQLite", "description": "local"}, map[string]any{"label": "Postgres"}}},
			map[string]any{"question": "When?", "options": []any{"now"}},
		}}}
	approval := store.WorkEntry{ID: 8, WorkID: "w1", At: at, Kind: work.KindApprovalRequest, Title: "Approve plan v2"}
	recent := []store.WorkEntry{
		{ID: 5, WorkID: "w1", At: at, Kind: "directive", FromRole: "owner", ToRole: "manager", Title: "Kickoff", Body: "go", ReplyTo: 1,
			Data: map[string]any{"attachments": []any{"/Users/a/.guild/state/x.png"}}},
		q,
	}
	return WorkWith{
		Work: store.Work{ID: "w1", Title: "Cloud", Repo: "app", Objective: "Sync it", Autonomy: 5, Phase: work.PhaseImplementing, UpdatedAt: at,
			PlanVersion: 2, ManagerSession: "s1", IntegrationWorktree: "/Users/a/.guild/worktrees/x"},
		Plan:     &store.WorkPlan{WorkID: "w1", Version: 2, Body: "# Plan"},
		Open:     []store.WorkEntry{q, approval},
		Recent:   recent,
		SpendUSD: 1.25,
	}
}

func TestWorkBodyKeys(t *testing.T) {
	b := NewWorkBody("acme/app", sampleWork())
	wantKeys(t, "work", keysOf(t, b), "id", "title", "objective", "repo_slug", "kind", "phase", "status", "spend_usd", "autonomy",
		"plan", "questions", "entries", "updated_at", "paused", "pieces", "pieces_done", "pieces_total", "cap_usd", "pull_request",
		"overlaps", "consults", "health", "plan_waiting", "budget_waiting", "final_report", "agents", "bugs", "dials")
	wantKeys(t, "plan", keysOf(t, b.Plan), "version", "body")
	wantKeys(t, "question", keysOf(t, b.Questions[0]), "entry", "text", "context", "options", "class")
	wantKeys(t, "entry", keysOf(t, b.Entries[0]), "id", "at", "kind", "from_role", "to_role", "title", "class", "body")

	if b.Kind != "commission" || b.Status != "open" || b.RepoSlug != "acme/app" || b.SpendUSD != 1.25 || b.Autonomy != 5 {
		t.Errorf("body %+v", b)
	}
	if b.Plan.Version != 2 || b.Plan.Body != "# Plan" {
		t.Errorf("plan %+v", b.Plan)
	}
	raw, _ := json.Marshal(b)
	for _, bad := range []string{`"data"`, `"reply_to"`, "/Users/a"} {
		if strings.Contains(string(raw), bad) {
			t.Errorf("the work body carries %s: %s", bad, raw)
		}
	}
	for _, want := range []string{`"updated_at":"2026-12-21T10:00:00Z"`, `"spend_usd":1.25`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("the work body lacks %s: %s", want, raw)
		}
	}
}

func TestWorkBodyQuestions(t *testing.T) {
	b := NewWorkBody("acme/app", sampleWork())
	want := []QuestionBody{
		{Entry: 7, Text: "Which store?", Context: "We need one.", Options: []string{"SQLite", "Postgres"}, Class: "design"},
		{Entry: 7, Text: "When?", Context: "We need one.", Options: []string{"now"}, Class: "design"},
	}
	if len(b.Questions) != len(want) {
		t.Fatalf("questions %+v, want the two sub-questions of the owner question only", b.Questions)
	}
	for i := range want {
		if b.Questions[i].Entry != want[i].Entry || b.Questions[i].Text != want[i].Text || b.Questions[i].Context != want[i].Context ||
			!slices.Equal(b.Questions[i].Options, want[i].Options) || b.Questions[i].Class != want[i].Class {
			t.Errorf("question %d = %+v, want %+v", i, b.Questions[i], want[i])
		}
	}
	plain := NewWorkBody("acme/app", WorkWith{Work: store.Work{ID: "w2"}, Open: []store.WorkEntry{
		{ID: 3, Kind: work.KindOwnerQuestion, Title: "Short", Body: "The whole question?"},
		{ID: 4, Kind: work.KindOwnerQuestion, Title: "Only a title"},
	}})
	if len(plain.Questions) != 2 || plain.Questions[0].Text != "The whole question?" || plain.Questions[1].Text != "Only a title" ||
		plain.Questions[0].Options == nil {
		t.Errorf("questions without sub-questions: %+v", plain.Questions)
	}
}

func TestWorkBodyEmptyListsAndStatus(t *testing.T) {
	b := NewWorkBody("acme/app", WorkWith{Work: store.Work{ID: "w", Paused: true}})
	raw, _ := json.Marshal(b)
	for _, want := range []string{`"plan":null`, `"questions":[]`, `"entries":[]`, `"status":"paused"`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("body lacks %s: %s", want, raw)
		}
	}
	if s := NewWorkBody("x/y", WorkWith{Work: store.Work{Closed: true, Paused: true}}).Status; s != "closed" {
		t.Errorf("a closed paused item is %q", s)
	}
}

// cleaned is a body as a push sends it, cleaned with testScrubber, read back as T.
func cleaned[T any](t *testing.T, body any) T {
	t.Helper()
	resetCleanMemo()
	t.Cleanup(resetCleanMemo)
	out, _, err := testScrubber().clean(body)
	if err != nil {
		t.Fatal(err)
	}
	var v T
	if err := json.Unmarshal(out, &v); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	return v
}

func TestWorkBodyTruncatesLongText(t *testing.T) {
	in := sampleWork()
	in.Recent = []store.WorkEntry{{ID: 1, Body: strings.Repeat("é", entryCut.bytes)}}
	in.Plan.Body = strings.Repeat("p", planCut.bytes+1)
	b := cleaned[WorkBody](t, NewWorkBody("acme/app", in))
	if body := b.Entries[0].Body; len(body) != entryCut.bytes+len("…") || !strings.HasSuffix(body, "…") || !utf8.ValidString(body) {
		t.Errorf("entry body is %d bytes", len(body))
	}
	if n := len(b.Plan.Body); n != planCut.bytes+len("…") {
		t.Errorf("plan body is %d bytes", n)
	}
}

// truncate keeps the longest whole runes that fit in n bytes, in any script, and marks the cut.
func TestTruncateCutsBytesOnARuneBoundary(t *testing.T) {
	for _, text := range []string{"🙂🙂🙂🙂🙂🙂", "日本語の文章です", "e\u0301e\u0301e\u0301e\u0301", "aé🙂日b"} {
		for n := range len(text) + 2 {
			got := truncate(text, n)
			if n >= len(text) {
				if got != text {
					t.Errorf("truncate(%q, %d) = %q, want it whole", text, n, got)
				}
				continue
			}
			kept, ok := strings.CutSuffix(got, "…")
			next, size := utf8.DecodeRuneInString(text[len(kept):])
			if !ok || !strings.HasPrefix(text, kept) || len(kept) > n || len(kept)+size <= n || next == utf8.RuneError || !utf8.ValidString(got) {
				t.Errorf("truncate(%q, %d) = %q", text, n, got)
			}
		}
	}
}

// For ASCII text the byte cut is the rune cut it replaced, at every cut a body uses.
func TestTruncateOfASCIIIsUnchanged(t *testing.T) {
	runeCut := func(s string, n int) string {
		if r := []rune(s); len(r) > n {
			return string(r[:n]) + "…"
		}
		return s
	}
	text := strings.Repeat("Ship it, then check. ", 20_000)
	for _, c := range []cut{entryCut, bugCut, planCut, questionCut, nameCut, textCut, thoughtCut, toolCut} {
		for _, s := range []string{text, text[:c.bytes], text[:c.bytes+1]} {
			if got, want := truncate(s, c.bytes), runeCut(s, c.bytes); got != want {
				t.Errorf("cut %d of %d ASCII bytes: %d bytes, want %d", c.bytes, len(s), len(got), len(want))
			}
		}
	}
}

// awsKey is a key the redactor knows, and what it puts in its place.
const (
	awsKey      = "AKIAIOSFODNN7EXAMPLE"
	awsRedacted = "[REDACTED:aws_key]"
)

// keyAtTheCut is a text of which a cut to n runes, after lead, falls inside awsKey, where only
// its redaction fits before the cut: a text cut before it is cleaned keeps most of the key.
func keyAtTheCut(lead string, n int) string {
	at := n - len(awsRedacted) - len([]rune(lead))
	return strings.Repeat("x", at-1) + " " + awsKey + " and more after it"
}

// pathAtTheCut is a text of which a cut to n runes, after lead, falls inside path, which is
// shorter cleaned: a text cut before it is cleaned keeps part of the path.
func pathAtTheCut(lead, path string, n int) string {
	return strings.Repeat("x", n-len([]rune(lead))-len(path)/2-1) + " " + path
}

// wantKeyRedactedAtTheCut checks a text made of keyAtTheCut once it is cleaned and cut.
func wantKeyRedactedAtTheCut(t *testing.T, what, got string) {
	t.Helper()
	if !strings.Contains(got, awsRedacted) || strings.Contains(got, "AKIA") || strings.Contains(got, "IOSFODNN") {
		t.Errorf("%s %q, want the key redacted and no part of it", what, got)
	}
}

func TestWorkBodyTextsAreCleanedBeforeTheyAreCut(t *testing.T) {
	in := sampleWork()
	in.Recent = []store.WorkEntry{{ID: 1, Body: keyAtTheCut("", entryCut.bytes)}}
	in.Plan.Body = keyAtTheCut("", planCut.bytes)
	b := cleaned[WorkBody](t, NewWorkBody("acme/app", in))
	wantKeyRedactedAtTheCut(t, "entry body", b.Entries[0].Body)
	wantKeyRedactedAtTheCut(t, "plan", b.Plan.Body)
}

// sessionBody is the body of a session whose chat waits on the permissions, and says nothing else.
func sessionBody(s store.Session, waiting []chat.Permission) SessionBody {
	return NewSessionBody(SessionWith{Session: s, Chat: chat.Snapshot{Permissions: waiting}})
}

func TestSessionAndTodoBodyKeys(t *testing.T) {
	s := sessionBody(store.Session{ID: "s1", Name: "Fix it", Status: "working", Tool: "claude", Model: "opus", WorkID: "w1",
		RepoPath: "/Users/a/src/app", Worktree: "/Users/a/.guild/worktrees/x", Prompt: "secret plans", StateAt: at}, nil)
	wantKeys(t, "session", keysOf(t, s), "id", "name", "status", "agent", "model", "work_id", "updated_at", "pending_permissions",
		"cost_usd", "context_left_pct", "branch", "pr_url", "pr_state", "closed", "permission_mode")
	if s.Agent != "claude" || s.UpdatedAt != at {
		t.Errorf("session %+v", s)
	}

	td := NewTodoBody(store.Todo{ID: "t1", Repo: "app", Title: "Do", Notes: "n", Prompt: "p", Done: true, WorkID: "w1", SessionID: "s1",
		IssueURL: "https://github.com/acme/app/issues/1", CreatedAt: at, DoneAt: at.Add(time.Hour)})
	wantKeys(t, "todo", keysOf(t, td), "id", "title", "notes", "done", "work_id", "session_id", "issue_url", "updated_at")
	if !td.UpdatedAt.Equal(at.Add(time.Hour)) {
		t.Errorf("a done todo's updated_at is %v, want when it was done", td.UpdatedAt)
	}
	if open := NewTodoBody(store.Todo{CreatedAt: at}); !open.UpdatedAt.Equal(at) {
		t.Errorf("an open todo's updated_at is %v, want when it was made", open.UpdatedAt)
	}
}

func TestSessionBodyPendingPermissions(t *testing.T) {
	s := sessionBody(store.Session{ID: "s1"}, []chat.Permission{
		{ID: "p1", Tool: "Bash", Summary: "ls", Input: `{"command":"ls","token":"hunter2"}`},
		{ID: "q1", Tool: "AskUserQuestion", Input: `{"questions":[]}`, Questions: []chat.Question{{Question: "Which color?",
			Options: []chat.Option{{Label: "Red"}}}}},
		{ID: "p2", Tool: "Write", Summary: "notes.md"},
	})
	if len(s.PendingPermissions) != 2 || s.PendingPermissions[0] != (PermissionBody{ID: "p1", Tool: "Bash", Summary: "ls"}) ||
		s.PendingPermissions[1] != (PermissionBody{ID: "p2", Tool: "Write", Summary: "notes.md"}) {
		t.Fatalf("pending permissions %+v, want p1 and p2 without the question", s.PendingPermissions)
	}
	raw, _ := json.Marshal(s)
	var body struct {
		Pending []json.RawMessage `json:"pending_permissions"`
	}
	if err := json.Unmarshal(raw, &body); err != nil || len(body.Pending) != 2 {
		t.Fatalf("%s: %v", raw, err)
	}
	wantKeys(t, "pending permission", keysOf(t, body.Pending[0]), "id", "tool", "summary")
	for _, bad := range []string{"hunter2", `"input"`, "q1", "Which color?", "questions"} {
		if strings.Contains(string(raw), bad) {
			t.Errorf("the session body carries %s: %s", bad, raw)
		}
	}
}

func TestSessionBodyWaitingOnNothingIsAnEmptyList(t *testing.T) {
	for _, waiting := range [][]chat.Permission{nil, {}, {{ID: "q1", Tool: "AskUserQuestion", Questions: []chat.Question{{Question: "Why?"}}}}} {
		raw, _ := json.Marshal(sessionBody(store.Session{ID: "s1"}, waiting))
		if !strings.Contains(string(raw), `"pending_permissions":[]`) {
			t.Errorf("waiting on %+v: %s", waiting, raw)
		}
	}
}

// A permission's summary is cleaned as a tool call's is: a path in a known folder becomes its
// placeholder, any other absolute path its base name, and a secret is redacted.
func TestSessionBodyPermissionSummaryIsCleaned(t *testing.T) {
	resetCleanMemo()
	t.Cleanup(resetCleanMemo)
	summary := "cp /Volumes/build/out/deploy.sh /Users/a/src/app/bin with AKIAIOSFODNN7EXAMPLE"
	out, _, err := testScrubber().clean(sessionBody(store.Session{ID: "s1", Name: "in /opt/tools/x"},
		[]chat.Permission{{ID: "p1", Tool: "Bash", Summary: summary}}))
	if err != nil {
		t.Fatal(err)
	}
	var b SessionBody
	if err := json.Unmarshal(out, &b); err != nil || len(b.PendingPermissions) != 1 {
		t.Fatalf("%s: %v", out, err)
	}
	if got, want := b.PendingPermissions[0].Summary, "cp deploy.sh [repo]/bin with [REDACTED:aws_key]"; got != want {
		t.Errorf("summary %q, want %q", got, want)
	}
	// The session's own text is the person's: only its known folders are replaced.
	if b.Name != "in /opt/tools/x" {
		t.Errorf("name %q", b.Name)
	}
}

func TestSessionBodyPermissionSummaryIsOneShortLine(t *testing.T) {
	b := cleaned[SessionBody](t, sessionBody(store.Session{}, []chat.Permission{{ID: "p1", Tool: "Bash",
		Summary: "echo a\n\techo " + strings.Repeat("b", 2*maxChatSummary)}}))
	if got := b.PendingPermissions[0].Summary; strings.ContainsAny(got, "\n\t") || len([]rune(got)) != maxChatSummary+1 {
		t.Errorf("summary %q", got)
	}
}

// A permission's summary is cleaned before it is cut, so a key or a path at the cut is never
// sent in part.
func TestSessionBodyPermissionSummaryIsCleanedBeforeItIsCut(t *testing.T) {
	for _, c := range []struct{ summary, want string }{
		{keyAtTheCut("", maxChatSummary), awsRedacted},
		{pathAtTheCut("", "/Volumes/build/out/deploy.sh", maxChatSummary), " deploy.sh"},
		{pathAtTheCut("", "/Users/a/src/app/b.c", maxChatSummary), " [repo]/b.c"},
	} {
		b := cleaned[SessionBody](t, sessionBody(store.Session{}, []chat.Permission{{ID: "p1", Tool: "Bash", Summary: c.summary}}))
		got := b.PendingPermissions[0].Summary
		if !strings.Contains(got, c.want) || strings.Contains(got, "AKIA") || strings.Contains(got, "/Volumes") ||
			strings.Contains(got, "/Users") {
			t.Errorf("summary %q, want %q in it and nothing of the key or the folder", got, c.want)
		}
	}
}

func TestWorkBodyEntryDataIsAllowListed(t *testing.T) {
	in := sampleWork()
	in.Recent = []store.WorkEntry{
		{ID: 1, At: at, Kind: work.KindApproval, Data: map[string]any{"approved": true, "auto": false, "kind": "handoff", "version": 3.0,
			"reason": "see /Users/a/.guild/state", "cap_micros": "sk-ant-api03-abcdefghijklmnop"}},
		{ID: 2, At: at, Kind: "consult", Data: map[string]any{"kind": "plan_gap", "question": "Which file?", "unknown": true}},
		{ID: 3, At: at, Kind: "checkpoint", Data: map[string]any{"checkpoint_kind": "/Users/a/secret", "completion": "yes"}},
		{ID: 4, At: at, Kind: "plan_revised", Data: map[string]any{"state": "proposed", "disposition": "ask", "version": 2}},
		{ID: 5, At: at, Kind: "progress", Data: map[string]any{"milestone": "Wired the store", "done": true, "pr_ended": false}},
	}
	b := NewWorkBody("acme/app", in)
	want := []map[string]any{
		{"approved": true, "auto": false, "kind": "handoff", "version": 3.0},
		{"kind": "plan_gap"},
		nil,
		{"state": "proposed", "disposition": "ask", "version": 2},
		{"done": true, "pr_ended": false},
	}
	for i, e := range b.Entries {
		if !reflect.DeepEqual(e.Data, want[i]) {
			t.Errorf("entry %d data %v, want %v", e.ID, e.Data, want[i])
		}
	}
	raw, _ := json.Marshal(b)
	for _, bad := range []string{"/Users/a", "sk-ant", "Which file?", "Wired the store", `"unknown"`, `"reason"`, `"milestone"`, `"data":null`} {
		if strings.Contains(string(raw), bad) {
			t.Errorf("the work body carries %s: %s", bad, raw)
		}
	}
	wantKeys(t, "entry with data", keysOf(t, b.Entries[0]), "id", "at", "kind", "from_role", "to_role", "title", "class", "body", "data")
}
