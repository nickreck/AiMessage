package factory

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// The review rubric: what the independent reviewer of a piece checks. It is pure data and code:
// the planner can add requirements per piece (Piece.Review), the settings can replace the items,
// and the verdict is computed here from what the reviewer reports, never chosen by the reviewer.

// ReviewItem is one thing a reviewer must check and give a result for.
type ReviewItem struct {
	ID       string `json:"id"`
	Question string `json:"question"`
	// Required items must pass: a failed required item makes the verdict changes_requested, and a
	// required item cannot be answered na.
	Required bool `json:"required,omitempty"`
	// When limits the item to pieces whose grade says so: "" (always) or "<category> >= N", for
	// example "security >= 3".
	When string `json:"when,omitempty"`
}

// Review results of one item.
const (
	ResultPass = "pass"
	ResultFail = "fail"
	ResultNA   = "na"
	// ResultUnverified is for an item the reviewer could not check (a command the read-only guard
	// refused, a tool it lacks). It is allowed for any item, required or not, and needs evidence saying
	// what was tried and why it could not run. It does not ask for changes: the builder cannot fix the
	// reviewer's sandbox. The planner is told, and covers it when accepting.
	ResultUnverified = "unverified"
)

// Review verdicts.
const (
	VerdictApproved         = "approved"
	VerdictChangesRequested = "changes_requested"
)

// Finding severities.
const (
	SeverityBlocker = "blocker"
	SeverityMajor   = "major"
	SeverityMinor   = "minor"
)

// ShippedReviewItems are the review items used when the settings carry none.
func ShippedReviewItems() []ReviewItem {
	return []ReviewItem{
		{ID: "acceptance_met", Question: shippedAcceptanceQuestion, Required: true},
		{ID: "in_scope", Question: "Only paths in the piece's scope changed", Required: true},
		{ID: "tests_cover_change", Question: "New or changed behaviour has automated tests", Required: true},
		{ID: "tests_pass", Question: "The relevant tests and build pass in the reviewer's checkout", Required: true},
		{ID: "no_unrelated_changes", Question: "No unrelated edits, debug output or dead code"},
		{ID: "error_handling", Question: "Errors are handled and reported, not swallowed"},
		{ID: "security", Question: "No new way to leak secrets, bypass checks or run untrusted input", Required: true, When: "security >= 3"},
		{ID: "contracts", Question: "Public API, CLI, stored data and settings change only as the plan says", Required: true, When: "external_impact >= 3"},
		{ID: "repo_rules", Question: "The repository's own rules (CLAUDE.md and the like) are followed", Required: true},
	}
}

// ShippedReviewItemsFor are the shipped review items that apply under a grading rubric: an item
// whose condition names a category the rubric does not have is left out.
func ShippedReviewItemsFor(r GradingRubric) []ReviewItem {
	var out []ReviewItem
	for _, it := range ShippedReviewItems() {
		if strings.TrimSpace(it.When) != "" {
			if cat, _, err := parseWhen(it.When); err == nil && !r.HasCategory(cat) {
				continue
			}
		}
		out = append(out, it)
	}
	return out
}

// IntegrationReviewItems are the items of the whole-change review of the integration branch under
// the shipped review rubric.
func IntegrationReviewItems() []ReviewItem { return IntegrationReviewItemsOf(ShippedReviewItems()) }

// IntegrationReviewItemsOf are the items of the whole-change review for a review rubric: the
// rubric's acceptance, tests, contracts, repository-rules and no-unrelated-changes items, without
// their conditions (the whole change is judged without a piece's grade). A rubric with none of
// those ids is used whole.
func IntegrationReviewItemsOf(items []ReviewItem) []ReviewItem {
	keep := map[string]bool{"acceptance_met": true, "tests_pass": true, "contracts": true, "repo_rules": true, "no_unrelated_changes": true}
	var out []ReviewItem
	for _, it := range items {
		if !keep[it.ID] {
			continue
		}
		it.When = ""
		if it.ID == "acceptance_met" && it.Question == shippedAcceptanceQuestion {
			it.Question = "Every acceptance criterion of the plan holds on the integrated result, shown by a command or by reading the code"
		}
		out = append(out, it)
	}
	if len(out) == 0 {
		for _, it := range items {
			it.When = ""
			out = append(out, it)
		}
	}
	return out
}

const shippedAcceptanceQuestion = "Every acceptance criterion of the piece holds, shown by a command or by reading the code"

