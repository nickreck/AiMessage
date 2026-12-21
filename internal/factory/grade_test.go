package factory

import (
	"encoding/json"
	"strings"
	"testing"
)

// The facts an estimating script set raise the grade of the pieces it named, and only theirs; they
// are graded like code facts, with the script's reason.
func TestScriptFactsRaiseOnlyTheNamedPieces(t *testing.T) {
	g := Graph{Pieces: []Piece{piece("a"), piece("b")}}
	before, _ := GradeGraph(g, DefaultGrading(), nil)
	AddScriptFacts(&g, "risky", map[string][]string{"b": {"no_precedent", "handles_secrets_or_credentials"}})
	after, plan := GradeGraph(g, DefaultGrading(), nil)
	if after[0].Final != before[0].Final || after[0].Mean != before[0].Mean {
		t.Fatalf("a was not named: %+v -> %+v", before[0], after[0])
	}
	if after[1].Final <= before[1].Final || plan.Max != after[1].Final {
		t.Fatalf("b must be raised: %d -> %d (plan %+v)", before[1].Final, after[1].Final, plan)
	}
	if after[1].Score("novelty") != 5 || after[1].Score("security") != 5 || after[1].Risk != RiskHigh {
		t.Fatalf("b: %+v", after[1])
	}
	var got []FactResult
	for _, f := range after[1].Facts {
		if f.SetBy == "code" && strings.HasPrefix(f.Reason, "script ") {
			got = append(got, f)
		}
	}
	if len(got) != 2 || got[0].Reason != "script risky" {
		t.Fatalf("script facts are graded as code facts with the script's reason: %+v", after[1].Facts)
	}
}

// A script fact never lowers a grade, and one the rubric lacks is ignored.
func TestScriptFactsOnlyRaise(t *testing.T) {
	p := yes("new_mechanism")
	base := GradePiece(p, 0, DefaultGrading(), nil)
	p.ScriptFacts = []CodeFact{{ID: "variation_of_existing_pattern", Reason: "script low"}, {ID: "made_up", Reason: "script x"}}
	got := GradePiece(p, 0, DefaultGrading(), nil)
	if got.Final != base.Final || got.Score("novelty") != 4 {
		t.Fatalf("a lower fact must not lower the grade: %+v -> %+v", base, got)
	}
	for _, f := range got.Facts {
		if f.ID == "made_up" {
			t.Fatalf("an unknown fact was graded: %+v", got.Facts)
		}
	}
}

// A piece without script results encodes as before, so old graphs and their hashes do not change.
func TestPieceWithoutScriptResultsEncodesAsBefore(t *testing.T) {
	raw, _ := json.Marshal(piece("a"))
	for _, k := range []string{"script_facts", "script_route", "reviewer_model"} {
		if strings.Contains(string(raw), k) {
			t.Fatalf("%s is in %s", k, raw)
		}
	}
}
