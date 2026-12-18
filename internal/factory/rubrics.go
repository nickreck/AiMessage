package factory

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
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
