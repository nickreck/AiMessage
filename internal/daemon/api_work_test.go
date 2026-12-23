//go:build integration

package daemon

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/events"
	"github.com/nickreck/guild/internal/paths"
	"github.com/nickreck/guild/internal/readonly"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/work"
)

// workAgent is the chat agent with two additions: it logs the work variables of its environment
// and every user line it is sent, so a test can count what actually reached the agent.
func workAgent(t *testing.T) string {
	t.Helper()
	s := strings.Replace(chatAgent, `echo "$@" >> "$GUILD_HOME/argv.log"`,
		`printf "%s\n" "$*" > "$GUILD_HOME/argv.tmp.$$"; cat "$GUILD_HOME/argv.tmp.$$" >> "$GUILD_HOME/argv.log"; rm -f "$GUILD_HOME/argv.tmp.$$"; env | grep '^GUILD_WORK_' | sort >> "$GUILD_HOME/env.log"`, 1)
	s = strings.Replace(s, `case "$line" in *'"type":"user"'*) ;; *) continue;; esac`,
		`case "$line" in *'"type":"user"'*) ;; *) continue;; esac; printf '%s\n' "$line" >> "$GUILD_HOME/msgs.log"`, 1)
	if !strings.Contains(s, "msgs.log") || !strings.Contains(s, "env.log") {
		t.Fatal("the chat agent changed: update workAgent")
	}
	return s
}

type workHarness struct {
	*harness
	repo string
	tick chan time.Time
	mu   sync.Mutex
}

// newWorkHarness is a harness with the work agent, the profile wired as the daemon wires it, a repository and
// a started orchestrator whose ticks the test drives.
func newWorkHarness(t *testing.T) *workHarness {
	t.Helper()
	h := newHarness(t)
	if err := os.WriteFile(filepath.Join(h.home, "bin", "claude"), []byte(workAgent(t)), 0o755); err != nil {
		t.Fatal(err)
	}
	isolateAgents(t)
	h.srv.sess.Profile = h.srv.profileFor
	w := &workHarness{harness: h, repo: gitRepo(t), tick: make(chan time.Time)}
	w.startOrchestrator(t, h.srv)
	return w
}

func (w *workHarness) startOrchestrator(t *testing.T, srv *Server) {
	t.Helper()
	srv.startWork(w.tick)
	t.Cleanup(func() { stopWork(srv) })
}

// stopWork stops a test server's orchestrator; stopping twice is fine.
func stopWork(srv *Server) {
	select {
	case <-srv.quit:
	default:
		close(srv.quit)
	}
	srv.orch.Load().Wait()
}

// pump gives the orchestrator a tick (the correctness path) on every poll until ok.
func (w *workHarness) pump(what string, ok func() bool) {
	w.t.Helper()
	waitFor(w.t, what, func() bool {
		select {
		case w.tick <- time.Now():
		case <-time.After(20 * time.Millisecond):
		}
		return ok()
	})
}

func (w *workHarness) logLines(name string) []string {
	b, _ := os.ReadFile(filepath.Join(w.home, name))
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}
	return out
}

// delivered counts the user lines the agent received that contain text.
func (w *workHarness) delivered(text string) int {
	n := 0
	for _, l := range w.logLines("msgs.log") {
		if strings.Contains(l, text) {
			n++
		}
	}
	return n
}

func (w *workHarness) createWork(mut ...func(*WorkCreateRequest)) WorkDetail {
	w.t.Helper()
	req := WorkCreateRequest{Title: "Speed up search", Repo: w.repo, Objective: "Make the search endpoint faster; p95 under 200ms.", Autonomy: 5, ManagerModel: "opus"}
	for _, m := range mut {
		m(&req)
	}
	var d WorkDetail
	w.want(200, "POST", "/v1/work", req, &d)
	return d
}

func (w *workHarness) detail(id string) WorkDetail {
	w.t.Helper()
	var d WorkDetail
	w.want(200, "GET", "/v1/work/"+id, nil, &d)
	return d
}

// tool plays the work MCP server: it calls the daemon the way `guild work-mcp` does.
func (w *workHarness) tool(sessionID, name string, args map[string]any, idem string) (int, any) {
	w.t.Helper()
	tok, _ := os.ReadFile(filepath.Join(paths.StateDir(), "work-token-"+sessionID))
	return w.toolWithToken(sessionID, strings.TrimSpace(string(tok)), name, args, idem)
}

func (w *workHarness) toolWithToken(sessionID, token, name string, args map[string]any, idem string) (int, any) {
	w.t.Helper()
	var reply WorkCallReply
	code := w.call("POST", "/v1/work/call", WorkCallRequest{Session: sessionID, Token: token, Name: name, Arguments: args, IdemKey: idem}, &reply)
	return code, reply.Result
}

func (w *workHarness) mustTool(sessionID, name string, args map[string]any, idem string) map[string]any {
	w.t.Helper()
	code, res := w.tool(sessionID, name, args, idem)
	if name == "submit_plan" && code == 400 && strings.Contains(w.lastBody, work.ErrGraphRequired) {
		// submit_plan needs a graph for the plan version, and a graph makes the work run per piece.
		// Tests of the single worker flow only care about the handoff, so they hand off as work from
		// before graphs did.
		svc := w.srv.workSvc()
		svc.SetNoGraphOK(true)
		defer svc.SetNoGraphOK(false)
		code, res = w.tool(sessionID, name, args, idem)
	}
	if code != 200 {
		w.t.Fatalf("%s: %d %s", name, code, w.lastBody)
	}
	m, _ := res.(map[string]any)
	return m
}

