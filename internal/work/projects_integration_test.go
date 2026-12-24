//go:build integration

package work

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
)

// projectsSvc is a service whose work item w1 changes "r" and "mobile", with routing and a plan.
// The mobile project's recorded rubrics make pkg/billing/** sensitive there, and only there.
func projectsSvc(t *testing.T) *svcFixture {
	t.Helper()
	f := newSvc(t, 5)
	f.Routing = func(store.Work) RoutingEnv { return newTestEnv(factory.Budget{}) }
	mobile := store.WorkRepo{Repo: "mobile", Base: "main"}
	rub := factory.DefaultRubrics()
	rub.Sensitive = map[string]string{"pkg/billing/**": "changes_billing_budget_or_pricing"}
	RecordRepoRubrics(&mobile, rub)
	if _, err := f.st.UpdateWork("w1", func(w *store.Work) error { w.ExtraRepos = []store.WorkRepo{mobile}; return nil }); err != nil {
		t.Fatal(err)
	}
	f.call(t, "update_plan", map[string]any{"body": "Plan.", "change_note": "first", "change_class": "plan_revision"}, "")
	return f
}

// planned is a piece of a test graph: the project it names ("" leaves repo out) and its scope.
type planned struct{ repo, scope string }

// piecesArgs is a submit_plan_graph argument of independent pieces pa, pb, ... as planned.
func piecesArgs(pieces ...planned) map[string]any {
	var out []any
	for i, pl := range pieces {
		p := map[string]any{"id": "p" + string(rune('a'+i)), "title": "Piece", "kind": "backend", "model": "sonnet", "scope": []any{pl.scope},
			"acceptance": []any{"tests pass"}, "facts": answers(factory.DefaultGrading().FactIDs())}
		if pl.repo != "" {
			p["repo"] = pl.repo
		}
		out = append(out, p)
	}
	return map[string]any{"graph": map[string]any{"pieces": out}}
}

// A graph across projects stores each piece's project (the main one as ""), lets pieces of
// different projects share a path, grades each with its own project's sensitive paths and shows
// the project in the graph view.
func TestPlanGraphAcrossProjects(t *testing.T) {
	f := projectsSvc(t)
	f.submitGraph(t, "w1", piecesArgs(planned{"", "pkg/billing/rates.go"}, planned{"r", "pkg/other.go"}, planned{"mobile", "pkg/billing/rates.go"}))
	graph, rows := f.storedGraph(t, "w1")
	repos := map[string]string{}
	for _, r := range rows {
		repos[r.ID] = r.Repo
	}
	if want := map[string]string{"pa": "", "pb": "", "pc": "mobile"}; !reflect.DeepEqual(repos, want) {
		t.Fatalf("stored piece repos %v, want %v (the main project named or not is \"\")", repos, want)
	}
	if graph.Pieces[1].Repo != "" || graph.Pieces[2].Repo != "mobile" {
		t.Fatalf("the stored graph has repos %q, %q", graph.Pieces[1].Repo, graph.Pieces[2].Repo)
	}
	view, err := f.Graph("w1")
	if err != nil || view == nil || view.Pieces[2].Repo != "mobile" || view.Pieces[0].Repo != "" {
		t.Fatalf("the graph view: %+v, %v", view, err)
	}
	sensitive := func(i int) bool {
		return slices.ContainsFunc(view.Pieces[i].GradeDetail.Facts, func(r factory.FactResult) bool {
			return r.ID == "changes_billing_budget_or_pricing" && r.SetBy == "code"
		})
	}
	if sensitive(0) || !sensitive(2) {
		t.Fatalf("the billing fact is set on main %v and mobile %v; want it only on mobile, whose rubrics make the path sensitive", sensitive(0), sensitive(2))
	}
}

