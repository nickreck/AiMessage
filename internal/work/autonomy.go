package work

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Class is a kind of decision the manager makes. Autonomy decides, per class, whether it acts
// alone, acts and says so, or waits for the owner.
type Class string

// Decision classes.
const (
	// ClassApproach is a choice between ways to the same outcome.
	ClassApproach Class = "approach"
	// ClassAssumption is a guess about what the owner wants.
	ClassAssumption Class = "assumption"
	// ClassHandoff is approving the plan so implementation can start.
	ClassHandoff Class = "handoff"
	// ClassPlanRevision is a change to the plan during implementation that keeps outcome and scope.
	ClassPlanRevision Class = "plan_revision"
	// ClassScope is a change of scope or direction, including challenging the objective.
	ClassScope Class = "scope"
	// ClassRisky is an irreversible, destructive, external or costly action.
	ClassRisky Class = "risky"
)

// Classes lists every decision class in display order.
var Classes = []Class{ClassApproach, ClassAssumption, ClassHandoff, ClassPlanRevision, ClassScope, ClassRisky}

// ValidClass reports whether c is a decision class.
func ValidClass(c string) bool {
	for _, k := range Classes {
		if string(k) == c {
			return true
		}
	}
	return false
}

// Disposition is what the policy lets the manager do about a decision.
type Disposition string

// Dispositions.
const (
	// Decide means act and only log it.
	Decide Disposition = "decide"
	// Inform means act and post a checkpoint so the owner sees it.
	Inform Disposition = "inform"
	// Ask means wait for the owner.
	Ask Disposition = "ask"
)

// MinLevel and MaxLevel bound the autonomy slider (nine positions; the five original presets sit on
// the odd ones); DefaultLevel is Balanced.
const (
	MinLevel     = 1
	MaxLevel     = 9
	DefaultLevel = 5
)

// ValidLevel reports whether n is a slider position.
func ValidLevel(n int) bool { return n >= MinLevel && n <= MaxLevel }

// Gate is one cell of the matrix.
type Gate struct {
	Disposition Disposition `json:"disposition"`
	// IfImportant, when set, replaces Disposition for a decision the manager marks important.
	IfImportant Disposition `json:"if_important,omitempty"`
	// Note qualifies the cell in words ("criteria signed off").
	Note string `json:"note,omitempty"`
}

// Policy is the decision-authority policy a slider position resolves to. It is stored on the work
// item as resolved, so per-class overrides can be added later without a schema change.
type Policy struct {
	Level int    `json:"level"`
	Name  string `json:"name"`
	// Gates is keyed by decision class.
	Gates map[string]Gate `json:"gates"`
	// The four non-gate dials, as text for the manager prompt.
	Discovery   string `json:"discovery"`
	Questions   string `json:"questions"`
	PlanDetail  string `json:"plan_detail"`
	Supervision string `json:"supervision"`
}

// Disposition is what the policy says about a class, ignoring importance.
func (p Policy) Disposition(c Class) Disposition {
	if g, ok := p.Gates[string(c)]; ok {
		return g.Disposition
	}
	return Ask // a class the policy does not know is never decided alone
}

// DispositionFor is Disposition for a decision the manager did or did not mark important.
func (p Policy) DispositionFor(c Class, important bool) Disposition {
	g, ok := p.Gates[string(c)]
	if !ok {
		return Ask
	}
	if important && g.IfImportant != "" {
		return g.IfImportant
	}
	return g.Disposition
}

// preset is one position of the slider.
type preset struct {
	name        string
	gates       [6]Gate // in Classes order
	discovery   string
	questions   string
	planDetail  string
	supervision string
}

func g(d Disposition) Gate { return Gate{Disposition: d} }

