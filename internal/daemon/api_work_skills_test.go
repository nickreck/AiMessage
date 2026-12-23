//go:build integration

package daemon

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/work"
)

// planSkill is a skill without servers: only an environment secret from the test's own variable.
func planSkill(id string, readOnly bool, projects []string, risk ...string) config.Skill {
	return config.Skill{ID: id, Name: "Skill " + id, Description: "what " + id + " is for", Projects: projects, ReadOnly: readOnly,
		Env: map[string]string{"DB_TOKEN": "env:DB_TOKEN_SRC"}, Risk: risk}
}

// Planner, builders and reviewers are launched with the skills the plan allows them and no others.
func TestPlannerBuilderAndReviewerLaunchWithTheRightSkills(t *testing.T) {
	w := newBuildersHarness(t)
	t.Setenv("DB_TOKEN_SRC", "tok-plan-skills-1")
	w.addSkill(planSkill("dbread", true, []string{"*"}))
	w.addSkill(planSkill("dbwrite", false, []string{"*"}, "changes_stored_data_or_schema"))
	w.addSkill(planSkill("elsewhere", true, []string{"another-repo"}))

	id, mgr := w.plannedWork(1)
	if rec, err := w.srv.store.GetSession(mgr); err != nil || !reflect.DeepEqual(rec.Skills, []string{"dbread"}) {
		t.Fatalf("the read-only planner has the project's read-only skills only: %+v %v", rec.Skills, err)
	}
	tools := w.toolsOf(mgr)["submit_plan_graph"]
	for _, want := range []string{`"dbread"`, `"dbwrite"`} {
		if !strings.Contains(tools, want) {
			t.Errorf("the schema lacks %s:\n%s", want, tools)
		}
	}
	if strings.Contains(tools, "elsewhere") {
		t.Fatal("a skill of another project is not offered")
	}
	state := w.mustTool(mgr, "get_work_state", nil, "")
	raw, _ := json.Marshal(state["allowed_skills"])
	if strings.Contains(string(raw), "elsewhere") || !strings.Contains(string(raw), "dbwrite") || strings.Contains(string(raw), "tok-plan-skills-1") {
		t.Fatalf("get_work_state: %s", raw)
	}

	// A skill the project does not allow is a validation problem, listed with the rest.
	a, b := testPiece("a", 1, "pkg/a/**"), testPiece("b", 1, "pkg/b/**")
	a.Skills, b.Skills = []string{"dbread", "dbwrite"}, []string{"elsewhere"}
	code, body := w.tool(mgr, "submit_plan_graph", graphArg(t, a, b), "")
	if code == 200 || !strings.Contains(w.lastBody, `skill \"elsewhere\"`) {
		t.Fatalf("%d %v %s", code, body, w.lastBody)
	}
	b.Skills = nil
	w.mustTool(mgr, "submit_plan_graph", graphArg(t, a, b), "")
	if p := w.pieceView(id, "a"); !reflect.DeepEqual(p.Skills, []string{"dbread", "dbwrite"}) || w.pieceView(id, "b").Skills == nil {
		t.Fatalf("pieces carry their skills, always as an array: %+v", p.Skills)
	}

	// A write skill makes the owner approve the plan even at level 1.
	if out := w.mustTool(mgr, "submit_plan", nil, ""); out["status"] != "awaiting_approval" {
		t.Fatalf("%v", out)
	}
	d := w.detail(id)
	var req *struct{ body, class string }
	for _, it := range d.OpenItems {
		if it.Kind == work.KindApprovalRequest {
			req = &struct{ body, class string }{it.Body, it.Class}
			if raw, _ := json.Marshal(it.Data["skills"]); !strings.Contains(string(raw), `"read_only":false`) {
				t.Fatalf("%s", raw)
			}
		}
	}
	if req == nil || req.class != "risky" || req.body != "This plan gives builders access to: Skill dbwrite" {
		t.Fatalf("%+v", req)
	}
	w.want(200, "POST", "/v1/work/"+id+"/approve", WorkApproveRequest{Version: 1}, nil)

	pa, pb := w.waitPiece(id, "a", "building"), w.waitPiece(id, "b", "building")
	if rec, _ := w.srv.store.GetSession(pa.Session); !reflect.DeepEqual(rec.Skills, []string{"dbread", "dbwrite"}) {
		t.Fatalf("builder a has exactly its piece's skills: %v", rec.Skills)
	}
	if rec, _ := w.srv.store.GetSession(pb.Session); len(rec.Skills) != 0 {
		t.Fatalf("builder b lists none: %v", rec.Skills)
	}
	w.commitBuilder(t, pa, "pkg/a/a.txt", "a\n")
	w.mustTool(pa.Session, "report_done", map[string]any{"summary": "built a", "verification": "ok"}, "")
	ra := w.waitReviewer(id, "a")
	if rec, err := w.srv.store.GetSession(ra.ReviewerSession); err != nil || !reflect.DeepEqual(rec.Skills, []string{"dbread"}) {
		t.Fatalf("the reviewer has the read-only subset: %v %v", rec.Skills, err)
	}
}

func TestSkillRiskIsCheckedAgainstTheGradingRubricWhenSkillsAreSaved(t *testing.T) {
	h := newHarness(t)
	for _, fact := range []string{"changes_stored_data_or_schema", "irreversible_or_publishes_outside"} {
		if _, _, ok := factory.DefaultGrading().Fact(fact); !ok {
			t.Fatalf("%s is a shipped fact", fact)
		}
	}
	sk := planSkill("awsw", false, []string{"*"}, "irreversible_or_publishes_outside", "no_such_fact", "also_missing")
	h.want(400, "POST", "/v1/skills", sk, nil)
	if msg := h.lastBody; !strings.Contains(msg, "no_such_fact") || !strings.Contains(msg, "also_missing") {
		t.Fatalf("every unknown fact is listed: %s", msg)
	}
	sk.Risk = []string{"irreversible_or_publishes_outside"}
	h.want(200, "POST", "/v1/skills", sk, nil)
	h.want(400, "PATCH", "/v1/skills/awsw", map[string]any{"risk": []string{"nope"}}, nil)
}
