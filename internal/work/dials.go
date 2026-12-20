package work

import (
	"fmt"
	"strings"
)

// Dials are the eight job settings behind the autonomy slider, each 1 (loosest) to 5 (strictest).
// A slider position is a preset vector of dials; the owner may fine-tune the first six. Code review
// and test level are always at the strictest (withStrictQualityBar). The policy (gates and prompt
// texts) is resolved from the dials (ResolveDials), never the other way round.
type Dials struct {
	// Discovery is how much the planner investigates before it plans.
	Discovery int `json:"discovery"`
	// Requirements is how much the planner asks the owner about what they want (the assumption gate).
	Requirements int `json:"requirements"`
	// PlannerFreedom is what the planner decides alone (the approach, handoff, plan revision and scope gates).
	PlannerFreedom int `json:"planner_freedom"`
	// PlanDetail is how much detail the plan gives the builders.
	PlanDetail int `json:"plan_detail"`
	// Supervision is how closely the planner follows the builders' work.
	Supervision int `json:"supervision"`
	// ConsultRights is what the planner may answer alone when a builder or reviewer asks it.
	ConsultRights int `json:"consult_rights"`
	// CodeReview is how strict the independent code review is.
	CodeReview int `json:"code_review"`
	// TestLevel is how much automated testing the builders must add.
	TestLevel int `json:"test_level"`
}

// Dial ids, in display order.
const (
	DialDiscovery      = "discovery"
	DialRequirements   = "requirements"
	DialPlannerFreedom = "planner_freedom"
	DialPlanDetail     = "plan_detail"
	DialSupervision    = "supervision"
	DialConsultRights  = "consult_rights"
	DialCodeReview     = "code_review"
	DialTestLevel      = "test_level"
)

// DialIDs lists every dial id in display order.
var DialIDs = []string{DialDiscovery, DialRequirements, DialPlannerFreedom, DialPlanDetail, DialSupervision, DialConsultRights, DialCodeReview, DialTestLevel}

// TunableDialIDs lists the ids of the dials the owner can change, in display order: every dial but
// code review and test level.
func TunableDialIDs() []string {
	out := make([]string, 0, len(DialIDs))
	for _, id := range DialIDs {
		if !IsQualityDial(id) {
			out = append(out, id)
		}
	}
	return out
}

// IsQualityDial says the dial named id is code review or test level, which are always at the
// strictest and cannot be changed.
func IsQualityDial(id string) bool { return id == DialCodeReview || id == DialTestLevel }

// MinDial, MaxDial and DefaultDial bound one dial; DefaultDial is the middle, what every preset uses
// for consult rights, and what a stored value that is unset or out of range reads as.
const (
	MinDial     = 1
	MaxDial     = 5
	DefaultDial = 3
)

// ptr is the address of the dial named id, or nil for an unknown name.
func (d *Dials) ptr(id string) *int {
	switch id {
	case DialDiscovery:
		return &d.Discovery
	case DialRequirements:
		return &d.Requirements
	case DialPlannerFreedom:
		return &d.PlannerFreedom
	case DialPlanDetail:
		return &d.PlanDetail
	case DialSupervision:
		return &d.Supervision
	case DialConsultRights:
		return &d.ConsultRights
	case DialCodeReview:
		return &d.CodeReview
	case DialTestLevel:
		return &d.TestLevel
	}
	return nil
}

// Get is the value of the dial named id (0 for an unknown name).
func (d Dials) Get(id string) int {
	if p := d.ptr(id); p != nil {
		return *p
	}
	return 0
}

// Set sets the dial named id. An unknown name or a value outside 1 to 5 is an error.
func (d *Dials) Set(id string, v int) error {
	p := d.ptr(id)
	if p == nil {
		return fmt.Errorf("unknown dial %q: the dials are %s", id, strings.Join(TunableDialIDs(), ", "))
	}
	if v < MinDial || v > MaxDial {
		return fmt.Errorf("dial %s must be %d to %d", id, MinDial, MaxDial)
	}
	*p = v
	return nil
}

// Validate reports the first dial outside 1 to 5.
func (d Dials) Validate() error {
	for _, id := range DialIDs {
		if v := d.Get(id); v < MinDial || v > MaxDial {
			return fmt.Errorf("dial %s must be %d to %d (got %d)", id, MinDial, MaxDial, v)
		}
	}
	return nil
}

// ValidateAt reports the first dial outside 1 to 5 once d fine-tunes the slider position level: a
// dial that is 0 takes the position's value, and code review and test level are not checked,
// because whatever was asked for them is replaced by the strictest.
func (d Dials) ValidateAt(level int) error {
	return d.FillFrom(PresetDials(level)).withStrictQualityBar().Validate()
}