var presets = [MaxLevel]preset{
	{
		name:        "Free rein",
		gates:       [6]Gate{g(Decide), g(Decide), g(Inform), g(Decide), g(Inform), g(Ask)},
		discovery:   "Read enough to write a plan someone can execute. Do not verify what you can reasonably infer.",
		questions:   "Ask only about a blocker: something you cannot proceed without and cannot decide yourself.",
		planDetail:  "State the outcome, the acceptance criteria and the key findings. Leave the steps to the implementer.",
		supervision: "Check the result once, at the end, against the acceptance criteria.",
	},
	{
		name:        "Hands off",
		gates:       [6]Gate{g(Decide), g(Decide), g(Inform), g(Decide), g(Ask), g(Ask)},
		discovery:   "Read enough to write a plan someone can execute. Do not verify what you can reasonably infer.",
		questions:   "Ask only about blockers and about changing what is being built.",
		planDetail:  "State the outcome, the acceptance criteria and the key findings. Leave the steps to the implementer.",
		supervision: "Check the result at the end, and once halfway on longer work.",
	},
	{
		name:        "Light touch",
		gates:       [6]Gate{g(Decide), g(Inform), g(Inform), g(Inform), g(Ask), g(Ask)},
		discovery:   "Read the relevant code and check the claims your plan rests on. Run a test or command when it settles a question quickly.",
		questions:   "Ask a few material questions, the ones whose answers change the work. Decide the rest and say what you assumed.",
		planDetail:  "State the outcome, the acceptance criteria, the key findings and the main constraints.",
		supervision: "Review the work at the milestones the implementer reports, and check the final result.",
	},
	{
		name:        "Plan check",
		gates:       [6]Gate{g(Decide), g(Inform), g(Ask), g(Inform), g(Ask), g(Ask)},
		discovery:   "Read the relevant code and check the claims your plan rests on. Run a test or command when it settles a question quickly, and say what you could not check.",
		questions:   "Ask the questions whose answers change the work. Decide the rest and say what you assumed. Have the owner approve the plan before building starts.",
		planDetail:  "State the outcome, the acceptance criteria, the key findings, the main constraints and the assumptions you made.",
		supervision: "Review the work at the milestones the implementer reports, and check the final result against the criteria.",
	},
	{
		name:  "Balanced",
		gates: [6]Gate{g(Inform), {Disposition: Inform, IfImportant: Ask, Note: "ask when the assumption is important"}, g(Ask), g(Inform), g(Ask), g(Ask)},
		discovery: "Verify the assumptions your plan depends on: read the code paths involved, run the relevant tests, reproduce the problem when there is one. " +
			"Cite what you found.",
		questions:   "Ask about important ambiguities, the ones where two readings lead to different work. Do not ask what the code can answer.",
		planDetail:  "Give the outcome, the criteria, the key findings, constraints, the assumptions you made, and guidance where the path is not obvious.",
		supervision: "Review the work at each milestone and check the final result against the criteria.",
	},
	{
		name:        "Careful",
		gates:       [6]Gate{g(Inform), g(Ask), g(Ask), g(Inform), g(Ask), g(Ask)},
		discovery:   "Verify the assumptions your plan depends on by reading the code and running the relevant tests. Cite what you found, and run an experiment when reading is not enough.",
		questions:   "Ask about every assumption about what the owner wants, not only the important ones. Do not ask what the code can answer.",
		planDetail:  "Give the outcome, the criteria, the key findings, the constraints and your assumptions, plus the order of work and explicit non-goals.",
		supervision: "Review each milestone against the plan before the work moves on, and check the final result against the criteria.",
	},
	{
		name:  "Close",
		gates: [6]Gate{g(Ask), g(Ask), g(Ask), g(Ask), g(Ask), g(Ask)},
		discovery: "Verify every assumption by running tests and small experiments, and cite the evidence for each finding. " +
			"Do not rely on how the code looks.",
		questions:   "Confirm important assumptions with the owner before you build on them.",
		planDetail:  "Give step-level guidance: the order of work, the files and functions involved, explicit non-goals and a test plan.",
		supervision: "Review each milestone's diff against the plan before the work moves on.",
	},
	{
		name:        "Very close",
		gates:       [6]Gate{g(Ask), g(Ask), {Disposition: Ask, Note: "the acceptance criteria are signed off"}, g(Ask), g(Ask), g(Ask)},
		discovery:   "Verify every assumption by running tests and small experiments, and cite the evidence for each finding. Do not rely on how the code looks.",
		questions:   "Confirm every assumption with the owner before you build on it, and have the owner sign off the acceptance criteria.",
		planDetail:  "Give step-level guidance, explicit non-goals, a test plan and acceptance criteria written so the owner can sign them off.",
		supervision: "Review each milestone's diff against the plan before the work moves on, and report to the owner at each milestone.",
	},
	{
		name:        "Strict",
		gates:       [6]Gate{g(Ask), {Disposition: Ask, Note: "every non-trivial assumption"}, {Disposition: Ask, Note: "the acceptance criteria are signed off"}, g(Ask), g(Ask), g(Ask)},
		discovery:   "Verify every assumption by running tests and experiments and cite the evidence. Nothing the plan depends on is taken on trust.",
		questions:   "Have the owner confirm every non-trivial assumption before the plan relies on it.",
		planDetail:  "Give step-level guidance, explicit non-goals, a test plan and acceptance criteria written so the owner can sign them off.",
		supervision: "Review each milestone's diff, report to the owner at each milestone and again at the end.",
	},
}

