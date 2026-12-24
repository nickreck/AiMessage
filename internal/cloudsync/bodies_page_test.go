package cloudsync

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nickreck/guild/cloudapi/wire"
	"github.com/nickreck/guild/internal/chat"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/work"
)

// samplePage is sampleWork with everything the Mac's commission page shows.
func samplePage() WorkWith {
	in := sampleWork()
	in.CapUSD, in.PiecesDone, in.PiecesTotal = 5, 1, 2
	in.Pieces = []work.PieceView{
		{ID: "p1", Title: "Store", Status: store.PieceStatusMerged, Model: "opus", CostUSD: 0.75, Branch: "agent/p1", Worktree: "/Users/a/.guild/worktrees/p1"},
		{ID: "p2", Title: "Routes", Status: store.PieceStatusBuilding, Model: "sonnet", DependsOn: []string{"p1"}},
	}
	in.Deliverables = []work.Deliverable{{Kind: "branch", URL: "https://github.com/acme/app/tree/x"},
		{Kind: "pr", URL: "https://github.com/acme/app/pull/7", Number: 7, Title: "Cloud", State: "OPEN"}}
	in.PR = PullRequestState{CI: work.CIPassing, Draft: true}
	in.Overlaps = []work.Overlap{{Kind: "errand", ID: "s9", Title: "Tidy", Basis: []string{work.BasisChangedScope}, Paths: []string{"a.go", "b.go"}}}
	in.Consults = []store.WorkEntry{
		{ID: 11, Kind: "consult", Body: "long form", Data: map[string]any{"kind": "ambiguity", "question": "Which table?"}},
		{ID: 12, Kind: "consult", Body: "Only the body"},
	}
	in.Sessions = []store.Session{{ID: "s1", Role: "manager", Name: "Master", Model: "opus", Prompt: "secret", Worktree: "/Users/a/x"},
		{ID: "s2", Role: "worker", Name: "Builder", Model: "sonnet"}}
	in.Health = work.Health{Rounds: 2, Restarts: 1, Anomalies: 3}
	in.Report = "Shipped the sync."
	in.Work.Paused = true
	return in
}

func TestWorkBodyCarriesTheCommissionPage(t *testing.T) {
	b := NewWorkBody("acme/app", samplePage())
	wantPieces := []PieceBody{{ID: "p1", Title: "Store", State: "merged", Model: "opus", CostUSD: 0.75, DependsOn: []string{}},
		{ID: "p2", Title: "Routes", State: "building", Model: "sonnet", DependsOn: []string{"p1"}}}
	if !reflect.DeepEqual(b.Pieces, wantPieces) || b.PiecesDone != 1 || b.PiecesTotal != 2 || b.CapUSD != 5 || !b.Paused {
		t.Errorf("pieces %+v, %d of %d, cap %v, paused %v", b.Pieces, b.PiecesDone, b.PiecesTotal, b.CapUSD, b.Paused)
	}
	if b.PullRequest == nil || *b.PullRequest != (PullRequestBody{URL: "https://github.com/acme/app/pull/7", Number: 7, State: "OPEN", Checks: "passing", Draft: true}) {
		t.Errorf("pull request %+v, want the first pull request among the deliverables", b.PullRequest)
	}
	if len(b.Overlaps) != 1 || b.Overlaps[0].Name != "Tidy" || b.Overlaps[0].Kind != "errand" || !slices.Equal(b.Overlaps[0].Files, []string{"a.go", "b.go"}) {
		t.Errorf("overlaps %+v", b.Overlaps)
	}
	if !slices.Equal(b.Consults, []ConsultBody{{Entry: 11, Kind: "ambiguity", Question: "Which table?"}, {Entry: 12, Question: "Only the body"}}) {
		t.Errorf("consults %+v", b.Consults)
	}
	if !slices.Equal(b.Agents, []AgentBody{{SessionID: "s1", Role: "manager", Name: "Master", Model: "opus"}, {SessionID: "s2", Role: "worker", Name: "Builder", Model: "sonnet"}}) {
		t.Errorf("agents %+v", b.Agents)
	}
	if b.Health != (work.Health{Rounds: 2, Restarts: 1, Anomalies: 3}) {
		t.Errorf("health %+v", b.Health)
	}
	if b.FinalReport == nil || *b.FinalReport != (ReportBody{Title: "Cloud", Body: "Shipped the sync."}) {
		t.Errorf("final report %+v", b.FinalReport)
	}
	raw, _ := json.Marshal(b)
	wantKeys(t, "piece", keysOf(t, b.Pieces[0]), "id", "title", "state", "model", "cost_usd", "depends_on")
	if !strings.Contains(string(raw), `"depends_on":[]`) {
		t.Errorf("a piece with no dependencies does not carry an empty depends_on: %s", raw)
	}
	wantKeys(t, "pull request", keysOf(t, b.PullRequest), "url", "number", "state", "checks", "draft", "merge_waiting", "mend_running")
	wantKeys(t, "overlap", keysOf(t, b.Overlaps[0]), "name", "kind", "files")
	wantKeys(t, "consult", keysOf(t, b.Consults[0]), "entry", "kind", "question")
	wantKeys(t, "agent", keysOf(t, b.Agents[0]), "session_id", "role", "name", "model")
	wantKeys(t, "final report", keysOf(t, b.FinalReport), "title", "body")
	for _, bad := range []string{"agent/p1", "/Users/a", "secret", `"basis"`, "s9"} {
		if strings.Contains(string(raw), bad) {
			t.Errorf("the work body carries %s: %s", bad, raw)
		}
	}
}