// FillFrom sets every dial that is 0 to its value in base. A value outside 0 to 5 is left for
// Validate to refuse.
func (d Dials) FillFrom(base Dials) Dials {
	for _, id := range DialIDs {
		if d.Get(id) == 0 {
			*d.ptr(id) = base.Get(id)
		}
	}
	return d
}

// normalized is d with every dial that is unset or out of range at the middle, for reading a
// stored value defensively.
func (d Dials) normalized() Dials {
	for _, id := range DialIDs {
		if v := d.Get(id); v < MinDial || v > MaxDial {
			*d.ptr(id) = DefaultDial
		}
	}
	return d
}

// Changed lists the ids of the dials that differ between d and o, in display order.
func (d Dials) Changed(o Dials) []string {
	var out []string
	for _, id := range DialIDs {
		if d.Get(id) != o.Get(id) {
			out = append(out, id)
		}
	}
	return out
}

// presetDials are the slider positions as dial vectors, loosest first: discovery, requirements,
// planner freedom, plan detail, supervision, consult rights, code review, test level. Code review and
// test level are at the strictest in every position.
var presetDials = [MaxLevel]Dials{
	{1, 1, 1, 1, 1, 3, 5, 5}, // Free rein
	{1, 1, 2, 1, 2, 3, 5, 5}, // Hands off
	{2, 2, 2, 2, 2, 3, 5, 5}, // Light touch
	{2, 2, 3, 3, 3, 3, 5, 5}, // Plan check
	{3, 3, 4, 3, 3, 3, 5, 5}, // Balanced
	{4, 4, 4, 4, 4, 3, 5, 5}, // Careful
	{5, 4, 5, 5, 4, 3, 5, 5}, // Close
	{5, 5, 5, 5, 4, 3, 5, 5}, // Very close
	{5, 5, 5, 5, 5, 3, 5, 5}, // Strict
}

// PresetDials is the dial vector of a slider position (clamped to 1 to 9).
func PresetDials(level int) Dials { return presetDials[clampLevel(level)-1] }

func clampLevel(level int) int { return min(max(level, MinLevel), MaxLevel) }

// dialLevel is one position of one dial: what the owner reads, and the prompt text it gives the
// planner (for the dials that are text).
type dialLevel struct {
	label, description string
	text               string
}

// dialDef is one dial as the owner sees it.
type dialDef struct {
	id, label, description string
	levels                 [MaxDial]dialLevel
}