var itemIDRe = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
var whenRe = regexp.MustCompile(`^([a-z_]+)\s*>=\s*([0-9]+)$`)

// parseWhen reads a "<category> >= N" condition.
func parseWhen(when string) (category string, n int, err error) {
	m := whenRe.FindStringSubmatch(strings.TrimSpace(when))
	if m == nil {
		return "", 0, fmt.Errorf("when %q must be empty or \"<category> >= N\"", when)
	}
	n, _ = strconv.Atoi(m[2])
	if n < 1 || n > 5 {
		return "", 0, fmt.Errorf("when %q: the level must be 1 to 5", when)
	}
	return m[1], n, nil
}

// ValidateReviewItems checks a list of review items against the categories of the grading rubric
// they may refer to in a "when" condition, and returns every problem.
func ValidateReviewItems(items []ReviewItem, categories []string) []string {
	var errs []string
	if len(items) == 0 {
		return []string{"the review rubric needs at least one item"}
	}
	if len(items) > maxReviewItems {
		errs = append(errs, fmt.Sprintf("the review rubric has %d items; the most is %d", len(items), maxReviewItems))
	}
	cats := map[string]bool{}
	for _, c := range categories {
		cats[c] = true
	}
	seen := map[string]bool{}
	for i, it := range items {
		switch {
		case !itemIDRe.MatchString(it.ID) || len(it.ID) > maxIDLen:
			errs = append(errs, fmt.Sprintf("item %d: id %q must be lowercase letters, digits and underscores (60 characters at most)", i+1, it.ID))
		case seen[it.ID]:
			errs = append(errs, fmt.Sprintf("item %q appears twice", it.ID))
		}
		seen[it.ID] = true
		if q := strings.TrimSpace(it.Question); q == "" || len(q) > 600 {
			errs = append(errs, fmt.Sprintf("item %q needs a question of 1 to 600 characters", it.ID))
		}
		if strings.TrimSpace(it.When) != "" {
			if cat, _, err := parseWhen(it.When); err != nil {
				errs = append(errs, fmt.Sprintf("item %q: %v", it.ID, err))
			} else if !cats[cat] {
				errs = append(errs, fmt.Sprintf("item %q: when %q: %q is not a category of the grading rubric", it.ID, it.When, cat))
			}
		}
	}
	return errs
}

// ReviewItemsFor returns the items that apply to a piece with the given grade, in order. An item
// with a condition the grade does not meet is left out; a condition that cannot be read applies.
func ReviewItemsFor(items []ReviewItem, g Grade) []ReviewItem {
	var out []ReviewItem
	for _, it := range items {
		if strings.TrimSpace(it.When) != "" {
			if cat, n, err := parseWhen(it.When); err == nil && g.Score(cat) < n {
				continue
			}
		}
		out = append(out, it)
	}
	return out
}

// RequirementItems turns the planner's review requirements of a piece into required items with
// the ids req-1, req-2, and so on (the number is the position in the list).
func RequirementItems(reqs []string) []ReviewItem {
	var out []ReviewItem
	for i, r := range reqs {
		if strings.TrimSpace(r) == "" {
			continue
		}
		out = append(out, ReviewItem{ID: fmt.Sprintf("req-%d", i+1), Question: strings.TrimSpace(r), Required: true})
	}
	return out
}

// Unverified returns the ids of the items the reviewer could not check, and those of them that are
// required, in the order of items.
func Unverified(items []ReviewItem, results []ItemResult) (all, required []string) {
	by := map[string]string{}
	for _, r := range results {
		by[r.ID] = r.Result
	}
	for _, it := range items {
		if by[it.ID] == ResultUnverified {
			all = append(all, it.ID)
			if it.Required {
				required = append(required, it.ID)
			}
		}
	}
	return all, required
}

// ItemResult is a reviewer's result for one item.
type ItemResult struct {
	ID       string `json:"id"`
	Result   string `json:"result"`
	Evidence string `json:"evidence,omitempty"`
}

// Finding is one thing the reviewer found.
type Finding struct {
	Severity    string `json:"severity"`
	File        string `json:"file,omitempty"`
	Line        int    `json:"line,omitempty"`
	Requirement string `json:"requirement,omitempty"`
	What        string `json:"what"`
	Fix         string `json:"fix,omitempty"`
}

