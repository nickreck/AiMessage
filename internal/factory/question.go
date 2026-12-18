package factory

import (
	"fmt"
	"strings"
)

// DecisionClasses are the decision classes a question can fall under, weakest first: a stronger
// class (later in the list) wins when two facts force different ones. The work package owns the
// classes (work.Classes); a test there keeps this list in step with it.
var DecisionClasses = []string{"approach", "assumption", "handoff", "plan_revision", "scope", "risky"}

// ClassNone is the class of a pure fact lookup: a question with no decision in it.
const ClassNone = "none"

// ValidDecisionClass reports whether c is one of DecisionClasses.
func ValidDecisionClass(c string) bool { return classRank(c) >= 0 }

func classRank(c string) int {
	for i, k := range DecisionClasses {
		if k == c {
			return i
		}
	}
	return -1
}

// QuestionFact is one yes or no fact the planner states about a builder's question when it
// answers it (answer_worker).
type QuestionFact struct {
	ID       string `json:"id"`
	Question string `json:"question"`
	// ForcesClass, when set, makes the question that class whenever the fact is true, whatever
	// class the planner stated. When several true facts force a class the strongest wins.
	ForcesClass string `json:"forces_class,omitempty"`
	// Important makes the decision important when the fact is true; some autonomy levels then
	// treat it as needing the owner.
	Important bool `json:"important"`
}

// NoneFactClass maps a fact to the class a lookup that has that fact true becomes.
type NoneFactClass struct {
	Fact  string `json:"fact"`
	Class string `json:"class"`
}

// NoneRule is what a question of class none (a pure fact lookup) becomes when a fact is true:
// the class of the first ByFact entry whose fact is true, else DefaultClass.
type NoneRule struct {
	DefaultClass string          `json:"default_class"`
	ByFact       []NoneFactClass `json:"by_fact"`
}

// QuestionRubric is the facts answer_worker requires and what the gate does with them.
type QuestionRubric struct {
	Facts    []QuestionFact `json:"facts"`
	NoneRule NoneRule       `json:"none_rule"`
}

// DefaultQuestionRubric is the shipped question rubric. Every call returns a fresh copy.
func DefaultQuestionRubric() QuestionRubric {
	return QuestionRubric{
		Facts: []QuestionFact{
			{ID: "changes_acceptance_or_scope", Question: "The answer changes the acceptance criteria or the scope of the work.", ForcesClass: "scope", Important: true},
			{ID: "irreversible_or_external", Question: "The answer commits to something that cannot be undone or that reaches outside the repository.", ForcesClass: "risky", Important: true},
			{ID: "security_relevant", Question: "The answer touches security, secrets, permissions or sandbox limits.", ForcesClass: "risky", Important: true},
			{ID: "adds_cost", Question: "The answer adds meaningful cost (money, time, or a larger change).", Important: true},
			{ID: "owner_preference_only", Question: "The answer is a matter of the owner's taste, not of fact or engineering.", Important: true},
		},
		NoneRule: NoneRule{DefaultClass: "approach", ByFact: []NoneFactClass{{Fact: "owner_preference_only", Class: "assumption"}}},
	}
}

// Clone returns a deep copy.
func (q QuestionRubric) Clone() QuestionRubric {
	out := q
	out.Facts = append([]QuestionFact(nil), q.Facts...)
	out.NoneRule.ByFact = append([]NoneFactClass(nil), q.NoneRule.ByFact...)
	return out
}

// FactIDs lists the fact ids in order.
func (q QuestionRubric) FactIDs() []string {
	out := make([]string, len(q.Facts))
	for i, f := range q.Facts {
		out[i] = f.ID
	}
	return out
}

// Decide is the rule of the gate. facts holds every fact as stated. The class is the one the
// planner stated (or none): a true fact with forces_class makes it that class (the strongest
// wins), and otherwise a lookup (none) with any true fact becomes a decision by the none rule.
// The decision is important when a true fact is marked important.
func (q QuestionRubric) Decide(class string, facts map[string]bool) (effective string, important bool) {
	effective = class
	forced, forcedRank, anyTrue := "", -1, false
	for _, f := range q.Facts {
		if !facts[f.ID] {
			continue
		}
		anyTrue = true
		important = important || f.Important
		if r := classRank(f.ForcesClass); r > forcedRank {
			forced, forcedRank = f.ForcesClass, r
		}
	}
	switch {
	case forced != "":
		effective = forced
	case class == ClassNone && anyTrue:
		effective = q.NoneRule.DefaultClass
		for _, b := range q.NoneRule.ByFact {
			if facts[b.Fact] {
				effective = b.Class
				break
			}
		}
	}
	return effective, important
}

// Validate checks a question rubric and returns every problem.
func (q QuestionRubric) Validate() []string {
	var errs []string
	add := func(format string, a ...any) { errs = append(errs, fmt.Sprintf(format, a...)) }
	if len(q.Facts) == 0 {
		add("the question rubric needs at least one fact")
	}
	if len(q.Facts) > 20 {
		add("the question rubric has %d facts; the most is 20", len(q.Facts))
	}
	classes := strings.Join(DecisionClasses, ", ")
	ids := map[string]bool{}
	for i, f := range q.Facts {
		switch {
		case !idRe.MatchString(f.ID) || len(f.ID) > maxIDLen:
			add("question fact %d: id %q must be lowercase letters, digits and underscores, starting with a letter (60 characters at most)", i+1, f.ID)
		case ids[f.ID]:
			add("question fact %q appears twice", f.ID)
		}
		ids[f.ID] = true
		if s := strings.TrimSpace(f.Question); s == "" || len(s) > maxQuestionLen {
			add("question fact %q needs a question of 1 to %d characters", f.ID, maxQuestionLen)
		}
		if f.ForcesClass != "" && !ValidDecisionClass(f.ForcesClass) {
			add("question fact %q: forces_class %q is not one of %s", f.ID, f.ForcesClass, classes)
		}
	}
	if !ValidDecisionClass(q.NoneRule.DefaultClass) {
		add("none_rule.default_class %q is not one of %s", q.NoneRule.DefaultClass, classes)
	}
	seen := map[string]bool{}
	for i, b := range q.NoneRule.ByFact {
		if !ids[b.Fact] {
			add("none_rule.by_fact %d names %q, which is not a question fact", i+1, b.Fact)
		}
		if seen[b.Fact] {
			add("none_rule.by_fact names %q twice", b.Fact)
		}
		seen[b.Fact] = true
		if !ValidDecisionClass(b.Class) {
			add("none_rule.by_fact %d: class %q is not one of %s", i+1, b.Class, classes)
		}
	}
	return errs
}