// Resolve is the policy a slider position stands for. A position outside 1 to 9 is clamped.
func Resolve(level int) Policy {
	if level < MinLevel {
		level = MinLevel
	}
	if level > MaxLevel {
		level = MaxLevel
	}
	pr := presets[level-1]
	p := Policy{Level: level, Name: pr.name, Gates: map[string]Gate{},
		Discovery: pr.discovery, Questions: pr.questions, PlanDetail: pr.planDetail, Supervision: pr.supervision}
	for i, c := range Classes {
		p.Gates[string(c)] = pr.gates[i]
	}
	return p
}

// ParsePolicy reads a policy stored on a work item. An empty or unreadable value resolves from level.
func ParsePolicy(raw string, level int) Policy {
	if strings.TrimSpace(raw) != "" {
		var p Policy
		if json.Unmarshal([]byte(raw), &p) == nil && ValidLevel(p.Level) && len(p.Gates) > 0 {
			return p
		}
	}
	return Resolve(level)
}

// Marshal is the policy as stored on the work item.
func (p Policy) Marshal() string {
	raw, _ := json.Marshal(p)
	return string(raw)
}

// classLabel is how a class reads to the owner.
var classLabel = map[Class]string{
	ClassApproach:     "Which approach to take",
	ClassAssumption:   "Assumptions about what you want",
	ClassHandoff:      "Handing the plan to the implementer",
	ClassPlanRevision: "Revising the plan during implementation",
	ClassScope:        "Changing scope or direction, or challenging the objective",
	ClassRisky:        "Irreversible, destructive, external or costly actions",
}

// WorkGroups is one preset's display summary, in the three groups the slider shows.
type WorkGroups struct {
	DecidesAlone    []string `json:"decides_alone"`
	DecidesAndTells []string `json:"decides_and_tells"`
	AsksFirst       []string `json:"asks_first"`
}

// Groups sorts a policy's classes into what the manager decides alone, decides and reports, and
// asks about first, as short labels for the owner.
func (p Policy) Groups() WorkGroups {
	out := WorkGroups{DecidesAlone: []string{}, DecidesAndTells: []string{}, AsksFirst: []string{}}
	for _, c := range Classes {
		gt, ok := p.Gates[string(c)]
		if !ok {
			continue
		}
		label := classLabel[c]
		note := ""
		if gt.Note != "" {
			note = " (" + gt.Note + ")"
		}
		switch gt.Disposition {
		case Decide:
			out.DecidesAlone = append(out.DecidesAlone, label)
		case Inform:
			if gt.IfImportant == Ask {
				out.DecidesAndTells = append(out.DecidesAndTells, "Minor: "+strings.ToLower(label[:1])+label[1:])
				out.AsksFirst = append(out.AsksFirst, "Important: "+strings.ToLower(label[:1])+label[1:])
			} else {
				out.DecidesAndTells = append(out.DecidesAndTells, label)
			}
		default:
			out.AsksFirst = append(out.AsksFirst, label+note)
		}
	}
	return out
}

// PresetInfo is one slider position as the policy endpoint reports it.
type PresetInfo struct {
	Level  int        `json:"level"`
	Name   string     `json:"name"`
	Policy Policy     `json:"policy"`
	Groups WorkGroups `json:"groups"`
}

// Presets are the nine slider positions, loosest first.
func Presets() []PresetInfo {
	out := make([]PresetInfo, 0, MaxLevel)
	for l := MinLevel; l <= MaxLevel; l++ {
		p := Resolve(l)
		out = append(out, PresetInfo{Level: l, Name: p.Name, Policy: p, Groups: p.Groups()})
	}
	return out
}

// Render is the policy as text for the manager: each class with what the manager may do, then the
// four dials.
func (p Policy) Render() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Autonomy level %d of %d (%s).\n\nDecision authority:\n", p.Level, MaxLevel, p.Name)
	for _, c := range Classes {
		gt, ok := p.Gates[string(c)]
		if !ok {
			continue
		}
		fmt.Fprintf(&b, "- %s (class %q): %s", classLabel[c], string(c), dispositionText(gt.Disposition))
		if gt.IfImportant != "" && gt.IfImportant != gt.Disposition {
			fmt.Fprintf(&b, "; if you mark the decision important (important=true), %s", dispositionText(gt.IfImportant))
		}
		if gt.Note != "" {
			fmt.Fprintf(&b, " [%s]", gt.Note)
		}
		b.WriteString("\n")
	}
	b.WriteString("\nHow to work at this level:\n")
	fmt.Fprintf(&b, "- Discovery: %s\n- Questions: %s\n- Plan detail: %s\n- Supervision: %s\n", p.Discovery, p.Questions, p.PlanDetail, p.Supervision)
	return b.String()
}

func dispositionText(d Disposition) string {
	switch d {
	case Decide:
		return "decide alone and carry on; it is only logged"
	case Inform:
		return "decide, act and post a checkpoint so the owner sees it"
	}
	return "ask the owner first and wait for the answer"
}