// dialDefs are the eight dials. Labels and descriptions are plain language for the owner; the
// texts are the planner's instructions, taken from the wording of the original presets.
var dialDefs = []dialDef{
	{id: DialDiscovery, label: "Discovery", description: "How much the planner looks into the code and the problem before it plans.",
		levels: [MaxDial]dialLevel{
			{"Quick look", "Reads just enough to plan, and does not double-check what it can infer.",
				"Read enough to write a plan someone can execute. Do not verify what you can reasonably infer."},
			{"Check key points", "Reads the relevant code and checks the claims the plan rests on.",
				"Read the relevant code and check the claims your plan rests on. Run a test or command when it settles a question quickly."},
			{"Verify", "Verifies the plan's assumptions by reading the code and running the tests.",
				"Verify the assumptions your plan depends on: read the code paths involved, run the relevant tests, reproduce the problem when there is one. Cite what you found."},
			{"Thorough", "Verifies the assumptions, and runs experiments when reading is not enough.",
				"Verify the assumptions your plan depends on by reading the code and running the relevant tests. Cite what you found, and run an experiment when reading is not enough."},
			{"Prove everything", "Backs every finding with evidence from tests and experiments.",
				"Verify every assumption by running tests and small experiments, and cite the evidence for each finding. Do not rely on how the code looks: nothing the plan depends on is taken on trust."},
		}},
	{id: DialRequirements, label: "Requirements gathering", description: "How much the planner asks you about what you want before it builds on a guess.",
		levels: [MaxDial]dialLevel{
			{"Blockers only", "Asks only when it cannot go on without you, and otherwise assumes.",
				"Ask only about a blocker: something you cannot proceed without and cannot decide yourself."},
			{"A few questions", "Asks the few questions whose answers change the work, and tells you what it assumed.",
				"Ask a few material questions, the ones whose answers change the work. Decide the rest and say what you assumed."},
			{"Important points", "Asks about the important open points, and tells you about the minor guesses it made.",
				"Ask about important ambiguities, the ones where two readings lead to different work. Do not ask what the code can answer."},
			{"Every assumption", "Asks you about every assumption about what you want.",
				"Ask about every assumption about what the owner wants, not only the important ones. Do not ask what the code can answer."},
			{"Sign-off", "Asks you to confirm every assumption and to sign off the acceptance criteria.",
				"Have the owner confirm every non-trivial assumption before the plan relies on it, and have the owner sign off the acceptance criteria."},
		}},
	{id: DialPlannerFreedom, label: "Planner freedom", description: "What the planner may decide on its own: the approach, starting the build, changing the plan and changing scope.",
		levels: [MaxDial]dialLevel{
			{"Free hand", "Picks the approach, starts building, revises the plan and adjusts scope, and tells you.", ""},
			{"Starts alone", "Picks the approach and starts building without waiting; asks before changing scope.", ""},
			{"Plan approval", "Picks the approach alone, but you approve the plan before building starts.", ""},
			{"Tells you its choices", "Tells you the approach it picked; you approve the plan and any change of scope.", ""},
			{"Asks first", "Asks you before it picks an approach, starts building, revises the plan or changes scope.", ""},
		}},
	{id: DialPlanDetail, label: "Plan detail", description: "How much detail the plan gives the builders.",
		levels: [MaxDial]dialLevel{
			{"Outcome only", "The goal, the acceptance criteria and the key findings; the builders choose the steps.",
				"State the outcome, the acceptance criteria and the key findings. Leave the steps to the implementer."},
			{"With constraints", "Adds the main constraints the builders must respect.",
				"State the outcome, the acceptance criteria, the key findings and the main constraints."},
			{"With guidance", "Adds the assumptions made and guidance where the path is not obvious.",
				"Give the outcome, the criteria, the key findings, constraints, the assumptions you made, and guidance where the path is not obvious."},
			{"Ordered", "Adds the order of the work and what is explicitly left out.",
				"Give the outcome, the criteria, the key findings, the constraints and your assumptions, plus the order of work and explicit non-goals."},
			{"Step by step", "Step-by-step guidance, a test plan and criteria you can sign off.",
				"Give step-level guidance: the order of work, the files and functions involved, explicit non-goals, a test plan and acceptance criteria written so the owner can sign them off."},
		}},
	{id: DialSupervision, label: "Supervision", description: "How closely the planner checks the builders' work as it goes.",
		levels: [MaxDial]dialLevel{
			{"At the end", "Checks the result once, at the end.",
				"Check the result once, at the end, against the acceptance criteria."},
			{"Milestones", "Looks at the milestones the builders report, and checks the result.",
				"Review the work at the milestones the implementer reports, and check the final result."},
			{"Every milestone", "Reviews every milestone and checks the result against the criteria.",
				"Review the work at each milestone and check the final result against the criteria."},
			{"Before moving on", "Reviews each milestone's changes before the work moves on.",
				"Review each milestone's diff against the plan before the work moves on, and check the final result against the criteria."},
			{"Reports to you", "Reviews each milestone's changes and reports to you at each one and at the end.",
				"Review each milestone's diff, report to the owner at each milestone and again at the end."},
		}},
	{id: DialConsultRights, label: "Answering builders' questions", description: "What the planner may answer on its own when a builder or reviewer asks it something.",
		levels: [MaxDial]dialLevel{
			{"Planner answers", "Answers every question itself, except about risky actions.", ""},
			{"Answers and tells you", "Answers and tells you; asks you about scope changes and risky actions.", ""},
			{"Like its own decisions", "Follows the same rules as the planner's own decisions.", ""},
			{"Mostly asks you", "Asks you about guesses on what you want, starting work, scope and risky actions.", ""},
			{"Always asks you", "Asks you about every decision, and answers only plain facts itself.", ""},
		}},
	{id: DialCodeReview, label: "Code review", description: "How strict the independent review of the code is.",
		levels: [MaxDial]dialLevel{
			{"Essentials", "Only what breaks correctness, safety or the acceptance criteria.",
				"Code review: essentials only. The review reports only what breaks correctness, safety or the acceptance criteria; tidiness and style are not checked."},
			{"Light", "Tidiness and error handling are noted, without style nitpicks.",
				"Code review: light. Unrelated edits and error handling are noted but not required, and style nits are skipped."},
			{"Standard", "The usual checks; tidiness and error handling are noted but not required.",
				"Code review: standard (the default). Unrelated edits and error handling are noted but not required."},
			{"Strict", "Unrelated edits and poor error handling must be fixed.",
				"Code review: strict. No unrelated edits, debug output or dead code, and errors are handled and reported, not swallowed: both are required."},
			{"Very strict", "Also requires clear, simple code, and reports minor issues too.",
				"Code review: very strict. As strict, and the code is clear: good names, no duplication, the simplest design that works. Minor findings are reported as well."},
		}},
	{id: DialTestLevel, label: "Testing", description: "How much automated testing the builders must add.",
		levels: [MaxDial]dialLevel{
			{"Existing tests pass", "No new tests are required; the build and the existing tests must pass.",
				"Testing: existing tests pass. New tests are not required; the existing tests and the build must pass."},
			{"Where practical", "Tests are added where practical.",
				"Testing: where practical. Add tests where practical; the existing tests and the build must pass."},
			{"Standard", "New or changed behaviour must have tests.",
				"Testing: standard (the default). New or changed behaviour has automated tests, and the tests and the build pass."},
			{"Edge cases", "Tests must also cover errors and edge cases.",
				"Testing: edge cases. New or changed behaviour has automated tests that cover error paths and edge cases, not only the happy path."},
			{"Thorough", "Also a test for every bug fix; tests are isolated and repeatable.",
				"Testing: thorough. Tests cover error paths and edge cases, every bug fix has a test that fails without the fix, and tests are isolated and deterministic."},
		}},
}

