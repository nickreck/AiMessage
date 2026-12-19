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
	// Library are the owner's written rubrics (markdown the reviewer judges, scripts code runs) that
	// applied to the work item's project when it was created. Empty for most work items.
	Library []RubricDoc `json:"library,omitempty"`
	// Routing is the owner's routing guide: markdown the planner reads when it names a builder
	// model for each piece. Empty for most work items. It never overrides availability or budget.
	Routing string `json:"routing_guide,omitempty"`
}

// MaxRoutingGuideBytes is the largest routing guide.
const MaxRoutingGuideBytes = 64 << 10

// RubricDoc is one written rubric of the library, as a work item records it.
type RubricDoc struct {
	ID       string        `json:"id"`
	Name     string        `json:"name"`
	Markdown string        `json:"markdown,omitempty"`
	Checks   []RubricCheck `json:"checks,omitempty"`
}

// RubricCheck is a Python script a rubric asks code to run on a branch: exit code 0 passes.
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

// Checks lists every check of every rubric of the library, in order.
func (r Rubrics) Checks() []RubricCheck {
	var out []RubricCheck
	for _, d := range r.Library {
		for _, c := range d.Checks {
			out = append(out, RubricCheck{Name: d.ID + "/" + c.Name, Script: c.Script})
		}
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
