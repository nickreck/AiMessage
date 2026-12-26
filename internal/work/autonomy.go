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
	// The four non-gate settings, as text for the manager prompt.
	Discovery   string `json:"discovery"`
	Questions   string `json:"questions"`
	PlanDetail  string `json:"plan_detail"`
	Supervision string `json:"supervision"`
	// Dials are the eight job settings the policy was resolved from.
	Dials Dials `json:"dials"`
	// Custom says the dials were fine-tuned away from the preset of Level.
	Custom bool `json:"custom,omitempty"`
	// Experiment is the arm of the dial experiment the commission was randomised into (ArmMax or
	// ArmPreset), or ArmOwner when its owner set Discovery or Plan detail while the experiment was
	// on; empty when it is not part of one.
	Experiment string `json:"experiment,omitempty"`
	// ConsultGates gate the planner's answers to builders' and reviewers' questions, keyed by
	// class. Empty (a policy stored before them) means the planner's own Gates.
	ConsultGates map[string]Gate `json:"consult_gates,omitempty"`
}

// ConsultDispositionFor is what the planner may do with its answer to a builder's or reviewer's
// question of class c.
func (p Policy) ConsultDispositionFor(c Class, important bool) Disposition {
	if len(p.ConsultGates) == 0 {
		return p.DispositionFor(c, important)
	}
	return Policy{Gates: p.ConsultGates}.DispositionFor(c, important)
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

// preset is one position of the slider: its name; its dials are presetDials.
type preset struct {
	name string
}

func g(d Disposition) Gate { return Gate{Disposition: d} }

var presets = [MaxLevel]preset{
	{name: "Free rein"},
	{name: "Hands off"},
	{name: "Light touch"},
	{name: "Plan check"},
	{name: "Balanced"},
	{name: "Careful"},
	{name: "Close"},
	{name: "Very close"},
	{name: "Strict"},
}

// Resolve is the policy a slider position stands for: its preset dials, resolved. A position
// outside 1 to 9 is clamped.
func Resolve(level int) Policy {
	level = clampLevel(level)
	p := ResolveDials(presetDials[level-1])
	p.Level, p.Name = level, presets[level-1].name
	return p
}

// ParsePolicy reads a policy stored on a work item. An empty or unreadable value resolves from level.
// A policy stored before the dials existed keeps its gates and texts and gets its level's dials.
func ParsePolicy(raw string, level int) Policy {
	if strings.TrimSpace(raw) != "" {
		var p Policy
		if json.Unmarshal([]byte(raw), &p) == nil && ValidLevel(p.Level) && len(p.Gates) > 0 {
			if p.Dials == (Dials{}) {
				// Stored before the dials existed: its gates and texts stand, its dials are its level's.
				p.Dials = PresetDials(p.Level)
			}
			p.Dials = p.Dials.normalized()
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

// Render is the policy as text for the manager: each class with what the manager may do, the four
// text settings, then the eight dials and the quality bar.
func (p Policy) Render() string {
	var b strings.Builder
	name := p.Name
	if p.Custom {
		name += ", fine-tuned"
	}
	fmt.Fprintf(&b, "Autonomy level %d of %d (%s).\n\nDecision authority:\n", p.Level, MaxLevel, name)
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
	b.WriteString(p.renderDials())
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
