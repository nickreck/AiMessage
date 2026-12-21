package factory

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
)

// Rubrics is every rubric a work item is graded, answered and reviewed by. A work item records
// the Rubrics in force when it was created (store.Work.RubricsJSON) and uses only those, so
// editing the settings never changes a request that is running.
type Rubrics struct {
	Grading  GradingRubric  `json:"grading"`
	Review   []ReviewItem   `json:"review"`
	Question QuestionRubric `json:"question"`
	// Sensitive maps path globs to the fact of the grading rubric a scope entry reaching them sets.
	Sensitive map[string]string `json:"sensitive_paths"`
	// Library is the owner's code-review markdown: builders follow it and the reviewer must judge
	// each document. Work items created before rubrics were files per use also carry Python checks
	// on a document (RubricDoc.Checks), which still run. Empty for most work items.
	Library []RubricDoc `json:"library,omitempty"`
	// Routing is the routing guide of work items created before rubrics were files per use:
	// markdown the planner reads when it names a builder model for each piece. A newer work item
	// keeps its routing guides in Guides instead.
	Routing string `json:"routing_guide,omitempty"`
	// Estimating is the owner's estimating guidance: markdown the planner reads when it answers the
	// grading facts of the pieces.
	Estimating []RubricDoc `json:"estimating,omitempty"`
	// Guides are the owner's routing guides: markdown the planner reads when it names the builder
	// and reviewer models of each piece. They never override availability or budget.
	Guides []RubricDoc `json:"routing_guides,omitempty"`
	// ReviewScripts are the owner's code-review scripts: checks code runs on a finished branch
	// (exit code 0 passes; a failure asks for changes).
	ReviewScripts []RubricCheck `json:"review_scripts,omitempty"`
	// EstimatingScripts report grading facts per piece; RoutingScripts choose the builder and
	// reviewer models per piece. Code runs both when the planner submits a graph.
	EstimatingScripts []RubricCheck `json:"estimating_scripts,omitempty"`
	RoutingScripts    []RubricCheck `json:"routing_scripts,omitempty"`
}

// MaxRoutingGuideBytes is the largest routing guide.
const MaxRoutingGuideBytes = 64 << 10

// RubricDoc is one markdown rubric, as a work item records it. ID is a slug of Name, unique among
// the documents of its use.
type RubricDoc struct {
	ID       string        `json:"id"`
	Name     string        `json:"name"`
	Markdown string        `json:"markdown,omitempty"`
	Checks   []RubricCheck `json:"checks,omitempty"`
}

// RubricCheck is a Python script of the owner's. As a check, code runs it on a branch and exit
// code 0 passes. Name is unique among the scripts of its use.
type RubricCheck struct {
	Name   string `json:"name"`
	Script string `json:"script"`
}

// CheckResult is what running one RubricCheck did. Code produces it; no model does.
type CheckResult struct {
	Rubric string `json:"rubric"`
	Name   string `json:"name"`
	Passed bool   `json:"passed"`
	// Output is the end of what the script printed (or why it could not run).
	Output string `json:"output,omitempty"`
}

// ReviewScriptRubric is the rubric part of the check name of a code-review script.
const ReviewScriptRubric = "review"

// ReviewCheckName is the check name of the code-review script name: "review/<name>".
func ReviewCheckName(name string) string { return ReviewScriptRubric + "/" + name }

// Checks lists every check code runs on a branch, in order: the checks of the library's documents
// (old work items), named "<document id>/<check>", then the code-review scripts, named
// "review/<script>".
func (r Rubrics) Checks() []RubricCheck {
	var out []RubricCheck
	for _, d := range r.Library {
		for _, c := range d.Checks {
			out = append(out, RubricCheck{Name: d.ID + "/" + c.Name, Script: c.Script})
		}
	}
	for _, c := range r.ReviewScripts {
		out = append(out, RubricCheck{Name: ReviewCheckName(c.Name), Script: c.Script})
	}
	return out
}

// LibraryItemID is the id of the review item of a library rubric.
func LibraryItemID(id string) string { return "rubric_" + strings.ReplaceAll(id, "-", "_") }

// LibraryItems are the review items the library adds: one required item for each rubric that has
// markdown, so the reviewer must judge it and a fail asks for changes.
func (r Rubrics) LibraryItems() []ReviewItem {
	var out []ReviewItem
	for _, d := range r.Library {
		if strings.TrimSpace(d.Markdown) == "" {
			continue
		}
		out = append(out, ReviewItem{ID: LibraryItemID(d.ID), Question: fmt.Sprintf("Meets the rubric %q (its full text is in the request)", d.Name), Required: true})
	}
	return out
}

// DefaultRubrics are the shipped rubrics: what a work item created before rubrics were settings
// uses.
func DefaultRubrics() Rubrics {
	return Rubrics{Grading: DefaultGrading(), Review: ShippedReviewItems(), Question: DefaultQuestionRubric(), Sensitive: DefaultSensitivePaths()}
}

// Validate checks the rubrics and every reference between them, and returns every problem.
func (r Rubrics) Validate() []string {
	errs := r.Grading.Validate()
	errs = append(errs, ValidateReviewItems(r.Review, r.Grading.CategoryIDs())...)
	errs = append(errs, r.Question.Validate()...)
	errs = append(errs, ValidateSensitivePaths(r.Sensitive, r.Grading)...)
	if len(r.Routing) > MaxRoutingGuideBytes {
		errs = append(errs, fmt.Sprintf("the routing guide is larger than %d KB", MaxRoutingGuideBytes>>10))
	}
	return errs
}

// JSON is the canonical encoding of the rubrics (what a work row stores).
func (r Rubrics) JSON() string {
	raw, _ := json.Marshal(r)
	return string(raw)
}

// Hash identifies the rubrics: the first 12 hex digits of the SHA-256 of their canonical JSON.
func (r Rubrics) Hash() string {
	sum := sha256.Sum256([]byte(r.JSON()))
	return hex.EncodeToString(sum[:])[:12]
}

// ParseRubrics reads rubrics from the JSON a work row stores. Empty text is the shipped rubrics
// (a work item from before rubrics were recorded); unknown fields and invalid rubrics are errors.
func ParseRubrics(raw string) (Rubrics, error) {
	if raw == "" {
		return DefaultRubrics(), nil
	}
	var r Rubrics
	dec := json.NewDecoder(bytes.NewReader([]byte(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return Rubrics{}, fmt.Errorf("the recorded rubrics are not valid: %w", err)
	}
	if errs := r.Validate(); len(errs) > 0 {
		return Rubrics{}, fmt.Errorf("the recorded rubrics are not valid: %s", errs[0])
	}
	return r, nil
}