func dialDefOf(id string) dialDef {
	for _, d := range dialDefs {
		if d.id == id {
			return d
		}
	}
	return dialDef{}
}

// dialText is the planner or quality-bar text of a dial at a level.
func dialText(id string, v int) string {
	return dialDefOf(id).levels[min(max(v, MinDial), MaxDial)-1].text
}

// DialLevelInfo is one position of one dial, as GET /v1/work/policy reports it.
type DialLevelInfo struct {
	Level       int    `json:"level"`
	Label       string `json:"label"`
	Description string `json:"description"`
}

// DialInfo is one dial, as GET /v1/work/policy reports it: the app draws every label from it.
type DialInfo struct {
	ID          string          `json:"id"`
	Label       string          `json:"label"`
	Description string          `json:"description"`
	Levels      []DialLevelInfo `json:"levels"`
}

// DialInfos are the dials the owner can change, in display order: every dial but code review and
// test level, which are always at the strictest.
func DialInfos() []DialInfo {
	out := make([]DialInfo, 0, len(dialDefs))
	for _, d := range dialDefs {
		if IsQualityDial(d.id) {
			continue
		}
		info := DialInfo{ID: d.id, Label: d.label, Description: d.description}
		for i, l := range d.levels {
			info.Levels = append(info.Levels, DialLevelInfo{Level: i + 1, Label: l.label, Description: l.description})
		}
		out = append(out, info)
	}
	return out
}

// withStrictQualityBar is d with code review and test level at the strictest, whatever was asked.
func (d Dials) withStrictQualityBar() Dials {
	d.CodeReview, d.TestLevel = MaxDial, MaxDial
	return d
}

// freedomGates are the approach, handoff, plan revision and scope gates per planner_freedom level.
var freedomGates = [MaxDial][4]Disposition{
	{Decide, Inform, Decide, Inform},
	{Decide, Inform, Inform, Ask},
	{Decide, Ask, Inform, Ask},
	{Inform, Ask, Inform, Ask},
	{Ask, Ask, Ask, Ask},
}

// assumptionGates are the assumption gate per requirements level.
var assumptionGates = [MaxDial]Gate{
	g(Decide),
	g(Inform),
	{Disposition: Inform, IfImportant: Ask, Note: "ask when the assumption is important"},
	g(Ask),
	{Disposition: Ask, Note: "every non-trivial assumption"},
}

const signOffNote = "the acceptance criteria are signed off"

// ResolveDials is the policy the dials stand for: the gates, the prompt texts and the gates for
// builders' and reviewers' questions. Level and Name are left for the caller (PolicyFor); risky
// always asks, and code review and test level are always at the strictest.
func ResolveDials(d Dials) Policy {
	d = d.normalized().withStrictQualityBar()
	fg := freedomGates[d.PlannerFreedom-1]
	gates := map[string]Gate{
		string(ClassApproach):     g(fg[0]),
		string(ClassAssumption):   assumptionGates[d.Requirements-1],
		string(ClassHandoff):      g(fg[1]),
		string(ClassPlanRevision): g(fg[2]),
		string(ClassScope):        g(fg[3]),
		string(ClassRisky):        g(Ask),
	}
	if d.Requirements == MaxDial {
		h := gates[string(ClassHandoff)]
		h.Note = signOffNote
		gates[string(ClassHandoff)] = h
	}
	return Policy{Gates: gates, ConsultGates: consultGates(d.ConsultRights, gates), Dials: d,
		Discovery: dialText(DialDiscovery, d.Discovery), Questions: dialText(DialRequirements, d.Requirements),
		PlanDetail: dialText(DialPlanDetail, d.PlanDetail), Supervision: dialText(DialSupervision, d.Supervision)}
}