// Verdict computes the verdict of a review. items are every item the review had to answer (the
// applicable rubric items and the planner's requirements from RequirementItems). Every item needs
// a result of pass, fail, unverified or na (na is not allowed for a required item; unverified is allowed
// for any item and does not by itself ask for changes), every result needs
// evidence, and every finding a known severity and a description; anything else is a problem and
// there is no verdict. The verdict is changes_requested when a required item failed or a finding
// is a blocker or major, otherwise approved. A failed item that is not required does not change
// the verdict by itself.
func Verdict(items []ReviewItem, results []ItemResult, findings []Finding) (verdict string, problems []string) {
	byID := map[string]ItemResult{}
	for _, r := range results {
		if _, dup := byID[r.ID]; dup {
			problems = append(problems, fmt.Sprintf("item %q has more than one result", r.ID))
		}
		byID[r.ID] = r
	}
	known := map[string]bool{}
	changes := false
	for _, it := range items {
		known[it.ID] = true
		r, ok := byID[it.ID]
		if !ok {
			problems = append(problems, fmt.Sprintf("item %q has no result: answer it with pass, fail, unverified or na", it.ID))
			continue
		}
		switch r.Result {
		case ResultPass, ResultUnverified:
		case ResultFail:
			changes = changes || it.Required
		case ResultNA:
			if it.Required {
				problems = append(problems, fmt.Sprintf("item %q is required: it cannot be na", it.ID))
			}
		default:
			problems = append(problems, fmt.Sprintf("item %q: result %q must be pass, fail, unverified or na", it.ID, r.Result))
		}
		if strings.TrimSpace(r.Evidence) == "" {
			problems = append(problems, fmt.Sprintf("item %q needs evidence: the command you ran or the code you read", it.ID))
		}
	}
	for _, r := range results {
		if !known[r.ID] {
			problems = append(problems, fmt.Sprintf("%q is not an item of this review", r.ID))
		}
	}
	for i, f := range findings {
		switch f.Severity {
		case SeverityBlocker, SeverityMajor:
			changes = true
		case SeverityMinor:
		default:
			problems = append(problems, fmt.Sprintf("finding %d: severity %q must be blocker, major or minor", i+1, f.Severity))
		}
		if strings.TrimSpace(f.What) == "" {
			problems = append(problems, fmt.Sprintf("finding %d: what is required", i+1))
		}
	}
	if len(problems) > 0 {
		return "", problems
	}
	if changes {
		return VerdictChangesRequested, nil
	}
	return VerdictApproved, nil
}

// Ids of the review items the quality bar adds.
const (
	ItemCodeQuality    = "code_quality"
	ItemTestsEdgeCases = "tests_edge_cases"
	ItemTestsRegress   = "tests_regression"
)

// ApplyQualityBar adjusts review items to a job's code review and test level (each 1 to 5; 3, and
// anything out of range, leaves the items as they are). It touches only the items with shipped ids
// (a custom rubric's own items are never removed or changed) and adds the items of the stricter
// levels when they are missing.
//
//   - code review 1 drops no_unrelated_changes and error_handling; 2 makes them optional; 4 and 5
//     make them required, and 5 adds code_quality.
//   - test level 1 drops tests_cover_change (tests_pass stays); 2 makes it optional; 4 adds
//     tests_edge_cases, and 5 also tests_regression.
func ApplyQualityBar(items []ReviewItem, codeReview, testLevel int) []ReviewItem {
	out := make([]ReviewItem, 0, len(items)+3)
	has := map[string]bool{}
	for _, it := range items {
		switch it.ID {
		case "no_unrelated_changes", "error_handling":
			switch codeReview {
			case 1:
				continue
			case 2:
				it.Required = false
			case 4, 5:
				it.Required = true
			}
		case "tests_cover_change":
			switch testLevel {
			case 1:
				continue
			case 2:
				it.Required = false
			}
		}
		has[it.ID] = true
		out = append(out, it)
	}
	add := func(id, question string) {
		if !has[id] {
			out = append(out, ReviewItem{ID: id, Question: question, Required: true})
		}
	}
	if codeReview == 5 {
		add(ItemCodeQuality, "The code is clear: good names, no duplication, the simplest design that works")
	}
	if testLevel >= 4 && testLevel <= 5 {
		add(ItemTestsEdgeCases, "Tests cover error paths and edge cases, not only the happy path")
	}
	if testLevel == 5 {
		add(ItemTestsRegress, "Every bug fix has a test that fails without the fix; tests are isolated and deterministic")
	}
	return out
}