// The body carries the commission's resolved dials as GET /v1/work/{id} reads them: a preset's
// dials when the commission was never fine-tuned, and the fine-tuned ones otherwise.
func TestWorkBodyCarriesTheCommissionsDials(t *testing.T) {
	preset := work.PresetDials(3)
	if b := NewWorkBody("acme/app", WorkWith{Work: store.Work{ID: "w", Autonomy: 3}}); b.Dials != preset {
		t.Errorf("a preset commission's dials %+v, want the preset's %+v", b.Dials, preset)
	}
	tuned := preset
	tuned.Discovery, tuned.Supervision = 4, 5
	b := NewWorkBody("acme/app", WorkWith{Work: store.Work{ID: "w", Autonomy: 3, PolicyJSON: work.PolicyFor(3, &tuned).Marshal()}})
	if b.Dials != tuned {
		t.Errorf("a fine-tuned commission's dials %+v, want %+v", b.Dials, tuned)
	}
	wantKeys(t, "dials", keysOf(t, b.Dials), "discovery", "requirements", "planner_freedom", "plan_detail", "supervision", "consult_rights",
		"code_review", "test_level")
}

// Each of the pull request's flags reaches the body on its own, so the phone's buttons follow the
// Mac's pull request page.
func TestWorkBodyCarriesEachPullRequestFlag(t *testing.T) {
	for name, st := range map[string]PullRequestState{
		"draft":         {Draft: true},
		"merge_waiting": {MergeWaiting: true},
		"mend_running":  {MendRunning: true},
	} {
		in := samplePage()
		in.PR = st
		b := NewWorkBody("acme/app", in)
		raw, _ := json.Marshal(b.PullRequest)
		var got map[string]any
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"draft", "merge_waiting", "mend_running"} {
			if want := key == name; got[key] != want {
				t.Errorf("with %s set, %s is %v: %s", name, key, got[key], raw)
			}
		}
	}
}

func TestWorkBodyWithoutTheCommissionPage(t *testing.T) {
	b := NewWorkBody("acme/app", WorkWith{Work: store.Work{ID: "w"}, Deliverables: []work.Deliverable{{Kind: "branch", URL: "x"}}, Report: " \n"})
	raw, _ := json.Marshal(b)
	for _, want := range []string{`"pieces":[]`, `"overlaps":[]`, `"consults":[]`, `"agents":[]`, `"bugs":[]`, `"pull_request":null`, `"final_report":null`,
		`"budget_waiting":null`, `"plan_waiting":0`, `"cap_usd":0`, `"paused":false`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("body lacks %s: %s", want, raw)
		}
	}
}

func TestWorkBodyPendingApprovals(t *testing.T) {
	approval := func(id int64, data map[string]any) store.WorkEntry {
		return store.WorkEntry{ID: id, Kind: work.KindApprovalRequest, Data: data}
	}
	for _, c := range []struct {
		name   string
		open   []store.WorkEntry
		plan   int
		budget *BudgetBody
	}{
		{"none", nil, 0, nil},
		{"a plan", []store.WorkEntry{approval(1, map[string]any{"kind": "handoff", "version": float64(3)})}, 3, nil},
		{"a plan change", []store.WorkEntry{approval(1, map[string]any{"kind": "plan_revision", "version": float64(4)})}, 4, nil},
		{"a start over the budget", []store.WorkEntry{approval(1, map[string]any{"kind": "budget", "version": float64(2), "warning": "w"})}, 0,
			&BudgetBody{Version: 2, Kind: BudgetStart}},
		{"the cost cap", []store.WorkEntry{approval(1, map[string]any{"kind": "budget", "cost_cap": true, "version": float64(2), "cap_usd": 7.5})}, 0,
			&BudgetBody{Version: 2, Kind: BudgetCap, CapUSD: 7.5}},
		{"both", []store.WorkEntry{approval(1, map[string]any{"kind": "handoff", "version": float64(3)}),
			approval(2, map[string]any{"kind": "budget", "cost_cap": true, "version": float64(3), "cap_usd": 1.0})}, 3,
			&BudgetBody{Version: 3, Kind: BudgetCap, CapUSD: 1}},
	} {
		b := NewWorkBody("acme/app", WorkWith{Work: store.Work{ID: "w"}, Open: c.open})
		if b.PlanWaiting != c.plan || (b.BudgetWaiting == nil) != (c.budget == nil) || c.budget != nil && *b.BudgetWaiting != *c.budget {
			t.Errorf("%s: plan %d, budget %+v; want %d, %+v", c.name, b.PlanWaiting, b.BudgetWaiting, c.plan, c.budget)
		}
		if len(b.Questions) != 0 {
			t.Errorf("%s: an approval is not a question: %+v", c.name, b.Questions)
		}
	}
	raw, _ := json.Marshal(NewWorkBody("acme/app", WorkWith{Work: store.Work{ID: "w"},
		Open: []store.WorkEntry{approval(1, map[string]any{"kind": "budget", "version": float64(2)})}}))
	if !strings.Contains(string(raw), `"budget_waiting":{"version":2,"kind":"start","cap_usd":0}`) {
		t.Errorf("budget_waiting as sent: %s", raw)
	}
}