func wantManagerArgv(t *testing.T, label, argv string) {
	t.Helper()
	for _, want := range []string{
		"--permission-mode dontAsk", "--permission-prompts none",
		"--disallowedTools Edit,Write,MultiEdit,NotebookEdit,AskUserQuestion",
		"mcp__guild-memory__*,mcp__guild-work__*",
		"--append-system-prompt This session is read-only", "You are the manager of one piece of structured engineering work",
		"Autonomy level 5 of 9 (Balanced)", "--mcp-config ", "--settings ",
	} {
		if !strings.Contains(argv, want) {
			t.Errorf("%s: argv lacks %q:\n%s", label, want, argv)
		}
	}
	for _, no := range []string{"--permission-mode auto", "--permission-prompt-tool", "bypassPermissions", "dangerously"} {
		if strings.Contains(argv, no) {
			t.Errorf("%s: argv must not contain %q", label, no)
		}
	}
}

func TestWorkCreateLaunchesAReadOnlyManagerInAScratchTree(t *testing.T) {
	w := newWorkHarness(t)
	d := w.createWork()
	mgr := d.Work.ManagerSession
	if d.Work.Phase != "planning" || d.Work.Autonomy != 5 || d.Policy.Name != "Balanced" || mgr == "" || d.Work.Repo != w.repo {
		t.Fatalf("%+v", d.Work)
	}
	if len(d.Sessions) != 1 {
		t.Fatalf("%+v", d.Sessions)
	}
	row := d.Sessions[0]
	if row.Role != "manager" || row.Policy != "readonly" || row.WorkID != d.Work.ID || row.Branch != "" || row.Mode != "chat" || row.ID != mgr {
		t.Fatalf("%+v", row.Session)
	}
	if !strings.Contains(row.Worktree, ".ro-"+mgr) || !readonly.IsScratch(row.Worktree) {
		t.Fatalf("worktree %q", row.Worktree)
	}
	argv := w.waitRoLaunches(1)[0]
	wantManagerArgv(t, "create", argv)
	wantReadonlySettings(t, "create", mgr, w.repo)

	// The token: in the agent's environment, in a 0600 file, and in the MCP config the agent got.
	tokFile := filepath.Join(paths.StateDir(), "work-token-"+mgr)
	st, err := os.Stat(tokFile)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("token file: %v %v", st, err)
	}
	tok, _ := os.ReadFile(tokFile)
	waitFor(t, "env logged", func() bool { return len(w.logLines("env.log")) > 0 })
	envLog := strings.Join(w.logLines("env.log"), "\n")
	if !strings.Contains(envLog, "GUILD_WORK_TOKEN="+strings.TrimSpace(string(tok))) || !strings.Contains(envLog, "GUILD_WORK_ROLE=manager") {
		t.Fatalf("env: %s", envLog)
	}
	raw, err := os.ReadFile(filepath.Join(paths.StateDir(), "mcp-"+mgr+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		MCPServers map[string]struct {
			Command string            `json:"command"`
			Args    []string          `json:"args"`
			Env     map[string]string `json:"env"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	srv := cfg.MCPServers["guild-work"]
	if srv.Command != "guild" || len(srv.Args) != 1 || srv.Args[0] != "work-mcp" || srv.Env["GUILD_SESSION"] != mgr || srv.Env["GUILD_WORK_TOKEN"] != strings.TrimSpace(string(tok)) {
		t.Fatalf("%s", raw)
	}
	if !strings.Contains(argv, "--mcp-config "+filepath.Join(paths.StateDir(), "mcp-"+mgr+".json")) {
		t.Errorf("mcp-config path: %s", argv)
	}
	// Chat-mode and tool switches stay locked for a manager.
	w.want(400, "POST", "/v1/sessions/"+mgr+"/mode", ModeRequest{Mode: "terminal"}, nil)
	w.want(409, "POST", "/v1/sessions/"+mgr+"/chat/permission-mode", ChatPermissionModeRequest{Mode: "auto"}, nil)
	if gotRepo, _ := os.ReadFile(filepath.Join(w.repo, "a.txt")); string(gotRepo) != "a" {
		t.Error("the owner's checkout changed")
	}
}

func TestWorkCreateValidatesAndRollsBack(t *testing.T) {
	w := newWorkHarness(t)
	for name, mut := range map[string]func(*WorkCreateRequest){
		"no objective": func(r *WorkCreateRequest) { r.Objective = " " },
		"no repo":      func(r *WorkCreateRequest) { r.Repo = "" },
		"bad level":    func(r *WorkCreateRequest) { r.Autonomy = 10 },
		"bad effort":   func(r *WorkCreateRequest) { r.ManagerEffort = "ludicrous" },
		"unknown repo": func(r *WorkCreateRequest) { r.Repo = "/no/such/repo" },
	} {
		req := WorkCreateRequest{Repo: w.repo, Objective: "x", Autonomy: 5}
		mut(&req)
		if code := w.call("POST", "/v1/work", req, nil); code != 400 {
			t.Errorf("%s: %d %s", name, code, w.lastBody)
		}
	}
	var list WorkList
	w.want(200, "GET", "/v1/work?all=1", nil, &list)
	if len(list.Work) != 0 {
		t.Fatalf("a failed create leaves nothing behind: %+v", list.Work)
	}
	if rows, _ := w.srv.store.ListSessions(false); len(rows) != 0 {
		t.Fatalf("%v", rows)
	}
}

func TestWorkBudgetNeedsConfirmation(t *testing.T) {
	w := newWorkHarness(t)
	w.want(200, "POST", "/v1/settings", SettingRequest{Key: "monthly_budget.claude", Value: "1"}, nil)
	micros := int64(5_000_000)
	if err := w.srv.store.AddUsage(store.Usage{Tool: "claude", SessionID: "x", CostMicros: &micros, Classification: "estimated", At: time.Now(), DedupeKey: "k1"}); err != nil {
		t.Fatal(err)
	}
	var body ErrorBody
	w.want(409, "POST", "/v1/work", WorkCreateRequest{Repo: w.repo, Objective: "x"}, &body)
	if body.BudgetWarning == "" {
		t.Fatalf("%+v", body)
	}
	if list, _ := w.srv.store.ListWork(true); len(list) != 0 {
		t.Fatal("nothing is created before the budget is confirmed")
	}
	w.want(200, "POST", "/v1/work", WorkCreateRequest{Repo: w.repo, Objective: "x", ConfirmBudget: true}, nil)
}

func TestWorkPlanningLoopEndToEnd(t *testing.T) {
	w := newWorkHarness(t)
	sub, unsub := w.srv.bus.Subscribe()
	var seenMu sync.Mutex
	var seen []events.Event
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		for e := range sub {
			seenMu.Lock()
			seen = append(seen, e)
			seenMu.Unlock()
		}
	}()
	t.Cleanup(func() { unsub(); <-drained })

	d := w.createWork()
	id, mgr := d.Work.ID, d.Work.ManagerSession
	w.waitRoLaunches(1)

	// The kickoff reaches the agent once, and is marked delivered only after the agent answers.
	kick, ok, _ := w.srv.store.EntryByIdem(work.KickoffKey(id))
	if !ok {
		t.Fatal("no kickoff entry")
	}
	w.pump("kickoff delivered", func() bool {
		e, _ := w.srv.store.GetEntry(kick.ID)
		return e.DeliveredAt != nil
	})
	if n := w.delivered("(ledger #" + itoa(kick.ID) + ")"); n != 1 {
		t.Fatalf("the kickoff reached the agent %d times", n)
	}
	for _, want := range []string{"Make the search endpoint faster", "Balanced"} {
		if w.delivered(want) < 1 {
			t.Errorf("kickoff lacks %q", want)
		}
	}
	// The kickoff is a system message in the manager's thread.
	snap := w.chatSnapshot(mgr)
	if snap.Messages[0].Source != "system" || !strings.Contains(snap.Messages[0].Parts[0].Text, "[from system]") {
		t.Fatalf("%+v", snap.Messages[0])
	}

	// Tools: the wrong token and a stranger are refused; the right one works.
	if code, _ := w.toolWithToken(mgr, "nope", "get_work_state", nil, ""); code != 403 {
		t.Fatalf("bad token: %d", code)
	}
	if code, _ := w.tool("no-such-session", "get_work_state", nil, ""); code != 403 {
		t.Fatalf("unknown session: %d", code)
	}
	if code, _ := w.tool(mgr, "complete_work", nil, ""); code != 400 {
		t.Fatalf("a tool the manager does not have: %d", code)
	}
	state := w.mustTool(mgr, "get_work_state", nil, "")
	if state["policy_text"] == nil || state["work"].(map[string]any)["phase"] != "planning" {
		t.Fatalf("%v", state)
	}

	// ask_owner is async: an open item at once, the same call again is the same item.
	q := w.mustTool(mgr, "ask_owner", map[string]any{"questions": []any{map[string]any{"question": "Cache in Redis or in memory?", "options": []any{"Redis", "memory"}}}, "context": "p95 is dominated by the query"}, "ask-1")
	qid := int64(q["question"].(float64))
	if again := w.mustTool(mgr, "ask_owner", map[string]any{"questions": []any{"Cache in Redis or in memory?"}, "context": "x"}, "ask-1"); int64(again["question"].(float64)) != qid {
		t.Fatalf("idempotent: %v", again)
	}
	d = w.detail(id)
	if d.NeedsYou != 1 || len(d.OpenItems) != 1 || d.OpenItems[0].ID != qid || d.OpenItems[0].Kind != "owner_question" {
		t.Fatalf("%+v", d.OpenItems)
	}

	// The owner's answer reaches the agent exactly once, and the item closes.
	w.want(200, "POST", "/v1/work/"+id+"/answer", WorkAnswerRequest{Entry: qid, Answers: map[string]string{"Cache in Redis or in memory?": "memory"}}, nil)
	w.want(409, "POST", "/v1/work/"+id+"/answer", WorkAnswerRequest{Entry: qid, Text: "again"}, nil)
	w.pump("answer delivered", func() bool {
		for _, e := range w.entriesOf(id) {
			if e.Kind == "owner_answer" && e.DeliveredAt != nil {
				return true
			}
		}
		return false
	})
	w.pump("settled", func() bool { return true })
	if n := w.delivered("Answer to your question #" + itoa(qid)); n != 1 {
		t.Fatalf("the answer reached the agent %d times", n)
	}
	if d = w.detail(id); d.NeedsYou != 0 {
		t.Fatalf("%+v", d.OpenItems)
	}

	// Plan versions are visible, and one more owner message follows the same path.
	w.mustTool(mgr, "update_plan", map[string]any{"body": "Plan A: add a query cache.", "change_note": "first draft"}, "p1")
	w.mustTool(mgr, "update_plan", map[string]any{"body": "Plan B: add a query cache and an index.", "change_note": "found a missing index"}, "p2")
	var plans WorkPlans
	w.want(200, "GET", "/v1/work/"+id+"/plans", nil, &plans)
	if len(plans.Plans) != 2 || plans.Plans[0].State != "superseded" || plans.Plans[1].State != "current" || plans.Plans[1].Version != 2 {
		t.Fatalf("%+v", plans.Plans)
	}
	var p1 store.WorkPlan
	w.want(200, "GET", "/v1/work/"+id+"/plans/1", nil, &p1)
	w.want(404, "GET", "/v1/work/"+id+"/plans/9", nil, nil)
	if p1.Body != "Plan A: add a query cache." || w.detail(id).Plan.Version != 2 {
		t.Fatalf("%+v", p1)
	}

	// Moving the slider stores the new policy and delivers it to the manager once.
	w.want(200, "POST", "/v1/work/"+id+"/autonomy", WorkAutonomyRequest{Level: 9}, &d)
	if d.Work.Autonomy != 9 || d.Policy.Level != 9 || d.Policy.Name != "Strict" {
		t.Fatalf("%+v", d.Policy)
	}
	w.want(400, "POST", "/v1/work/"+id+"/autonomy", WorkAutonomyRequest{Level: 10}, nil)
	w.pump("policy delivered", func() bool { return w.delivered("Autonomy level 9") >= 1 })
	w.pump("policy acked", func() bool {
		for _, e := range w.entriesOf(id) {
			if e.Kind == "autonomy_changed" && e.DeliveredAt != nil {
				return true
			}
		}
		return false
	})
	if n := w.delivered("Autonomy level 9"); n != 1 {
		t.Fatalf("the policy message reached the agent %d times", n)
	}
	// The new policy governs decisions: at Strict an approach decision becomes a question.
	if r := w.mustTool(mgr, "post_checkpoint", map[string]any{"kind": "decision", "class": "approach", "title": "Use an LRU", "body": "simplest"}, "d1"); r["result"] != "ask" {
		t.Fatalf("%v", r)
	}

	// The ledger is readable in order and from a cursor.
	var all WorkEntries
	w.want(200, "GET", "/v1/work/"+id+"/entries", nil, &all)
	if len(all.Entries) < 8 || all.Last != all.Entries[len(all.Entries)-1].ID {
		t.Fatalf("%d entries", len(all.Entries))
	}
	var after WorkEntries
	w.want(200, "GET", "/v1/work/"+id+"/entries?after="+itoa(all.Entries[3].ID)+"&limit=2", nil, &after)
	if len(after.Entries) != 2 || after.Entries[0].ID != all.Entries[4].ID {
		t.Fatalf("%+v", after)
	}

	// Every change published a work event.
	seenMu.Lock()
	works := 0
	for _, e := range seen {
		if e.Type == "work" {
			if m, _ := e.Data.(map[string]string); m["id"] == id {
				works++
			}
		}
	}
	seenMu.Unlock()
	if works < 5 {
		t.Fatalf("only %d work events", works)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func (w *workHarness) entriesOf(id string) []store.WorkEntry {
	var all WorkEntries
	w.want(200, "GET", "/v1/work/"+id+"/entries", nil, &all)
	return all.Entries
}

func TestWorkEventsReachTheSSEStream(t *testing.T) {
	w := newWorkHarness(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req, _ := http.NewRequestWithContext(ctx, "GET", w.http.URL+"/v1/events", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	lines := make(chan string, 64)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	d := w.createWork()
	deadline := time.After(15 * time.Second)
	for {
		select {
		case l, ok := <-lines:
			if !ok {
				t.Fatal("stream closed")
			}
			if strings.Contains(l, `"type":"work"`) && strings.Contains(l, d.Work.ID) {
				return
			}
		case <-deadline:
			t.Fatal("no work event on the SSE stream")
		}
	}
}

func TestWorkSubmitApproveAndInterimHandoff(t *testing.T) {
	w := newWorkHarness(t)
	d := w.createWork()
	id, mgr := d.Work.ID, d.Work.ManagerSession
	w.want(409, "POST", "/v1/work/"+id+"/handoff-session", WorkHandoffRequest{}, nil)
	w.mustTool(mgr, "update_plan", map[string]any{"body": "Do X then Y.\nAcceptance: tests pass.", "change_note": "draft"}, "")
	if r := w.mustTool(mgr, "submit_plan", nil, ""); r["status"] != "awaiting_approval" {
		t.Fatalf("Balanced asks for approval: %v", r)
	}
	d = w.detail(id)
	if d.Work.Phase != "awaiting_approval" || d.NeedsYou != 1 || d.OpenItems[0].Kind != "approval_request" {
		t.Fatalf("%+v", d)
	}
	w.want(409, "POST", "/v1/work/"+id+"/approve", WorkApproveRequest{Version: 7}, nil)
	w.want(200, "POST", "/v1/work/"+id+"/approve", WorkApproveRequest{Version: 1}, &d)
	if (d.Work.Phase != "ready" && d.Work.Phase != "implementing") || d.Work.ApprovedVersion != 1 || d.NeedsYou != 0 {
		t.Fatalf("%+v", d.Work)
	}
	w.want(200, "POST", "/v1/work/"+id+"/approve", WorkApproveRequest{Version: 1}, nil) // idempotent

	var row sessions.Row
	w.want(200, "POST", "/v1/work/"+id+"/handoff-session", WorkHandoffRequest{Model: "opus"}, &row)
	if row.Role != "quick" || row.WorkID != id || row.Mode != "chat" || row.Policy != "" || row.Repo == "" {
		t.Fatalf("%+v", row.Session)
	}
	waitFor(t, "the plan reaches the new session", func() bool { return w.delivered("Do X then Y.") >= 1 })
	waitFor(t, "the work item starts its worker", func() bool { return len(w.detail(id).Sessions) == 3 })
	if d = w.detail(id); len(d.Sessions) != 3 { // manager, the worker the work item started, and this one
		t.Fatalf("the interim session counts with the work item: %+v", d.Sessions)
	}
}

func TestWorkAutonomyAtFreeReinHandsOffWithoutApproval(t *testing.T) {
	w := newWorkHarness(t)
	d := w.createWork(func(r *WorkCreateRequest) { r.Autonomy = 1 })
	mgr := d.Work.ManagerSession
	w.mustTool(mgr, "update_plan", map[string]any{"body": "plan", "change_note": "n"}, "")
	if r := w.mustTool(mgr, "submit_plan", nil, ""); r["status"] != "ready" {
		t.Fatalf("%v", r)
	}
	if d = w.detail(d.Work.ID); (d.Work.Phase != "ready" && d.Work.Phase != "implementing") || d.NeedsYou != 0 {
		t.Fatalf("%+v", d.Work)
	}
}

func TestWorkPolicyEndpoint(t *testing.T) {
	w := newWorkHarness(t)
	var p WorkPolicyReply
	w.want(200, "GET", "/v1/work/policy", nil, &p)
	if p.Default != 5 || len(p.Presets) != 9 || len(p.Classes) != 6 || p.Presets[0].Name != "Free rein" {
		t.Fatalf("%+v", p)
	}
	g := p.Presets[4].Groups
	if len(g.AsksFirst) == 0 || len(g.DecidesAndTells) == 0 || p.Presets[4].Policy.Gates["handoff"].Disposition != "ask" {
		t.Fatalf("%+v", g)
	}
}

func TestWorkPolicyEndpointListsTheDials(t *testing.T) {
	w := newWorkHarness(t)
	var p WorkPolicyReply
	w.want(200, "GET", "/v1/work/policy", nil, &p)
	if len(p.Dials) != 6 || p.Dials[0].ID != "discovery" || p.Dials[5].ID != "consult_rights" || len(p.Dials[0].Levels) != 5 || p.Dials[0].Levels[0].Label == "" {
		t.Fatalf("%+v", p.Dials)
	}
	for _, d := range p.Dials {
		if d.ID == work.DialCodeReview || d.ID == work.DialTestLevel {
			t.Fatalf("code review and testing are not offered: %+v", p.Dials)
		}
	}
	if p.Presets[4].Policy.Dials != work.PresetDials(5) || p.Presets[0].Policy.Dials.Discovery != 1 {
		t.Fatalf("each preset carries its dials: %+v", p.Presets[4].Policy.Dials)
	}
}

// The create and autonomy endpoints take dials, store them, return them, and refuse a dial out of
// 1 to 5 with 400. Code review and test level are stored at the strictest whatever is sent.
func TestWorkDialsOnCreateAndAutonomy(t *testing.T) {
	w := newWorkHarness(t)
	d := w.createWork(func(r *WorkCreateRequest) { r.Dials = &work.Dials{Discovery: 1, CodeReview: 3, TestLevel: 2} })
	if !d.Policy.Custom || d.Policy.Level != 5 || d.Policy.Dials.TestLevel != 5 || d.Policy.Dials.CodeReview != 5 || d.Policy.Dials.Discovery != 1 {
		t.Fatalf("%+v", d.Policy)
	}
	if got := w.detail(d.Work.ID).Policy; got.Dials != d.Policy.Dials || !got.Custom {
		t.Fatalf("stored: %+v", got)
	}
	quality := w.createWork(func(r *WorkCreateRequest) { r.Dials = &work.Dials{CodeReview: 3, TestLevel: 6} })
	if got := w.detail(quality.Work.ID).Policy; got.Custom || got.Dials != work.PresetDials(5) || got.Dials.CodeReview != 5 || got.Dials.TestLevel != 5 {
		t.Fatalf("code review 3 and test level 6 are stored as the strictest, and that is not fine-tuning: %+v", got)
	}
	same := w.createWork(func(r *WorkCreateRequest) { r.Autonomy = 9; r.Dials = ptrDials(work.PresetDials(9)) })
	if same.Policy.Custom || same.Policy.Name != "Strict" {
		t.Fatalf("a preset's own dials are not custom: %+v", same.Policy)
	}
	for _, bad := range []work.Dials{{Supervision: 6}, {Discovery: -1}} {
		req := WorkCreateRequest{Repo: w.repo, Objective: "x", Autonomy: 5, ManagerModel: "opus", Dials: ptrDials(bad)}
		w.want(400, "POST", "/v1/work", req, nil)
	}

	id := d.Work.ID
	var got WorkDetail
	w.want(200, "POST", "/v1/work/"+id+"/autonomy", WorkAutonomyRequest{Level: 7, Dials: &work.Dials{ConsultRights: 1}}, &got)
	if got.Work.Autonomy != 7 || !got.Policy.Custom || got.Policy.Dials.ConsultRights != 1 || got.Policy.Dials.TestLevel != 5 || got.Policy.ConsultGates["approach"].Disposition != "decide" {
		t.Fatalf("%+v", got.Policy)
	}
	w.want(200, "POST", "/v1/work/"+id+"/autonomy", WorkAutonomyRequest{Dials: &work.Dials{Discovery: 2, CodeReview: 1, TestLevel: 9}}, &got)
	if got.Work.Autonomy != 7 || got.Policy.Dials.Discovery != 2 || got.Policy.Dials.CodeReview != 5 || got.Policy.Dials.TestLevel != 5 {
		t.Fatalf("level 0 keeps the level, and code review and testing stay at the strictest: %+v", got.Policy)
	}
	w.want(400, "POST", "/v1/work/"+id+"/autonomy", WorkAutonomyRequest{Level: 7, Dials: &work.Dials{Supervision: 9}}, nil)
	w.want(400, "POST", "/v1/work/"+id+"/autonomy", WorkAutonomyRequest{}, nil)
	var reset WorkDetail
	w.want(200, "POST", "/v1/work/"+id+"/autonomy", WorkAutonomyRequest{Level: 7}, &reset)
	if reset.Policy.Custom || reset.Policy.Dials != work.PresetDials(7) {
		t.Fatalf("a level alone resets to the preset: %+v", reset.Policy)
	}
}

func ptrDials(d work.Dials) *work.Dials { return &d }

func TestWorkListAndSummary(t *testing.T) {
	w := newWorkHarness(t)
	d := w.createWork()
	w.mustTool(d.Work.ManagerSession, "ask_owner", map[string]any{"questions": []any{"Which?"}, "context": "c"}, "")
	var list WorkList
	w.want(200, "GET", "/v1/work", nil, &list)
	if len(list.Work) != 1 || list.Work[0].ID != d.Work.ID || list.Work[0].NeedsYou != 1 || list.Work[0].ManagerStatus == "" {
		t.Fatalf("%+v", list)
	}
	w.want(404, "GET", "/v1/work/nope", nil, nil)
}

func TestWorkProfileSurvivesRetryFallbackAndRestore(t *testing.T) {
	w := newWorkHarness(t)
	w.want(200, "POST", "/v1/settings", SettingRequest{Key: "claude_fallback", Value: "haiku"}, nil)
	d := w.createWork()
	mgr := d.Work.ManagerSession
	wantManagerArgv(t, "create", w.waitRoLaunches(1)[0])

	w.want(200, "POST", "/v1/sessions/"+mgr+"/retry", nil, nil)
	got := w.waitRoLaunches(2)
	wantManagerArgv(t, "retry", got[1])
	if !strings.Contains(got[1], "haiku") {
		t.Errorf("fallback model missing: %s", got[1])
	}
	// The token survives the relaunch: the same one, in the env and accepted by the daemon.
	if code, _ := w.tool(mgr, "get_work_state", nil, ""); code != 200 {
		t.Fatalf("%d", code)
	}

	// A restart restores the manager through the same profile.
	before := len(got)
	if before != 2 {
		t.Fatalf("create and retry are two launches, got %d", before)
	}
	w.restart(t, mgr)
	got = w.waitRoLaunches(before + 1)
	wantManagerArgv(t, "restore", got[before])
	if !strings.Contains(got[before], "--resume") {
		t.Errorf("restore should resume: %s", got[before])
	}
	wantReadonlySettings(t, "restore", mgr, w.repo)
	if code, _ := w.tool(mgr, "get_work_state", nil, ""); code != 200 {
		t.Fatalf("the token must keep working after a restart: %d", code)
	}
}

// restart stands in for the next daemon start: a new server over the same store, sessions restored,
// orchestrator started. The old one is stopped.
func (w *workHarness) restart(t *testing.T, resumable ...string) {
	t.Helper()
	old := w.srv
	stopWork(old)
	old.sess.Shutdown()
	for _, id := range resumable { // a resumable conversation has a transcript on disk
		row, err := old.store.GetSession(id)
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(w.home, ".claude", "projects", "x")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, row.ProviderSession+".jsonl"), []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	bus := events.New()
	next := &Server{store: old.store, bus: bus, mem: old.mem, quit: make(chan struct{}), loopDone: make(chan struct{}), stopped: make(chan struct{}),
		sess: sessions.New(old.store, bus, "guild")}
	next.sess.Profile = next.profileFor
	if err := next.sess.Restore(); err != nil {
		t.Fatal(err)
	}
	w.http.Close()
	mux := http.NewServeMux()
	next.routes(mux)
	w.http = httptest.NewServer(mux)
	w.srv = next
	w.tick = make(chan time.Time)
	t.Cleanup(next.sess.Shutdown)
	w.startOrchestrator(t, next)
}

func TestWorkDaemonRestartDoesNotDuplicateTheKickoff(t *testing.T) {
	w := newWorkHarness(t)
	d := w.createWork()
	id, mgr := d.Work.ID, d.Work.ManagerSession
	kick, _, _ := w.srv.store.EntryByIdem(work.KickoffKey(id))
	w.pump("kickoff delivered", func() bool {
		e, _ := w.srv.store.GetEntry(kick.ID)
		return e.DeliveredAt != nil
	})
	q := w.mustTool(mgr, "ask_owner", map[string]any{"questions": []any{"Redis or memory?"}, "context": "c"}, "")
	qid := int64(q["question"].(float64))
	w.mustTool(mgr, "update_plan", map[string]any{"body": "plan v1", "change_note": "n"}, "")
	before := len(w.logLines("msgs.log"))

	w.restart(t, mgr)
	wantManagerArgv(t, "restore", w.waitRoLaunches(2)[1])
	w.pump("resumed message sent", func() bool { return w.delivered("was resumed") >= 1 })
	w.pump("resumed message acked", func() bool { return len(w.logLines("msgs.log")) > before })
	for i := 0; i < 3; i++ { // more ticks change nothing
		w.pump("tick", func() bool { return true })
	}
	if n := w.delivered("(ledger #" + itoa(kick.ID) + ")"); n != 1 {
		t.Fatalf("the kickoff reached the agent %d times across a restart", n)
	}
	if n := w.delivered("was resumed"); n != 1 {
		t.Fatalf("the resumed message reached the agent %d times", n)
	}
	var resumed string
	for _, l := range w.logLines("msgs.log") {
		if strings.Contains(l, "was resumed") {
			resumed = l
		}
	}
	if !strings.Contains(resumed, "#"+itoa(qid)) || !strings.Contains(resumed, "Redis or memory?") {
		t.Fatalf("the resumed message lists the open question: %s", resumed)
	}
	// The ledger, the plan and the open item are all still there.
	d = w.detail(id)
	if d.Plan == nil || d.Plan.Body != "plan v1" || d.NeedsYou != 1 {
		t.Fatalf("%+v", d)
	}
	// And the new daemon keeps delivering: an owner message arrives once.
	w.want(200, "POST", "/v1/work/"+id+"/message", WorkMessageRequest{Text: "focus on the index"}, nil)
	w.pump("message delivered", func() bool { return w.delivered("focus on the index") >= 1 })
	w.pump("settle", func() bool { return true })
	if n := w.delivered("focus on the index"); n != 1 {
		t.Fatalf("%d", n)
	}
}

func TestWorkCancelClosesSessionsAndRemovesTheScratchTree(t *testing.T) {
	w := newWorkHarness(t)
	d := w.createWork()
	id, mgr := d.Work.ID, d.Work.ManagerSession
	tree := d.Sessions[0].Worktree
	if _, err := os.Stat(tree); err != nil {
		t.Fatal(err)
	}
	w.mustTool(mgr, "ask_owner", map[string]any{"questions": []any{"Which?"}, "context": "c"}, "")
	// Build output must not stop the removal.
	_ = os.WriteFile(filepath.Join(tree, "build.out"), []byte("x"), 0o644)
	w.want(200, "POST", "/v1/work/"+id+"/cancel", nil, &d)
	if d.Work.Phase != "cancelled" || !d.Work.Closed || d.NeedsYou != 0 {
		t.Fatalf("%+v", d.Work)
	}
	if _, err := os.Stat(tree); !os.IsNotExist(err) {
		t.Fatalf("the scratch tree must be force-removed: %v", err)
	}
	if row, err := w.srv.sess.Get(mgr); err != nil || !row.Closed {
		t.Fatalf("%+v %v", row.Closed, err)
	}
	if _, err := os.Stat(filepath.Join(paths.StateDir(), "work-token-"+mgr)); !os.IsNotExist(err) {
		t.Error("the token is removed with the work")
	}
	// Nothing more can change, and the tools are refused.
	w.want(409, "POST", "/v1/work/"+id+"/message", WorkMessageRequest{Text: "hi"}, nil)
	w.want(409, "POST", "/v1/work/"+id+"/autonomy", WorkAutonomyRequest{Level: 2}, nil)
	if code, _ := w.tool(mgr, "get_work_state", nil, ""); code != 403 {
		t.Fatalf("%d", code)
	}
	var list WorkList
	w.want(200, "GET", "/v1/work", nil, &list)
	if len(list.Work) != 0 {
		t.Fatalf("a cancelled item is not open: %+v", list.Work)
	}
	w.want(200, "POST", "/v1/work/"+id+"/cancel", nil, nil) // closing twice is fine
}

func TestWorkPauseResumeAndClose(t *testing.T) {
	w := newWorkHarness(t)
	d := w.createWork()
	id := d.Work.ID
	w.want(200, "POST", "/v1/work/"+id+"/pause", nil, &d)
	if !d.Work.Paused {
		t.Fatal("not paused")
	}
	w.want(200, "POST", "/v1/work/"+id+"/message", WorkMessageRequest{Text: "while paused"}, nil)
	for i := 0; i < 3; i++ {
		w.pump("tick", func() bool { return true })
	}
	if w.delivered("while paused") != 0 {
		t.Fatal("a paused work item delivers nothing")
	}
	w.want(200, "POST", "/v1/work/"+id+"/resume", nil, &d)
	w.pump("delivered after resume", func() bool { return w.delivered("while paused") >= 1 })
	w.want(200, "POST", "/v1/work/"+id+"/close", nil, &d)
	if !d.Work.Closed || d.Work.Phase == "cancelled" {
		t.Fatalf("%+v", d.Work)
	}
}

// The kind of commission is the master's to decide: a shape an older client sends is ignored, the
// owner's correction route is gone, and the master's own checkpoint still records it.
func TestWorkShapeIsTheMastersToDecide(t *testing.T) {
	w := newWorkHarness(t)
	var d WorkDetail
	w.want(200, "POST", "/v1/work", map[string]any{"repo": w.repo, "objective": "Make search faster.", "autonomy": 5, "manager_model": "opus", "shape": "solution"}, &d)
	if d.Work.Shape != "" || w.detail(d.Work.ID).Work.Shape != "" {
		t.Fatalf("a shape sent with the request is ignored: %+v", d.Work)
	}
	if code := w.call("POST", "/v1/work/"+d.Work.ID+"/shape", map[string]any{"shape": "experiment"}, nil); code != http.StatusNotFound && code != http.StatusMethodNotAllowed {
		t.Fatalf("the shape route is gone: %d %s", code, w.lastBody)
	}
	if w.detail(d.Work.ID).Work.Shape != "" {
		t.Fatal("nothing changed the shape")
	}
	w.mustTool(d.Work.ManagerSession, "post_checkpoint", map[string]any{"kind": "shape", "title": "exploratory", "body": "it is open ended"}, "")
	if w.detail(d.Work.ID).Work.Shape != "exploratory" {
		t.Fatal("the manager's judgement is recorded")
	}
}

func TestWorkAttachmentsAreSavedAndGivenToTheManager(t *testing.T) {
	w := newWorkHarness(t)
	d := w.createWork(func(r *WorkCreateRequest) {
		r.Attachments = []sessions.CreateAttachment{{Name: "log.txt", MediaType: "text/plain", Data: "aGVsbG8="}}
	})
	dir := filepath.Join(paths.StateDir(), "attachments", d.Work.ID)
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 {
		t.Fatalf("%v %v", files, err)
	}
	waitFor(t, "kickoff names the file", func() bool { return w.delivered(filepath.Join(dir, files[0].Name())) >= 1 })
	if !strings.Contains(w.waitRoLaunches(1)[0], "--add-dir "+dir) {
		t.Errorf("the manager must be able to read the attachments folder")
	}
}

func TestManagerWithoutItsWorkItemDoesNotStart(t *testing.T) {
	w := newWorkHarness(t)
	prof := w.srv.profileFor(store.Session{ID: "orphan", Role: "manager", Policy: "readonly", WorkID: "gone", RepoPath: w.repo, Worktree: w.repo})
	if prof.Err == nil {
		t.Fatalf("a manager whose work item is gone must not launch: %+v", prof)
	}
}

func TestWorkToolsAreRefusedForSessionsWithoutAWorkItem(t *testing.T) {
	w := newWorkHarness(t)
	row := w.newSession("plain")
	if code, _ := w.toolWithToken(row.ID, "anything", "get_work_state", nil, ""); code != 403 {
		t.Fatalf("%d", code)
	}
}

// Creating twice with the same key (a retried request) gives the one item and one manager.
func TestCreateWorkTwiceWithOneKeyMakesOneItem(t *testing.T) {
	w := newWorkHarness(t)
	first := w.createWork(func(r *WorkCreateRequest) { r.ClientKey = "k-1" })
	second := w.createWork(func(r *WorkCreateRequest) { r.ClientKey = "k-1" })
	if first.Work.ID != second.Work.ID {
		t.Fatalf("two items for one key: %s %s", first.Work.ID, second.Work.ID)
	}
	other := w.createWork(func(r *WorkCreateRequest) { r.ClientKey = "k-2" })
	if other.Work.ID == first.Work.ID {
		t.Fatal("a different key is a different item")
	}
	var list WorkList
	w.want(200, "GET", "/v1/work", nil, &list)
	if len(list.Work) != 2 {
		t.Fatalf("%d items", len(list.Work))
	}
}

// A work item saved without its manager (the daemon stopped before creating it) gets the manager
// from the orchestrator, and the kickoff is delivered to it.
func TestAWorkItemSavedWithoutItsManagerGetsOne(t *testing.T) {
	w := newWorkHarness(t)
	mgr := "lost-manager-session"
	wk := store.Work{ID: "w-lost", Title: "Lost", Repo: w.repo, Objective: "do the thing", Autonomy: 5, PolicyJSON: work.Resolve(5).Marshal(), Phase: work.PhasePlanning, ManagerSession: mgr}
	if err := w.srv.store.SaveWork(wk); err != nil {
		t.Fatal(err)
	}
	if _, _, err := w.srv.store.AppendEntry(store.WorkEntry{WorkID: wk.ID, Kind: work.KindDirective, FromRole: work.RoleSystem, ToRole: work.RoleManager,
		Title: "Kickoff", Body: work.KickoffMessage(wk, work.Resolve(5), nil, ""), IdemKey: work.KickoffKey(wk.ID)}); err != nil {
		t.Fatal(err)
	}
	w.pump("the manager is created and the kickoff reaches it", func() bool {
		if _, err := w.srv.sess.Get(mgr); err != nil {
			return false
		}
		e, ok, _ := w.srv.store.EntryByIdem(work.KickoffKey(wk.ID))
		return ok && e.DeliveredAt != nil
	})
	// The repaired manager's start is in the ledger once, with the model it runs on.
	rec, err := w.srv.store.GetSession(mgr)
	if err != nil {
		t.Fatal(err)
	}
	started := entriesOfKind(w.entriesOf(wk.ID), work.KindSessionStarted)
	if len(started) != 1 || started[0].Data["session"] != mgr || started[0].Data["role"] != work.RoleManager || started[0].Data["model"] != rec.Model {
		t.Fatalf("one session_started for the repaired manager on %q: %+v", rec.Model, started)
	}
}

// Creating a job records which model and effort its planner runs on, once, in the ledger, so the
// job's analytics keep it after the session is deleted.
func TestWorkCreateRecordsThePlannerStart(t *testing.T) {
	w := newWorkHarness(t)
	d := w.createWork()
	row := d.Sessions[0]
	started := entriesOfKind(w.entriesOf(d.Work.ID), work.KindSessionStarted)
	if len(started) != 1 {
		t.Fatalf("one session_started: %+v", started)
	}
	e := started[0]
	if e.Data["session"] != row.ID || e.Data["role"] != work.RoleManager || e.Data["model"] != row.Model || e.Data["effort"] != row.Effort || e.Data["tool"] != row.Tool ||
		e.FromRole != work.RoleSystem || e.ToRole != work.RoleOwner {
		t.Fatalf("%+v (session %+v)", e, row.Session)
	}
	// Reconciles (and the repair path, which finds the manager running) write no second one.
	w.srv.orch.Load().Reconcile(d.Work.ID)
	if n := len(entriesOfKind(w.entriesOf(d.Work.ID), work.KindSessionStarted)); n != 1 {
		t.Fatalf("%d session_started entries", n)
	}
}
