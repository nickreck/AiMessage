package work

import (
	"fmt"
	"sort"
	"strings"

	"github.com/nickreck/aimessage/internal/factory"
)

// The text and schemas the planner sees are generated from the rubrics of its work item, so what it
// is told and what code checks can never drift apart, and a changed rubric changes both.

// RubricText is the rubric section of the planner's prompt under the shipped grading rubric.
var RubricText = rubricText(factory.DefaultGrading())

// rubricText defines the grading rubric for the planner's prompt.
func rubricText(r factory.GradingRubric) string {
	var b strings.Builder
	b.WriteString("Answer every fact below for every piece: yes or no, and for every yes the evidence (what in the repository or the plan shows it). Code turns your answers into scores, adds the facts it can see itself (")
	b.WriteString(codeFactsText(r))
	b.WriteString(") and derives risk and context. You give no scores, no risk, no context and no grade. Answer honestly: a yes you cannot back with evidence is a no. A true fact raises its category to the level shown; a category with no true fact scores 1.\n")
	for _, c := range r.Categories {
		fmt.Fprintf(&b, "\n%s (%s):\n", c.ID, c.Description)
		for _, f := range c.Facts {
			fmt.Fprintf(&b, "- %s (level %d): %s\n", f.ID, f.Level, f.Question)
		}
	}
	b.WriteString("\nAlso give each piece a kind (ui, backend, refactor, test, docs, investigation, infra, other), and optionally review: requirements for the reviewer of that piece.")
	return b.String()
}

// codeFactsText lists what code sets itself, from the bindings.
func codeFactsText(r factory.GradingRubric) string {
	b := r.CodeFacts
	var parts []string
	if b.SeveralFiles != "" {
		parts = append(parts, fmt.Sprintf("%s when the scope has more than one entry or is a folder", b.SeveralFiles))
	}
	if b.TouchesSharedCode != "" {
		parts = append(parts, fmt.Sprintf("%s when %d or more pieces depend on the piece", b.TouchesSharedCode, b.SharedCodeDependents))
	}
	if b.SpansLayers != "" {
		parts = append(parts, fmt.Sprintf("%s when the scope covers %d or more areas", b.SpansLayers, b.LayerAreas))
	}
	if b.CrossCutting != "" {
		parts = append(parts, fmt.Sprintf("%s when the scope is the whole repository or covers %d or more areas", b.CrossCutting, b.CrossCuttingAreas))
	}
	if len(parts) == 0 {
		return "sensitive paths in the scope"
	}
	return strings.Join(parts, "; ") + "; and facts for sensitive paths in the scope"
}

// gradingRulesText describes how code turns the facts into a grade, for the planner's prompt.
func gradingRulesText(r factory.GradingRubric) string {
	var b strings.Builder
	b.WriteString("Code grades each piece from your facts: each category scores the highest level among its true facts, the categories are weighted into a mean")
	if len(r.Floors) > 0 {
		b.WriteString(", and a piece has a minimum grade when ")
		var fl []string
		for _, f := range r.Floors {
			fl = append(fl, fmt.Sprintf("%s scores %d or more (grade %d)", f.Category, f.AtLeast, f.Grade))
		}
		b.WriteString(strings.Join(fl, ", or when "))
	}
	b.WriteString(". Code also sets some facts itself from the scope and the graph and only ever raises a grade with them. ")
	b.WriteString("Answer the facts honestly with evidence: a yes that is not true costs the owner money, a no that is not true sends hard work to a weak builder. You cannot give a grade, and models never grade.")
	return b.String()
}

// questionFactsText lists the facts of the question rubric as "a, b and c".
func questionFactsText(q factory.QuestionRubric) string {
	ids := q.FactIDs()
	return strings.Join(ids, ", ")
}

// questionRulesText says what the gate does with the facts, generated from the question rubric.
func questionRulesText(q factory.QuestionRubric) string {
	forces := map[string][]string{}
	var important []string
	for _, f := range q.Facts {
		if f.ForcesClass != "" {
			forces[f.ForcesClass] = append(forces[f.ForcesClass], f.ID)
		}
		if f.Important {
			important = append(important, f.ID)
		}
	}
	classes := make([]string, 0, len(forces))
	for c := range forces {
		classes = append(classes, c)
	}
	sort.Slice(classes, func(i, j int) bool { return rank(classes[i]) > rank(classes[j]) })
	var parts []string
	for _, c := range classes {
		verb := "force"
		if len(forces[c]) == 1 {
			verb = "forces"
		}
		parts = append(parts, fmt.Sprintf("%s %s class %s", strings.Join(forces[c], " or "), verb, c))
	}
	text := ""
	if len(parts) > 0 {
		text = "A true fact can force the class: " + strings.Join(parts, ", ") + " (the strongest class wins). "
	}
	switch len(important) {
	case 0:
		text += "No fact makes a decision important. "
	case len(q.Facts):
		text += "Any true fact makes it important. "
	default:
		text += "A true fact among " + strings.Join(important, ", ") + " makes it important. "
	}
	none := fmt.Sprintf("A pure lookup (class none) with a true fact is still a decision: class %s", q.NoneRule.DefaultClass)
	for _, b := range q.NoneRule.ByFact {
		none += fmt.Sprintf(", or %s when %s is true", b.Class, b.Fact)
	}
	return strings.TrimSpace(text + none + ".")
}

func rank(class string) int {
	for i, c := range factory.DecisionClasses {
		if c == class {
			return i
		}
	}
	return -1
}