// Two independent pieces with the same path in the same extra project conflict, and a project
// outside the work is refused; neither graph is stored.
func TestPlanGraphRefusesOverlapInOneProjectAndUnknownProjects(t *testing.T) {
	f := projectsSvc(t)
	for name, c := range map[string]struct {
		args map[string]any
		want string
	}{
		"same project":    {piecesArgs(planned{"mobile", "pkg/x.go"}, planned{"mobile", "pkg/x.go"}), `pieces "pa" and "pb" are independent but their scopes overlap`},
		"unknown project": {piecesArgs(planned{"", "pkg/x.go"}, planned{"cloud", "pkg/y.go"}), `repo "cloud" is not a project of this work: name a project by its name as get_work_state lists it, one of r (the main one, also when repo is left out), mobile`},
	} {
		_, err := f.Call("w1", RoleManager, "submit_plan_graph", c.args, "")
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
	if _, ok, _ := f.st.LatestGraph("w1", 0); ok {
		t.Fatal("a refused graph was stored")
	}
}

// A graph of a one-project work item that names another project is refused.
func TestPlanGraphOfOneProjectRefusesAnotherProject(t *testing.T) {
	f := newSvc(t, 5)
	f.Routing = func(store.Work) RoutingEnv { return newTestEnv(factory.Budget{}) }
	f.call(t, "update_plan", map[string]any{"body": "Plan.", "change_note": "first", "change_class": "plan_revision"}, "")
	_, err := f.Call("w1", RoleManager, "submit_plan_graph", piecesArgs(planned{"mobile", "pkg/x.go"}), "")
	if err == nil || !strings.Contains(err.Error(), "one of r (the main one, also when repo is left out)") {
		t.Fatalf("submit_plan_graph = %v", err)
	}
	f.submitGraph(t, "w1", piecesArgs(planned{"", "pkg/x.go"}, planned{"r", "pkg/y.go"}))
}

// A revision cannot move a piece that started to another project.
func TestPlanGraphKeepsAStartedPieceInItsProject(t *testing.T) {
	f := projectsSvc(t)
	f.submitGraph(t, "w1", piecesArgs(planned{"mobile", "pkg/x.go"}))
	if _, _, err := f.st.ChangePiece("w1", 1, "pa", nil, func(p *store.WorkPiece) bool { p.Status = store.PieceStatusBuilding; return true }); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.UpdateWork("w1", func(w *store.Work) error { w.ApprovedVersion = 1; return nil }); err != nil {
		t.Fatal(err)
	}
	f.call(t, "update_plan", map[string]any{"body": "Plan 2.", "change_note": "second", "change_class": "plan_revision"}, "")
	_, err := f.Call("w1", RoleManager, "submit_plan_graph", piecesArgs(planned{"", "pkg/x.go"}), "")
	if err == nil || !strings.Contains(err.Error(), "moves pieces that already started to another project: pa") {
		t.Fatalf("moving a started piece: %v", err)
	}
	f.submitGraph(t, "w1", piecesArgs(planned{"mobile", "pkg/y.go"}))
}

// DeclaredScopes are those of one project's pieces.
func TestDeclaredScopesArePerProject(t *testing.T) {
	f := projectsSvc(t)
	f.submitGraph(t, "w1", piecesArgs(planned{"", "pkg/main.go"}, planned{"mobile", "app/**"}))
	w := f.work(t)
	if got := f.DeclaredScopes(w, ""); !slices.Equal(got, []string{"pkg/main.go"}) {
		t.Errorf("main scopes %v", got)
	}
	if got := f.DeclaredScopes(w, "mobile"); !slices.Equal(got, []string{"app/**"}) {
		t.Errorf("mobile scopes %v", got)
	}
	if got := f.DeclaredScopes(w, "cloud"); len(got) != 0 || got == nil {
		t.Errorf("a project without pieces has scopes %v", got)
	}
}

// get_work_state lists every project of work in several, with the master's scratch folder in
// each; a one-project item has no list.
func TestWorkStateListsTheProjects(t *testing.T) {
	f := projectsSvc(t)
	if err := f.st.SaveSession(store.Session{ID: "m1", Name: "Plan", Repo: "r", Worktree: "/scratch/r", Role: "manager", WorkID: "w1",
		ExtraWorktrees: []store.SessionWorktree{{Repo: "mobile", Worktree: "/scratch/mobile"}}}); err != nil {
		t.Fatal(err)
	}
	got := f.call(t, "get_work_state", nil, "")["repos"]
	want := []map[string]any{{"repo": "r", "base": "", "main": true, "scratch": "/scratch/r"}, {"repo": "mobile", "base": "main", "main": false, "scratch": "/scratch/mobile"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("repos = %#v, want %#v", got, want)
	}

	one := newSvc(t, 5)
	if _, ok := one.call(t, "get_work_state", nil, "")["repos"]; ok {
		t.Fatal("a one-project item lists repos")
	}
}

// refresh_workspace refreshes the project it is asked for, a piece's own project with piece, and
// refuses a project outside the work.
func TestRefreshWorkspacePicksTheProject(t *testing.T) {
	f := projectsSvc(t)
	f.submitGraph(t, "w1", piecesArgs(planned{"mobile", "pkg/x.go"}))
	if _, _, err := f.st.ChangePiece("w1", 1, "pa", nil, func(p *store.WorkPiece) bool { p.Branch = "agent/w1-pa"; return true }); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.UpdateWork("w1", func(w *store.Work) error { w.IntegrationBranch, w.ApprovedVersion = "agent/w1", 1; return nil }); err != nil {
		t.Fatal(err)
	}
	type asked struct {
		project int
		ref     string
	}
	var got []asked
	f.Refresh = func(_ store.Work, project int, ref string) (RefreshResult, error) {
		got = append(got, asked{project, ref})
		return RefreshResult{SHA: "abc", Ref: ref}, nil
	}
	f.call(t, "refresh_workspace", map[string]any{}, "")
	f.call(t, "refresh_workspace", map[string]any{"repo": "mobile"}, "")
	f.call(t, "refresh_workspace", map[string]any{"piece": "pa"}, "")
	if want := []asked{{0, ""}, {1, ""}, {1, "agent/w1-pa"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("refreshed %+v, want %+v", got, want)
	}
	if _, err := f.Call("w1", RoleManager, "refresh_workspace", map[string]any{"repo": "cloud"}, ""); err == nil || !strings.Contains(err.Error(), `repo "cloud" is not a project of this work`) {
		t.Fatalf("an unknown project: %v", err)
	}
	if len(got) != 3 {
		t.Fatal("an unknown project was refreshed")
	}
}