// Every text the commission page adds is cleaned: a folder of this Mac is replaced and a key
// redacted, before it is cut.
func TestWorkBodyPageTextsAreCleaned(t *testing.T) {
	dirty := "in /Users/a/src/app/x with " + awsKey
	in := samplePage()
	in.Pieces[0].Title, in.Pieces[0].Model = dirty, dirty
	in.Overlaps[0].Title, in.Overlaps[0].Paths = dirty, []string{dirty}
	in.Consults[0].Data["question"] = dirty
	in.Sessions[0].Name, in.Sessions[0].Model = dirty, dirty
	in.Report = dirty
	in.Work.Title = dirty
	b := cleaned[WorkBody](t, NewWorkBody("acme/app", in))
	for what, got := range map[string]string{"piece title": b.Pieces[0].Title, "piece model": b.Pieces[0].Model, "overlap name": b.Overlaps[0].Name,
		"overlap file": b.Overlaps[0].Files[0], "consult": b.Consults[0].Question, "agent name": b.Agents[0].Name, "agent model": b.Agents[0].Model,
		"report title": b.FinalReport.Title, "report": b.FinalReport.Body} {
		if got != "in [repo]/x with "+awsRedacted {
			t.Errorf("%s %q", what, got)
		}
	}

	in = samplePage()
	in.Pieces[0].Title = keyAtTheCut("", nameCut.bytes)
	in.Consults[0].Data["question"] = keyAtTheCut("", questionCut.bytes)
	in.Report = keyAtTheCut("", entryCut.bytes)
	b = cleaned[WorkBody](t, NewWorkBody("acme/app", in))
	wantKeyRedactedAtTheCut(t, "piece title", b.Pieces[0].Title)
	wantKeyRedactedAtTheCut(t, "consult", b.Consults[0].Question)
	wantKeyRedactedAtTheCut(t, "report", b.FinalReport.Body)
}

// A commission with more of everything than a body lists, each text as long as it may be, still
// fits the cloud's 1 MiB with room to spare in any script, and the names read as one line.
func TestWorkBodyOfALongCommissionStaysUnderTheCloudLimit(t *testing.T) {
	for script, word := range map[string]string{"ascii": "word ", "emoji": "🙂🙂 ", "cjk": "日本語 "} {
		t.Run(script, func(t *testing.T) {
			b, size := longCommission(t, word)
			t.Logf("%s: %d bytes", script, size)
			if size > wire.MaxBody*3/4 {
				t.Errorf("the body is %d bytes, over three quarters of the cloud's %d", size, wire.MaxBody)
			}
			if len(b.Pieces) != MaxListed || len(b.Overlaps) != MaxListed || len(b.Consults) != MaxListed || len(b.Agents) != MaxListed ||
				len(b.Bugs) != MaxListed {
				t.Errorf("listed %d pieces, %d overlaps, %d consults, %d agents, %d bugs; want %d of each", len(b.Pieces), len(b.Overlaps),
					len(b.Consults), len(b.Agents), len(b.Bugs), MaxListed)
			}
			if len(b.Pieces[0].DependsOn) != MaxListed {
				t.Errorf("a piece lists %d of the pieces it depends on, want %d", len(b.Pieces[0].DependsOn), MaxListed)
			}
			title := b.Pieces[0].Title
			if n := len(title); n > nameCut.bytes+len("…") || n < nameCut.bytes-utf8.UTFMax || strings.Contains(title, "  ") || !utf8.ValidString(title) {
				t.Errorf("a piece title is %d bytes: %q", n, title)
			}
		})
	}
}

