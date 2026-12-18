package work

import (
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"

	"github.com/nickreck/aimessage/internal/factory"
	"github.com/nickreck/aimessage/internal/store"
)

// SkillInfo is what the work item logic knows of a skill of the library that its project may use:
// everything the planner may see, and never a secret.
type SkillInfo struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	ReadOnly    bool     `json:"read_only"`
	Risk        []string `json:"risk"`
}

// SkillRef is a skill as an approval request lists it.
type SkillRef struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	ReadOnly bool   `json:"read_only"`
}

// allowedSkills are the skills the work item's project may use, sorted by id. Nil without the hook.
func (s *Service) allowedSkills(w store.Work) []SkillInfo {
	if s.Skills == nil {
		return nil
	}
	list := append([]SkillInfo(nil), s.Skills(w)...)
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	return list
}

func skillIDs(list []SkillInfo) []string {
	out := make([]string, len(list))
	for i, sk := range list {
		out[i] = sk.ID
	}
	return out
}

func skillByID(list []SkillInfo) map[string]SkillInfo {
	m := make(map[string]SkillInfo, len(list))
	for _, sk := range list {
		m[sk.ID] = sk
	}
	return m
}

// SkillsText is the planner's list of allowed skills: id, name, what it is for, whether it is
// read-only and the risk facts it sets. Empty when there are none.
func SkillsText(list []SkillInfo) string {
	if len(list) == 0 {
		return ""
	}
	var b strings.Builder
	for _, sk := range list {
		access := "can change things outside the session"
		if sk.ReadOnly {
			access = "read-only"
		}
		fmt.Fprintf(&b, "- %s (%s): %s [%s", sk.ID, sk.Name, firstNonEmpty(strings.TrimSpace(sk.Description), "no description"), access)
		if len(sk.Risk) > 0 {
			b.WriteString("; raises the grade: " + strings.Join(sk.Risk, ", "))
		}
		b.WriteString("]\n")
	}
	return b.String()
}

// skillsSection is the part of the planner's prompt about skills.
func skillsSection(list []SkillInfo) string {
	if len(list) == 0 {
		return ""
	}
	return `# Skills

Skills give a session access to something beyond the code (a database, a cloud account). You may list in a piece's "skills" (submit_plan_graph) the ids of the skills that piece's builder needs, from this list only. Only that piece's builder gets them; its reviewer gets the read-only ones among them. Give a piece only what it needs. A skill that can change things raises the piece's grade (a stronger builder) and, under the autonomy policy, makes the owner approve the plan before building starts. You yourself have the read-only skills below and may use them to investigate; you cannot use the others.

` + SkillsText(list)
}

// stateSkills is the allowed skills as get_work_state shows them.
func stateSkills(list []SkillInfo) []SkillInfo {
	out := make([]SkillInfo, len(list))
	for i, sk := range list {
		sk.Risk = nonNil(sk.Risk)
		out[i] = sk
	}
	return out
}

// graphSkillRefs are the distinct skills the graph's pieces list, in first-use order.
func graphSkillRefs(g factory.Graph, byID map[string]SkillInfo) []SkillRef {
	var out []SkillRef
	seen := map[string]bool{}
	for _, p := range g.Pieces {
		for _, id := range p.Skills {
			if seen[id] {
				continue
			}
			seen[id] = true
			sk, ok := byID[id]
			if !ok {
				sk = SkillInfo{ID: id, Name: id}
			}
			out = append(out, SkillRef{ID: sk.ID, Name: sk.Name, ReadOnly: sk.ReadOnly})
		}
	}
	return out
}

// writeSkillNames are the names of the skills in refs that are not read-only.
func writeSkillNames(refs []SkillRef) []string {
	var out []string
	for _, r := range refs {
		if !r.ReadOnly {
			out = append(out, r.Name)
		}
	}
	return out
}

// skillsApprovalLine is the line the owner reads in the approval request.
func skillsApprovalLine(names []string) string {
	return "This plan gives builders access to: " + strings.Join(names, ", ")
}

// skillRiskOf maps the skills to what grading needs, by id.
func skillRiskOf(list []SkillInfo) map[string]factory.SkillRisk {
	m := make(map[string]factory.SkillRisk, len(list))
	for _, sk := range list {
		m[sk.ID] = factory.SkillRisk{Name: sk.Name, Risk: sk.Risk}
	}
	return m
}

var (
	riskWarnMu sync.Mutex
	riskWarned = map[string]bool{}
)

// ResetRiskWarnings forgets which ignored risk facts were logged. Tests call it.
func ResetRiskWarnings() {
	riskWarnMu.Lock()
	riskWarned = map[string]bool{}
	riskWarnMu.Unlock()
}

// warnIgnoredRisk logs once per work item, skill and fact that a used skill's risk fact is not in
// the work item's recorded grading rubric (the settings changed since the request began).
func warnIgnoredRisk(workID string, list []SkillInfo, used map[string]bool, g factory.GradingRubric) {
	for _, sk := range list {
		if !used[sk.ID] {
			continue
		}
		for _, f := range sk.Risk {
			if _, _, ok := g.Fact(f); ok {
				continue
			}
			key := workID + "\x00" + sk.ID + "\x00" + f
			riskWarnMu.Lock()
			dup := riskWarned[key]
			riskWarned[key] = true
			riskWarnMu.Unlock()
			if !dup {
				slog.Warn("work: a skill's risk fact is not in this request's grading rubric, so it is ignored", "work", workID, "skill", sk.ID, "fact", f)
			}
		}
	}
}

// pieceSkills are the skills the piece of the executed graph lists.
func pieceSkills(gx *ExecGraph, id string) []string {
	if gx == nil {
		return nil
	}
	p, ok := gx.Graph.Piece(id)
	if !ok {
		return nil
	}
	return append([]string(nil), p.Skills...)
}

// BuilderSkills are the skills a piece's builder is given: exactly the ones the piece lists, and
// only those the project may use.
func (s *Service) BuilderSkills(w store.Work, gx *ExecGraph, pieceID string) []string {
	byID := skillByID(s.allowedSkills(w))
	var out []string
	for _, id := range pieceSkills(gx, pieceID) {
		if _, ok := byID[id]; ok {
			out = append(out, id)
		}
	}
	return out
}

// ReviewerSkills are the read-only skills among the piece's: what its reviewer is given. The
// reviewer of the whole change (empty piece) gets none.
func (s *Service) ReviewerSkills(w store.Work, gx *ExecGraph, pieceID string) []string {
	if pieceID == "" {
		return nil
	}
	byID := skillByID(s.allowedSkills(w))
	var out []string
	for _, id := range pieceSkills(gx, pieceID) {
		if sk, ok := byID[id]; ok && sk.ReadOnly {
			out = append(out, id)
		}
	}
	return out
}

// builderSkillLines are the names and descriptions of a builder's skills, for its prompt.
func (s *Service) builderSkillLines(w store.Work, ids []string) []string {
	byID := skillByID(s.allowedSkills(w))
	var out []string
	for _, id := range ids {
		if sk, ok := byID[id]; ok {
			line := sk.Name
			if d := strings.TrimSpace(sk.Description); d != "" {
				line += ": " + d
			}
			out = append(out, line)
		}
	}
	return out
}
