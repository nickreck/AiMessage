//go:build integration

package work

import (
	"testing"

	"github.com/nickreck/guild/internal/store"
)

// A graph stored before the fact rubric (no rubric_version, the five sub-scores, risk and context
// as the planner gave them) still displays with its stored grades and is never regraded.
func TestOldStoredGraphStillDisplaysWithItsStoredGrades(t *testing.T) {
	f := newSvc(t, 5)
	f.call(t, "update_plan", map[string]any{"body": "p", "change_note": "n"}, "")
	old := `{"pieces":[{"id":"a","title":"A","kind":"backend","scope":["x/y.go"],"acceptance":["ok"],"risk":"high","est_context":"large",` +
		`"breadth":3,"ambiguity":2,"risk_score":4,"novelty":1,"verifiability":5,"grade":4,"rationale":"r"}]}`
	row := store.WorkPiece{ID: "a", Kind: "backend", Grade: 4, Tier: 5, Model: "opus", Status: store.PieceStatusPlanned,
		GradeJSON: `{"mean":3.2,"computed":3,"planner":4,"final":4}`}
	if err := f.st.SaveGraph(store.WorkGraph{WorkID: "w1", Version: 1, GraphJSON: old, PlanGrade: 4}, []store.WorkPiece{row}); err != nil {
		t.Fatal(err)
	}
	v, err := f.Graph("w1")
	if err != nil || v == nil || len(v.Pieces) != 1 {
		t.Fatalf("view: %v %+v", err, v)
	}
	p := v.Pieces[0]
	if v.RubricVersion != 0 || p.Grade != 4 || p.GradeDetail.Final != 4 || p.GradeDetail.Mean != 3.2 || p.Risk != "high" || p.EstContext != "large" ||
		p.Breadth != 3 || p.RiskScore != 4 || p.PlannerGrade != 4 || len(p.Facts) != 0 || p.ReviewRequirements == nil {
		t.Fatalf("old piece view: %+v (rubric %d)", p, v.RubricVersion)
	}
	if v.PlanGrade != 4 {
		t.Fatalf("plan grade %d", v.PlanGrade)
	}
}