// longCommission is a commission with more of everything than a body lists, each text word
// repeated past its cut, cleaned as a push sends it, and its size.
func longCommission(t *testing.T, word string) (WorkBody, int) {
	t.Helper()
	long := strings.Repeat(word, 2*entryCut.bytes)
	in := samplePage()
	in.Plan.Body = strings.Repeat(word, planCut.bytes)
	in.Recent, in.Pieces, in.Overlaps, in.Consults, in.Sessions, in.Bugs = nil, nil, nil, nil, nil, nil
	for range RecentEntries {
		in.Recent = append(in.Recent, store.WorkEntry{Body: long})
	}
	var everyPiece []string
	for i := range MaxListed + 5 {
		everyPiece = append(everyPiece, fmt.Sprintf("piece-%d", i))
	}
	for range MaxListed + 5 {
		in.Pieces = append(in.Pieces, work.PieceView{Title: long, Model: long, DependsOn: everyPiece})
		in.Overlaps = append(in.Overlaps, work.Overlap{Title: long, Paths: []string{long, long, long}})
		in.Consults = append(in.Consults, store.WorkEntry{Body: long})
		in.Sessions = append(in.Sessions, store.Session{Name: long, Model: long})
		in.Bugs = append(in.Bugs, store.Bug{Title: long, Description: long})
	}
	in.Report = long
	resetCleanMemo()
	t.Cleanup(resetCleanMemo)
	raw, _, err := testScrubber().clean(NewWorkBody("acme/app", in))
	if err != nil {
		t.Fatal(err)
	}
	var b WorkBody
	if err := json.Unmarshal(raw, &b); err != nil {
		t.Fatal(err)
	}
	return b, len(raw)
}

func TestSessionBodyStatus(t *testing.T) {
	s := store.Session{ID: "s1", PRURL: "https://github.com/acme/app/pull/3", PRState: "OPEN", Closed: true, Branch: "stored"}
	b := NewSessionBody(SessionWith{Session: s, CostUSD: 1.5, Branch: "agent/fix",
		Chat: chat.Snapshot{Context: 50_000, ContextWindow: 200_000, PermissionMode: "acceptEdits"}})
	if b.CostUSD != 1.5 || b.Branch != "agent/fix" || b.PRURL != s.PRURL || b.PRState != "OPEN" || !b.Closed || b.PermissionMode != "acceptEdits" ||
		b.ContextLeftPct == nil || *b.ContextLeftPct != 75 {
		t.Errorf("body %+v (context left %v)", b, b.ContextLeftPct)
	}
	for _, c := range []struct {
		used, window int64
		want         int
	}{{0, 100, 100}, {1, 3, 67}, {150, 100, 0}, {-5, 100, 100}} {
		got := NewSessionBody(SessionWith{Chat: chat.Snapshot{Context: c.used, ContextWindow: c.window}}).ContextLeftPct
		if got == nil || *got != c.want {
			t.Errorf("%d of %d used: %v left, want %d", c.used, c.window, got, c.want)
		}
	}
	raw, _ := json.Marshal(NewSessionBody(SessionWith{Chat: chat.Snapshot{Context: 10}}))
	if !strings.Contains(string(raw), `"context_left_pct":null`) || !strings.Contains(string(raw), `"permission_mode":""`) {
		t.Errorf("a chat that did not say its window: %s", raw)
	}
}

// A commission across projects publishes the pull request of the project its state is of, the
// main one's even when another project's was opened first.
func TestWorkBodyPublishesThePullRequestOfTheStatesProject(t *testing.T) {
	mobile := work.Deliverable{Kind: "pr", Repo: "mobile", URL: "https://github.com/acme/mobile/pull/3", Number: 3, State: "OPEN"}
	app := work.Deliverable{Kind: "pr", URL: "https://github.com/acme/app/pull/7", Number: 7, State: "OPEN"}
	for name, c := range map[string]struct {
		deliverables []work.Deliverable
		st           PullRequestState
		want         PullRequestBody
	}{
		"the main project's": {[]work.Deliverable{mobile, app}, PullRequestState{CI: work.CIPassing},
			PullRequestBody{URL: app.URL, Number: 7, State: "OPEN", Checks: "passing"}},
		"only an extra project's": {[]work.Deliverable{mobile}, PullRequestState{Repo: "mobile", CI: work.CIFailing, Draft: true},
			PullRequestBody{URL: mobile.URL, Number: 3, State: "OPEN", Checks: "failing", Draft: true}},
	} {
		in := samplePage()
		in.Deliverables, in.PR = c.deliverables, c.st
		if got := NewWorkBody("acme/app", in).PullRequest; got == nil || *got != c.want {
			t.Errorf("%s: pull request %+v, want %+v", name, got, c.want)
		}
	}
}
