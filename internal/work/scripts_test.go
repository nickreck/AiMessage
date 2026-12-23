//go:build integration

package work

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/agents"
	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
)

// shPython puts a python3 first on PATH that runs its script with sh, so these tests do not depend
// on the Python of the machine and the owner's scripts here are shell.
func shPython(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "python3"), []byte("#!/bin/sh\nexec sh \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	setPath(t, dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// setPath changes PATH for the test and forgets the agent binaries found on the old one, now and
// when the test ends.
func setPath(t *testing.T, path string) {
	t.Helper()
	t.Setenv("PATH", path)
	agents.ForgetCached()
	t.Cleanup(agents.ForgetCached)
}

// scriptSvc is a service with routing and a planned work item "s" whose recorded rubrics carry the
// given estimating and routing scripts.
func scriptSvc(t *testing.T, estimating, routing []factory.RubricCheck) *svcFixture {
	t.Helper()
	shPython(t)
	f := newSvc(t, 5)
	f.Routing = func(store.Work) RoutingEnv { return newTestEnv(factory.Budget{}) }
	f.ScriptTimeout = 15 * time.Second
	r := factory.DefaultRubrics()
	r.EstimatingScripts, r.RoutingScripts = estimating, routing
	f.addWork(t, "s", &r)
	if _, err := f.Call("s", RoleManager, "update_plan", map[string]any{"body": "Plan.", "change_note": "first", "change_class": "plan_revision"}, ""); err != nil {
		t.Fatal(err)
	}
	return f
}

// twoPieces is the graph argument of two independent one-file pieces a and b with no fact true;
// edit changes a piece's JSON before it is sent.
func twoPieces(edit func(id string, p map[string]any)) map[string]any {
	var pieces []any
	for _, id := range []string{"a", "b"} {
		p := map[string]any{"id": id, "title": "Piece " + id, "kind": "backend", "model": "sonnet", "scope": []any{"pkg/" + id + ".go"},
			"acceptance": []any{"tests pass"}, "facts": answers(factory.DefaultGrading().FactIDs())}
		if edit != nil {
			edit(id, p)
		}
		pieces = append(pieces, p)
	}
	return map[string]any{"graph": map[string]any{"pieces": pieces}}
}

func (f *svcFixture) submitGraph(t *testing.T, workID string, args map[string]any) map[string]any {
	t.Helper()
	out, err := f.Call(workID, RoleManager, "submit_plan_graph", args, "")
	if err != nil {
		t.Fatalf("submit_plan_graph: %v", err)
	}
	return out.(map[string]any)
}

// storedGraph is the newest stored graph of a work item and its rows.
func (f *svcFixture) storedGraph(t *testing.T, workID string) (factory.Graph, []store.WorkPiece) {
	t.Helper()
	g, ok, err := f.st.LatestGraph(workID, 0)
	if err != nil || !ok {
		t.Fatalf("no graph: %v %v", ok, err)
	}
	var graph factory.Graph
	if err := json.Unmarshal([]byte(g.GraphJSON), &graph); err != nil {
		t.Fatal(err)
	}
	rows, err := f.st.Pieces(workID, g.Version)
	if err != nil {
		t.Fatal(err)
	}
	return graph, rows
}

func echoScript(name, stdout string) factory.RubricCheck {
	return factory.RubricCheck{Name: name, Script: fmt.Sprintf("cat > /dev/null\necho '%s'\n", stdout)}
}

// An estimating script's facts are stored on the pieces it names and raise their grade and cost;
// the other pieces are graded as without it.
func TestEstimatingScriptFactsRaiseTheNamedPieces(t *testing.T) {
	plain := scriptSvc(t, nil, nil)
	plain.submitGraph(t, "s", twoPieces(nil))
	base, _ := plain.Graph("s")

	f := scriptSvc(t, []factory.RubricCheck{echoScript("risky", `{"b": ["no_precedent", "handles_secrets_or_credentials"]}`)}, nil)
	reply := f.submitGraph(t, "s", twoPieces(nil))
	if _, failed := reply["failed_scripts"]; failed || strings.Contains(reply["note"].(string), "failed") {
		t.Fatalf("nothing failed: %+v", reply)
	}
	graph, _ := f.storedGraph(t, "s")
	want := []factory.CodeFact{{ID: "no_precedent", Reason: "script risky"}, {ID: "handles_secrets_or_credentials", Reason: "script risky"}}
	if len(graph.Pieces[0].ScriptFacts) != 0 || fmt.Sprint(graph.Pieces[1].ScriptFacts) != fmt.Sprint(want) {
		t.Fatalf("stored script facts: a %+v, b %+v", graph.Pieces[0].ScriptFacts, graph.Pieces[1].ScriptFacts)
	}
	got, _ := f.Graph("s")
	a, b, a0, b0 := got.Pieces[0], got.Pieces[1], base.Pieces[0], base.Pieces[1]
	if a.Grade != a0.Grade || a.EstHighMicros != a0.EstHighMicros || a.Model != a0.Model {
		t.Fatalf("a was not named: %+v vs %+v", a, a0)
	}
	if b.Grade <= b0.Grade || b.EstHighMicros <= b0.EstHighMicros || got.EstHighMicros <= base.EstHighMicros || got.PlanGrade <= base.PlanGrade {
		t.Fatalf("b's grade and cost must rise: grade %d -> %d, high %d -> %d", b0.Grade, b.Grade, b0.EstHighMicros, b.EstHighMicros)
	}
	var reasons []string
	for _, fr := range b.GradeDetail.Facts {
		reasons = append(reasons, fr.Reason)
	}
	if !strings.Contains(strings.Join(reasons, ","), "script risky") {
		t.Fatalf("the grade shows the script's reason: %+v", b.GradeDetail.Facts)
	}
}

// A routing script's builder beats the planner's model whatever the tier, the reason names the
// script, and per field the first script by file name wins.
func TestRoutingScriptsChooseTheModels(t *testing.T) {
	f := scriptSvc(t, nil, []factory.RubricCheck{
		echoScript("a-first", `{"a": {"builder": "sonnet"}, "b": {"builder": "opus"}}`),
		echoScript("b-second", `{"a": {"builder": "haiku", "reviewer": "haiku"}, "b": {"reviewer": "opus"}}`),
	})
	f.submitGraph(t, "s", twoPieces(func(id string, p map[string]any) {
		if id == "a" {
			p["model"], p["reviewer_model"] = "haiku", "sonnet"
		}
	}))
	graph, rows := f.storedGraph(t, "s")
	if got := *graph.Pieces[0].ScriptRoute; got != (factory.ScriptRoute{Builder: "sonnet", BuilderScript: "a-first", Reviewer: "haiku", ReviewerScript: "b-second"}) {
		t.Fatalf("a: %+v", got)
	}
	if got := *graph.Pieces[1].ScriptRoute; got != (factory.ScriptRoute{Builder: "opus", BuilderScript: "a-first", Reviewer: "opus", ReviewerScript: "b-second"}) {
		t.Fatalf("b: %+v", got)
	}
	var a, b factory.Assignment
	_ = json.Unmarshal([]byte(rows[0].AssignmentJSON), &a)
	_ = json.Unmarshal([]byte(rows[1].AssignmentJSON), &b)
	// a is grade 1: the script's choice beats the planner's haiku.
	if a.Model != "sonnet" || a.PreferredScript != "a-first" || !strings.Contains(a.Reason, "the routing script a-first chose sonnet/default") {
		t.Fatalf("a: %+v", a)
	}
	// opus for a grade 1 piece stands too: the tier does not limit a script's choice.
	if b.Model != "opus" || b.PreferredScript != "a-first" || !strings.Contains(b.Reason, "the routing script a-first chose opus/default") {
		t.Fatalf("b: %+v", b)
	}
	// The script's reviewer beats the planner's reviewer_model.
	if c := factory.ChooseReviewer(graph.Pieces[0], "sonnet", testAvail{}, factory.CatalogPrices{}); c.Model != "haiku" || c.By != factory.ReviewerByScript {
		t.Fatalf("a's reviewer: %+v", c)
	}
}

// The scripts read the graph on stdin, are told the repository and run in a fresh folder of their
// own that is removed afterwards.
func TestScriptsGetTheGraphOnStdin(t *testing.T) {
	out := t.TempDir()
	record := func(name string) factory.RubricCheck {
		return factory.RubricCheck{Name: name, Script: fmt.Sprintf("cat > %q\npwd > %q\nls -A >> %q\n", filepath.Join(out, name+".json"), filepath.Join(out, name+".pwd"), filepath.Join(out, name+".pwd"))}
	}
	f := scriptSvc(t, []factory.RubricCheck{record("est")}, []factory.RubricCheck{record("route")})
	repo := t.TempDir()
	f.RepoPath = func(store.Work) (string, error) { return repo, nil }
	f.submitGraph(t, "s", twoPieces(func(id string, p map[string]any) {
		if id == "b" {
			p["depends_on"] = []any{"a"}
			p["facts"].(map[string]any)["new_mechanism"] = map[string]any{"yes": true, "evidence": "e"}
		}
	}))
	var est factory.EstimatingInput
	raw, _ := os.ReadFile(filepath.Join(out, "est.json"))
	if err := json.Unmarshal(raw, &est); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	if est.Repo != repo || len(est.Facts) != len(factory.DefaultGrading().FactIDs()) || len(est.Pieces) != 2 || est.Pieces[1].ID != "b" || est.Pieces[1].DependsOn[0] != "a" {
		t.Fatalf("estimating input: %+v", est)
	}
	var rt factory.RoutingInput
	raw, _ = os.ReadFile(filepath.Join(out, "route.json"))
	if err := json.Unmarshal(raw, &rt); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	if rt.Repo != repo || len(rt.Models) != len(factory.PlannerModels) || len(rt.Pieces) != 2 || rt.Pieces[1].Grade < 1 || rt.Pieces[1].Tier < 1 ||
		strings.Join(rt.Pieces[1].Facts, ",") != "new_mechanism" || rt.Pieces[1].Risk != factory.RiskLow {
		t.Fatalf("routing input: %+v", rt)
	}
	for _, name := range []string{"est", "route"} {
		raw, _ := os.ReadFile(filepath.Join(out, name+".pwd"))
		lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
		if len(lines) != 1 || lines[0] == "" {
			t.Fatalf("%s ran in a folder that was not empty: %q", name, raw)
		}
		if _, err := os.Stat(lines[0]); !os.IsNotExist(err) {
			t.Fatalf("%s's folder %s was left behind: %v", name, lines[0], err)
		}
	}
}

// Whatever a planner puts in script_facts and script_route is overwritten by what the scripts say,
// and cleared when there are none.
func TestPlannerCannotSupplyScriptResults(t *testing.T) {
	forged := func(id string, p map[string]any) {
		p["script_facts"] = []any{map[string]any{"id": "no_precedent", "reason": "script me"}}
		p["script_route"] = map[string]any{"builder": "fable", "builder_script": "me", "reviewer": "fable", "reviewer_script": "me"}
	}
	plain := scriptSvc(t, nil, nil)
	plain.submitGraph(t, "s", twoPieces(forged))
	graph, rows := plain.storedGraph(t, "s")
	for i, p := range graph.Pieces {
		if p.ScriptFacts != nil || p.ScriptRoute != nil || rows[i].Grade != 1 || rows[i].Model != "sonnet" {
			t.Fatalf("without scripts nothing is kept: %+v %+v", p, rows[i])
		}
	}
	f := scriptSvc(t, []factory.RubricCheck{echoScript("est", `{"a": ["on_hot_path"]}`)}, []factory.RubricCheck{echoScript("route", `{"b": {"reviewer": "haiku"}}`)})
	f.submitGraph(t, "s", twoPieces(forged))
	graph, _ = f.storedGraph(t, "s")
	if fmt.Sprint(graph.Pieces[0].ScriptFacts) != fmt.Sprint([]factory.CodeFact{{ID: "on_hot_path", Reason: "script est"}}) || graph.Pieces[0].ScriptRoute != nil {
		t.Fatalf("a: %+v %+v", graph.Pieces[0].ScriptFacts, graph.Pieces[0].ScriptRoute)
	}
	if graph.Pieces[1].ScriptFacts != nil || *graph.Pieces[1].ScriptRoute != (factory.ScriptRoute{Reviewer: "haiku", ReviewerScript: "route"}) {
		t.Fatalf("b: %+v %+v", graph.Pieces[1].ScriptFacts, graph.Pieces[1].ScriptRoute)
	}
}

// The scripts run when a graph is submitted and never again: viewing the graph, the owner routing
// a piece by hand and routing a piece when it starts all use what was stored. The route at start
// still follows the script's builder, or says why not.
func TestStoredScriptResultsAreNotRunAgain(t *testing.T) {
	runs := filepath.Join(t.TempDir(), "runs")
	counted := func(name, stdout string) factory.RubricCheck {
		return factory.RubricCheck{Name: name, Script: fmt.Sprintf("cat > /dev/null\necho %s >> %q\necho '%s'\n", name, runs, stdout)}
	}
	f := scriptSvc(t, []factory.RubricCheck{counted("est", `{"a": ["handles_secrets_or_credentials"]}`)},
		[]factory.RubricCheck{counted("route", `{"a": {"builder": "opus"}, "b": {"builder": "sonnet"}}`)})
	f.submitGraph(t, "s", twoPieces(nil))
	count := func() string { raw, _ := os.ReadFile(runs); return strings.TrimSpace(string(raw)) }
	if got := count(); got != "est\nroute" {
		t.Fatalf("each script runs once on submit: %q", got)
	}
	first, _ := f.Graph("s")
	again, _ := f.Graph("s")
	j1, _ := json.Marshal(first.Pieces)
	j2, _ := json.Marshal(again.Pieces)
	if string(j1) != string(j2) || first.Pieces[0].Grade < 4 {
		t.Fatalf("viewing is stable and keeps the script's facts: %+v", first.Pieces[0])
	}
	graph, rows := f.storedGraph(t, "s")
	w, _ := f.st.GetWork("s")
	gx := &ExecGraph{Version: 1, Graph: graph, Rows: rows}
	a, err := f.RouteForStart(w, gx, rows[0])
	if err != nil || a.Model != "opus" || !strings.Contains(a.Reason, "the routing script route chose opus/default") {
		t.Fatalf("a starts on the script's builder: %+v %v", a, err)
	}
	f.Routing = func(store.Work) RoutingEnv { return envMissing("sonnet") }
	b, err := f.RouteForStart(w, gx, rows[1])
	if err != nil || !b.Blocked() || !strings.Contains(b.Reason, "the routing script route chose sonnet/default but it cannot take the piece") {
		t.Fatalf("b's script builder is not installed at start, so the piece is blocked: %+v %v", b, err)
	}
	if _, err := f.RoutePiece("s", "b", "haiku", "low"); err != nil {
		t.Fatal(err)
	}
	if got := count(); got != "est\nroute" {
		t.Fatalf("the scripts ran again: %q", got)
	}
}

// A script that fails is left out whole: the graph is still graded, routed and stored without it,
// the owner gets a script_failed entry with the end of its output, and the planner is told.
func TestAFailingScriptIsLeftOut(t *testing.T) {
	good := echoScript("good", `{"b": ["on_hot_path"]}`)
	cases := []struct {
		name    string
		routing bool
		script  string
		noPy    bool
		// timeout is how long each script may run; 15 seconds when zero.
		timeout time.Duration
		reason  string
		output  string
	}{
		{name: "non-zero exit", script: "echo diagnostic >&2\nexit 3\n", reason: "it exited with status 3", output: "diagnostic"},
		{name: "timeout", script: "echo diagnostic\nsleep 30\n", timeout: 300 * time.Millisecond, reason: "the script was stopped after 300ms", output: "diagnostic"},
		{name: "invalid JSON", script: "echo diagnostic >&2\necho '{\"a\": [nope'\n", reason: "it did not print valid JSON", output: "diagnostic"},
		{name: "unknown piece", script: "echo diagnostic >&2\necho '{\"a\": [\"no_precedent\"], \"ghost\": [\"no_precedent\"]}'\n", reason: `it named the unknown piece "ghost"`, output: "diagnostic"},
		{name: "unknown fact", script: "echo diagnostic >&2\necho '{\"a\": [\"no_precedent\", \"made_up\"]}'\n", reason: `it named the unknown fact "made_up" for piece "a"`, output: "diagnostic"},
		{name: "unknown model", routing: true, script: "echo diagnostic >&2\necho '{\"a\": {\"builder\": \"opus\", \"reviewer\": \"gpt-9\"}}'\n", reason: `it named the unknown model "gpt-9" for piece "a"`, output: "diagnostic"},
		{name: "stdout over 64 KB", script: "head -c 70000 /dev/zero | tr '\\0' x\necho diagnostic >&2\n", reason: "it printed more than 64 KB", output: "diagnostic"},
		{name: "no python3", noPy: true, script: "echo '{\"a\": [\"no_precedent\"]}'\n", reason: "python3 was not found on this Mac"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bad := factory.RubricCheck{Name: "bad", Script: "cat > /dev/null\n" + c.script}
			est, route := []factory.RubricCheck{bad, good}, []factory.RubricCheck(nil)
			use := "estimating"
			if c.routing {
				est, route, use = []factory.RubricCheck{good}, []factory.RubricCheck{bad}, "routing"
			}
			f := scriptSvc(t, est, route)
			if c.timeout > 0 {
				f.ScriptTimeout = c.timeout
			}
			if c.noPy {
				setPath(t, t.TempDir())
			}
			reply := f.submitGraph(t, "s", twoPieces(nil))
			graph, rows := f.storedGraph(t, "s")
			if len(rows) != 2 {
				t.Fatalf("the graph is stored: %+v", rows)
			}
			if a := graph.Pieces[0]; a.ScriptFacts != nil || a.ScriptRoute != nil || rows[0].Grade != 1 {
				t.Fatalf("the failing script's whole output is dropped: %+v %+v grade %d", a.ScriptFacts, a.ScriptRoute, rows[0].Grade)
			}
			if !c.noPy && fmt.Sprint(graph.Pieces[1].ScriptFacts) != fmt.Sprint([]factory.CodeFact{{ID: "on_hot_path", Reason: "script good"}}) {
				t.Fatalf("the good script still counts: %+v", graph.Pieces[1].ScriptFacts)
			}
			note, _ := reply["note"].(string)
			failed := []string{use + "/bad"}
			if c.noPy { // the good script cannot run either
				failed = append(failed, use+"/good")
			}
			if !strings.Contains(note, use+" script bad ("+c.reason) || !strings.Contains(note, "the owner was told") || fmt.Sprint(reply["failed_scripts"]) != fmt.Sprint(failed) {
				t.Fatalf("the planner is told: %+v", reply)
			}
			es := f.kinds2(t, "s", KindScriptFailed)
			var mine []store.WorkEntry
			for _, e := range es {
				if e.Data["script"] == "bad" {
					mine = append(mine, e)
				}
			}
			if len(mine) != 1 {
				t.Fatalf("one entry for the failed script: %+v", es)
			}
			e := mine[0]
			if e.ToRole != RoleOwner || e.Title != "Your "+use+" script bad failed" || e.Data["use"] != use || !strings.Contains(e.Data["reason"].(string), c.reason) ||
				!strings.Contains(e.Body, c.reason) || !strings.Contains(e.Data["output"].(string), c.output) || !strings.Contains(e.Body, c.output) {
				t.Fatalf("the owner's entry: %+v\n%s", e.Data, e.Body)
			}
			// Submitting the same graph again records nothing new.
			f.submitGraph(t, "s", twoPieces(nil))
			if n := len(f.kinds2(t, "s", KindScriptFailed)); n != len(es) {
				t.Fatalf("the same failure was recorded again: %d -> %d", len(es), n)
			}
		})
	}
}

// With no script and no planner choice nobody chose a builder, and there is no table to fall back
// on: the piece is blocked and the owner decides.
func TestAPieceNobodyChoseABuilderForIsBlocked(t *testing.T) {
	f := scriptSvc(t, nil, nil)
	f.submitGraph(t, "s", twoPieces(func(id string, p map[string]any) { delete(p, "model") }))
	_, rows := f.storedGraph(t, "s")
	for _, r := range rows {
		if r.Status != store.PieceStatusBlocked || !strings.Contains(r.BlockedReason, "no routing rubric chose a builder") {
			t.Fatalf("%+v", r)
		}
	}
}