// consultGates are the gates for answering a builder's or reviewer's question at a consult_rights
// level. At the middle level they are the planner's own gates, which is how every consult was
// gated before the dial existed.
func consultGates(level int, own map[string]Gate) map[string]Gate {
	out := map[string]Gate{}
	set := func(d Disposition, classes ...Class) {
		for _, c := range classes {
			out[string(c)] = g(d)
		}
	}
	switch level {
	case 1:
		set(Decide, ClassApproach, ClassAssumption, ClassHandoff, ClassPlanRevision, ClassScope)
		set(Ask, ClassRisky)
	case 2:
		set(Inform, ClassApproach, ClassAssumption, ClassHandoff, ClassPlanRevision)
		set(Ask, ClassScope, ClassRisky)
	case 4:
		set(Inform, ClassApproach, ClassPlanRevision)
		set(Ask, ClassAssumption, ClassHandoff, ClassScope, ClassRisky)
	case 5:
		set(Ask, Classes...)
	default:
		for k, v := range own {
			out[k] = v
		}
	}
	return out
}

// PolicyFor is the policy of a slider position, fine-tuned by dials when given. Dials that are 0
// take the position's value; code review and test level are always at the strictest, so a value
// asked for them is ignored. The result is Custom when the dials differ from the position's.
func PolicyFor(level int, d *Dials) Policy {
	level = clampLevel(level)
	if d == nil {
		return Resolve(level)
	}
	preset := PresetDials(level)
	full := d.FillFrom(preset).withStrictQualityBar()
	p := ResolveDials(full)
	p.Level, p.Name, p.Custom = level, presets[level-1].name, full != preset
	return p
}

// QualityBarText is the standard of a policy's code review and testing, as the section the
// builders, the single worker and the reviewers read.
func (p Policy) QualityBarText() string {
	d := p.Dials.normalized()
	return "# Quality bar for this job\n\n- " + dialText(DialCodeReview, d.CodeReview) + "\n- " + dialText(DialTestLevel, d.TestLevel) + "\n"
}

// QualityBarChangedText tells a builder or the worker the owner changed the quality bar.
func QualityBarChangedText(from, to Policy) string {
	var parts []string
	for _, id := range []string{DialCodeReview, DialTestLevel} {
		a, b := from.Dials.normalized().Get(id), to.Dials.normalized().Get(id)
		if a != b {
			def := dialDefOf(id)
			parts = append(parts, fmt.Sprintf("%s from %q to %q", strings.ToLower(def.label), def.levels[a-1].label, def.levels[b-1].label))
		}
	}
	return "The owner changed the quality bar for this job (" + strings.Join(parts, ", ") + "). It applies from now on, to your work and to its review:\n\n" +
		qualityBarLines(to.QualityBarText())
}

// qualityBarLines strips the heading of the quality-bar section for use inside a message.
func qualityBarLines(s string) string {
	return strings.TrimSpace(strings.TrimPrefix(s, "# Quality bar for this job\n\n"))
}

// renderDials is the dial section of the planner's policy text.
func (p Policy) renderDials() string {
	d := p.Dials.normalized()
	var b strings.Builder
	b.WriteString("\nJob settings (each 1 = loosest to 5 = strictest):\n")
	for _, def := range dialDefs {
		v := d.Get(def.id)
		fmt.Fprintf(&b, "- %s: %d (%s). %s\n", def.label, v, def.levels[v-1].label, def.levels[v-1].description)
	}
	if d.ConsultRights != DefaultDial && len(p.ConsultGates) > 0 {
		b.WriteString("\nWhen a builder or reviewer consults you, the daemon gates your answer by these rules instead of your own:\n")
		for _, c := range Classes {
			if gt, ok := p.ConsultGates[string(c)]; ok {
				fmt.Fprintf(&b, "- %s (class %q): %s\n", classLabel[c], string(c), dispositionText(gt.Disposition))
			}
		}
	}
	b.WriteString("\nThe builders and reviewers work to this quality bar; write acceptance criteria that match its testing level:\n" + qualityBarLines(p.QualityBarText()) + "\n")
	return b.String()
}
