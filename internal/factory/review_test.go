package factory

import (
	"strings"
	"testing"
)

func gradeWith(scores map[string]int) Grade {
	var g Grade
	for id, s := range scores {
		g.Categories = append(g.Categories, CategoryScore{ID: id, Score: s})
	}
	return g
}

func itemIDs(items []ReviewItem) string {
	var out []string
	for _, it := range items {
		out = append(out, it.ID)
	}
	return strings.Join(out, ",")
}

func TestReviewItemsForAppliesConditions(t *testing.T) {
	shipped := ShippedReviewItems()
	cases := []struct {
		name   string
		grade  Grade
		has    []string
		hasNot []string
	}{
		{"plain piece", gradeWith(nil), []string{"acceptance_met", "repo_rules"}, []string{"security", "contracts"}},
		{"security 2", gradeWith(map[string]int{"security": 2}), nil, []string{"security"}},
		{"security 3", gradeWith(map[string]int{"security": 3}), []string{"security"}, []string{"contracts"}},
		{"external 5", gradeWith(map[string]int{"external_impact": 5}), []string{"contracts"}, []string{"security"}},
		{"both", gradeWith(map[string]int{"security": 4, "external_impact": 3}), []string{"security", "contracts"}, nil},
	}
	for _, c := range cases {
		got := "," + itemIDs(ReviewItemsFor(shipped, c.grade)) + ","
		for _, h := range c.has {
			if !strings.Contains(got, ","+h+",") {
				t.Errorf("%s: %s missing from %s", c.name, h, got)
			}
		}
		for _, h := range c.hasNot {
			if strings.Contains(got, ","+h+",") {
				t.Errorf("%s: %s present in %s", c.name, h, got)
			}
		}
	}
	if p := ValidateReviewItems(shipped, DefaultGrading().CategoryIDs()); len(p) > 0 {
		t.Fatalf("the shipped items are invalid: %v", p)
	}
	if got := itemIDs(IntegrationReviewItems()); got != "acceptance_met,tests_pass,no_unrelated_changes,contracts,repo_rules" {
		t.Fatalf("integration items %s", got)
	}
}

func TestValidateReviewItems(t *testing.T) {
	bad := []ReviewItem{{ID: "Bad Id", Question: "x"}, {ID: "a", Question: ""}, {ID: "a", Question: "y", When: "nonsense >= 3"}, {ID: "b", Question: "y", When: "security >= 9"}}
	if got := ValidateReviewItems(bad, DefaultGrading().CategoryIDs()); len(got) < 5 {
		t.Fatalf("problems %v", got)
	}
	if got := ValidateReviewItems(nil, nil); len(got) != 1 {
		t.Fatalf("empty list: %v", got)
	}
}

func TestUnverifiedListsTheItemsNotChecked(t *testing.T) {
	items := []ReviewItem{{ID: "a", Question: "q", Required: true}, {ID: "b", Question: "q"}, {ID: "c", Question: "q", Required: true}}
	results := []ItemResult{{ID: "a", Result: ResultUnverified, Evidence: "e"}, {ID: "b", Result: ResultUnverified, Evidence: "e"}, {ID: "c", Result: ResultPass, Evidence: "e"}}
	all, required := Unverified(items, results)
	if strings.Join(all, ",") != "a,b" || strings.Join(required, ",") != "a" {
		t.Fatalf("all %v required %v", all, required)
	}
}

func TestVerdict(t *testing.T) {
	items := []ReviewItem{{ID: "a", Question: "q", Required: true}, {ID: "b", Question: "q"}}
	reqs := RequirementItems([]string{"the docs mention it", "  "})
	if itemIDs(reqs) != "req-1" {
		t.Fatalf("requirements %s", itemIDs(reqs))
	}
	all := append(append([]ReviewItem{}, items...), reqs...)
	pass := func(id string) ItemResult { return ItemResult{ID: id, Result: ResultPass, Evidence: "ran it"} }
	res := func(id, r string) ItemResult { return ItemResult{ID: id, Result: r, Evidence: "e"} }
	cases := []struct {
		name     string
		results  []ItemResult
		findings []Finding
		verdict  string
		problems int
	}{
		{"all pass", []ItemResult{pass("a"), pass("b"), pass("req-1")}, nil, VerdictApproved, 0},
		{"optional fail", []ItemResult{pass("a"), res("b", ResultFail), pass("req-1")}, nil, VerdictApproved, 0},
		{"optional na", []ItemResult{pass("a"), res("b", ResultNA), pass("req-1")}, nil, VerdictApproved, 0},
		{"required fail", []ItemResult{res("a", ResultFail), pass("b"), pass("req-1")}, nil, VerdictChangesRequested, 0},
		{"requirement fail", []ItemResult{pass("a"), pass("b"), res("req-1", ResultFail)}, nil, VerdictChangesRequested, 0},
		{"blocker finding", []ItemResult{pass("a"), pass("b"), pass("req-1")}, []Finding{{Severity: SeverityBlocker, What: "x"}}, VerdictChangesRequested, 0},
		{"major finding", []ItemResult{pass("a"), pass("b"), pass("req-1")}, []Finding{{Severity: SeverityMajor, What: "x"}}, VerdictChangesRequested, 0},
		{"minor finding", []ItemResult{pass("a"), pass("b"), pass("req-1")}, []Finding{{Severity: SeverityMinor, What: "x"}}, VerdictApproved, 0},
		{"required na", []ItemResult{res("a", ResultNA), pass("b"), pass("req-1")}, nil, "", 1},
		{"requirement na", []ItemResult{pass("a"), pass("b"), res("req-1", ResultNA)}, nil, "", 1},
		{"missing result", []ItemResult{pass("a")}, nil, "", 2},
		{"unknown id and bad result", []ItemResult{pass("a"), pass("b"), pass("req-1"), pass("zzz"), res("a", "maybe")}, nil, "", 3},
		{"required unverified", []ItemResult{res("a", ResultUnverified), pass("b"), pass("req-1")}, nil, VerdictApproved, 0},
		{"optional unverified", []ItemResult{pass("a"), res("b", ResultUnverified), pass("req-1")}, nil, VerdictApproved, 0},
		{"unverified and a failed required item", []ItemResult{res("a", ResultUnverified), pass("b"), res("req-1", ResultFail)}, nil, VerdictChangesRequested, 0},
		{"unverified without evidence", []ItemResult{{ID: "a", Result: ResultUnverified}, pass("b"), pass("req-1")}, nil, "", 1},
		{"no evidence", []ItemResult{{ID: "a", Result: ResultPass}, pass("b"), pass("req-1")}, nil, "", 1},
		{"bad finding", []ItemResult{pass("a"), pass("b"), pass("req-1")}, []Finding{{Severity: "huge"}}, "", 2},
	}
	for _, c := range cases {
		v, p := Verdict(all, c.results, c.findings)
		if v != c.verdict || len(p) != c.problems {
			t.Errorf("%s: verdict %q problems %v, want %q and %d problems", c.name, v, p, c.verdict, c.problems)
		}
	}
}
