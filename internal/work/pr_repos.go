package work

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/nickreck/guild/internal/store"
)

// A commission across projects has one pull request in each project with a merged piece. Its
// entries name the project in data.repo ("" or missing for the primary one, as before projects),
// and each pull request's own phase is recorded (KindPRPhase) so the commission's phase can be the
// least advanced of them.

// KindPRPhase is the phase of one pull request of a commission across projects (data.repo,
// data.phase), written when it changes.
const KindPRPhase = "pr_phase"

// prPhaseRank orders the phases of an open pull request, least advanced first.
var prPhaseRank = map[string]int{PhasePROpen: 0, PhaseDraftReady: 1, PhaseInReview: 2}

// aggregatePRPhase is the phase of a commission whose pull requests are in phases: the least
// advanced one while any is open (pr_open, draft_ready, in_review), else merged when every one
// merged and not_merged otherwise.
func aggregatePRPhase(phases []string) string {
	open, allMerged := "", true
	for _, p := range phases {
		if rank, ok := prPhaseRank[p]; ok && (open == "" || rank < prPhaseRank[open]) {
			open = p
		}
		allMerged = allMerged && p == PhaseMerged
	}
	switch {
	case open != "":
		return open
	case allMerged:
		return PhaseMerged
	}
	return PhaseNotMerged
}

// endedPhase is the phase a pull request's final state puts it in, or "" while it is open.
func endedPhase(state string) string {
	switch strings.ToUpper(state) {
	case PRStateMerged:
		return PhaseMerged
	case PRStateClosed:
		return PhaseNotMerged
	}
	return ""
}

// PieceRepo is a project of the work item as pieces name it ("" for the primary one), from name:
// empty or the primary project's name is the primary one. Another name is refused.
func PieceRepo(w store.Work, name string) (string, error) {
	if name == "" || name == w.Repo {
		return "", nil
	}
	extras := extraRepoNames(w)
	if slices.Contains(extras, name) {
		return name, nil
	}
	return "", fmt.Errorf("%w: the work item does not change project %q; its projects are %s", ErrBadRequest, name, strings.Join(append([]string{w.Repo}, extras...), ", "))
}

// repoKey is an idempotency key about the pull request of a project: key itself for the primary
// project, so entries written before projects still match.
func repoKey(key, repo string) string {
	if repo == "" {
		return key
	}
	return key + ":" + repo
}

// withRepo adds the project to an entry's data when it is not the primary one.
func withRepo(data map[string]any, repo string) map[string]any {
	if repo != "" {
		data["repo"] = repo
	}
	return data
}

// entryRepo is the project an entry is about: "" for the primary one.
func entryRepo(e store.WorkEntry) string {
	repo, _ := e.Data["repo"].(string)
	return repo
}

// prRef names pull request n of a project in a message: "#n", and with several projects
// "#n (project)".
func prRef(w store.Work, repo string, n int) string {
	if len(w.ExtraRepos) == 0 {
		return fmt.Sprintf("#%d", n)
	}
	return fmt.Sprintf("#%d (%s)", n, orDefault(repo, w.Repo))
}

// prRefs names pull requests in a message: "#1", or "#1 (app) and #2 (mobile)".
func prRefs(w store.Work, ds []Deliverable) string {
	refs := make([]string, len(ds))
	for i, d := range ds {
		refs[i] = prRef(w, d.Repo, d.Number)
	}
	if len(refs) < 2 {
		return strings.Join(refs, "")
	}
	return strings.Join(refs[:len(refs)-1], ", ") + " and " + refs[len(refs)-1]
}

// PRRepos are the projects that get a pull request, as pieces name them: those with a merged piece.
// Work built by a single worker, or by pieces none of which was merged, has the primary one alone.
func (s *Service) PRRepos(w store.Work) []string {
	var out []string
	if w.IntegrationBranch != "" {
		for _, t := range s.IntegrationTips(w) {
			out = append(out, t.Repo)
		}
	}
	if len(out) == 0 {
		return []string{""}
	}
	return out
}

// PRDeliverables are the work item's pull requests, one per project, primary first as they opened.
func (s *Service) PRDeliverables(workID string) []Deliverable {
	var out []Deliverable
	for _, d := range s.Deliverables(workID) {
		if d.Kind == "pr" && d.Number > 0 {
			out = append(out, d)
		}
	}
	return out
}

// DeliverableIn is the pull request of a project ("" the primary one), once it was opened.
func (s *Service) DeliverableIn(workID, repo string) (Deliverable, bool) {
	for _, d := range s.PRDeliverables(workID) {
		if d.Repo == repo {
			return d, true
		}
	}
	return Deliverable{}, false
}

// missingPRs are the projects of repos whose pull request was not opened yet.
func (s *Service) missingPRs(workID string, repos []string) []string {
	opened := map[string]bool{}
	for _, d := range s.Deliverables(workID) {
		opened[d.Repo] = true
	}
	var out []string
	for _, r := range repos {
		if !opened[r] {
			out = append(out, r)
		}
	}
	return out
}

// recordedPRPhases are the newest phase recorded of each pull request, by project.
func (s *Service) recordedPRPhases(workID string) map[string]string {
	es, _ := s.Store.EntriesOfKind(workID, KindPRPhase)
	out := map[string]string{}
	for _, e := range es {
		out[entryRepo(e)], _ = e.Data["phase"].(string)
	}
	return out
}

// notePRPhase records the phase of a project's pull request when it changed. Work in one project
// records none: its phase is its pull request's.
func (s *Service) notePRPhase(w store.Work, repo, phase string, n int) error {
	if len(w.ExtraRepos) == 0 || s.recordedPRPhases(w.ID)[repo] == phase {
		return nil
	}
	_, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindPRPhase, FromRole: RoleSystem, Title: phase,
		Body: fmt.Sprintf("Pull request %s: %s.", prRef(w, repo, n), prPhaseNote(phase)), Data: withRepo(map[string]any{"phase": phase, "number": n}, repo)})
	return err
}

// prPhaseOf is the phase of the pull request d: the one its final state puts it in once it ended,
// else the newest recorded of its project's (recorded, by project), else pr_open.
func prPhaseOf(d Deliverable, recorded map[string]string) string {
	if p := endedPhase(d.State); p != "" {
		return p
	}
	return orDefault(recorded[d.Repo], PhasePROpen)
}

// commissionPhase is the work item's phase when the pull request of repo is in phase: the least
// advanced of its pull requests while any is open (see aggregatePRPhase).
func (s *Service) commissionPhase(w store.Work, repo, phase string) string {
	recorded := s.recordedPRPhases(w.ID)
	phases := []string{phase}
	for _, d := range s.PRDeliverables(w.ID) {
		if d.Repo == repo {
			continue
		}
		phases = append(phases, prPhaseOf(d, recorded))
	}
	return aggregatePRPhase(phases)
}

// prPhaseIn is the project named (empty for the primary one) as pieces name it, with the phase of
// its pull request: the work item's own phase in one project or outside the pull request phases.
func (s *Service) prPhaseIn(w store.Work, name string) (repo, phase string, err error) {
	if repo, err = PieceRepo(w, name); err != nil {
		return "", "", err
	}
	if len(w.ExtraRepos) == 0 || !PRPhase(w.Phase) {
		return repo, w.Phase, nil
	}
	d, ok := s.DeliverableIn(w.ID, repo)
	if !ok {
		return repo, "", conflict("project %s has no pull request", orDefault(repo, w.Repo))
	}
	return repo, prPhaseOf(d, s.recordedPRPhases(w.ID)), nil
}

// PRProject is the project, as pieces name it, whose pull request an owner's action names by name:
// that project, or for an empty name the primary project's pull request, else (the primary project
// got none) the first one opened.
func (s *Service) PRProject(w store.Work, name string) (string, error) {
	if name != "" {
		return PieceRepo(w, name)
	}
	return s.DefaultPRRepo(w.ID), nil
}

// DefaultPRRepo is the project, as pieces name it, of the pull request that stands for the work
// item where only one can: the primary project's, else (the primary project got none) the first
// one opened, else the primary project.
func (s *Service) DefaultPRRepo(workID string) string {
	if _, ok := s.DeliverableIn(workID, ""); ok {
		return ""
	}
	if ds := s.PRDeliverables(workID); len(ds) > 0 {
		return ds[0].Repo
	}
	return ""
}

// PRPhaseIn is the phase of the pull request of a project (named as the work item names it; ""
// the primary one): pr_open, draft_ready or in_review while it is open, merged or not_merged once it
// ended, and the work item's own phase outside the pull request phases.
func (s *Service) PRPhaseIn(w store.Work, project string) (string, error) {
	_, phase, err := s.prPhaseIn(w, project)
	return phase, err
}

// ProjectPR is a project of a work item with its pull request.
type ProjectPR struct {
	// Repo is the project's name; Base is its start point ("" the repository's default branch).
	Repo string `json:"repo"`
	Base string `json:"base,omitempty"`
	// IntegrationBranch is the branch its merged pieces accumulate on; absent while it has none (no
	// piece of the plan graph changes it).
	IntegrationBranch string `json:"integration_branch,omitempty"`
	// PR is its pull request as the ledger records it; absent until one is opened.
	PR *Deliverable `json:"pr,omitempty"`
}

// ProjectPRs are every project of the work item, primary first, each with its pull request; graph
// is its plan graph as GraphView shows it (nil without one), which says which projects have pieces.
func (s *Service) ProjectPRs(w store.Work, graph *GraphView) []ProjectPR {
	branched := map[string]bool{"": true}
	if graph != nil {
		for _, p := range graph.Pieces {
			branched[p.Repo] = true
		}
	}
	prs := map[string]Deliverable{}
	for _, d := range s.PRDeliverables(w.ID) {
		prs[d.Repo] = d
	}
	var out []ProjectPR
	for i, r := range w.Repos() {
		repo := ""
		if i > 0 {
			repo = r.Repo
		}
		p := ProjectPR{Repo: r.Repo, Base: r.Base}
		if w.IntegrationBranch != "" && branched[repo] {
			p.IntegrationBranch = w.IntegrationBranch
		}
		if d, ok := prs[repo]; ok {
			p.PR = &d
		}
		out = append(out, p)
	}
	return out
}

// prLinksKey is the idempotency key of linking the pull requests ds to each other: it changes when
// one is added.
func prLinksKey(workID string, ds []Deliverable) string {
	parts := make([]string, len(ds))
	for i, d := range ds {
		parts[i] = fmt.Sprintf("%s#%d", d.Repo, d.Number)
	}
	sort.Strings(parts)
	sum := sha256.Sum256([]byte(strings.Join(parts, "\n")))
	return "prlinks:" + workID + ":" + hex.EncodeToString(sum[:8])
}

// PRLinksText is the section of a pull request's body that lists the other pull requests of a
// change across projects, and the order to merge them in when pieces of one project depend on
// pieces of another. It is empty with fewer than two pull requests.
func PRLinksText(w store.Work, gx *ExecGraph, ds []Deliverable, repo string) string {
	if len(ds) < 2 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n## Pull requests of this change\n\nThis change spans several projects, with one pull request in each:\n\n")
	byRepo := map[string]Deliverable{}
	for _, d := range ds {
		byRepo[d.Repo] = d
		this := ""
		if d.Repo == repo {
			this = " (this one)"
		}
		fmt.Fprintf(&b, "- %s: #%d %s%s\n", orDefault(d.Repo, w.Repo), d.Number, d.URL, this)
	}
	b.WriteString("\n" + mergeOrderText(w, repoDependencies(gx), byRepo) + "\n")
	return b.String()
}

// repoDependencies are the pairs of projects where a piece of the first depends on a piece of the
// second, as pieces name them.
func repoDependencies(gx *ExecGraph) map[[2]string]bool {
	out := map[[2]string]bool{}
	if gx == nil {
		return out
	}
	repoOf := make(map[string]string, len(gx.Graph.Pieces))
	for _, p := range gx.Graph.Pieces {
		repoOf[p.ID] = p.Repo
	}
	for _, p := range gx.Graph.Pieces {
		for _, d := range p.DependsOn {
			if dep, ok := repoOf[d]; ok && dep != p.Repo {
				out[[2]string{p.Repo, dep}] = true
			}
		}
	}
	return out
}

// mergeOrderText says which pull request merges first for each pair of projects that depend on
// each other through their pieces, or that they merge in any order.
func mergeOrderText(w store.Work, deps map[[2]string]bool, prs map[string]Deliverable) string {
	var lines []string
	for pair := range deps {
		after, first := pair[0], pair[1]
		a, aok := prs[after]
		f, fok := prs[first]
		if !aok || !fok {
			continue
		}
		an, fn := orDefault(after, w.Repo), orDefault(first, w.Repo)
		if deps[[2]string{first, after}] {
			if after < first {
				lines = append(lines, fmt.Sprintf("Pieces of %s and %s build on each other: merge #%d and #%d together.", an, fn, a.Number, f.Number))
			}
			continue
		}
		lines = append(lines, fmt.Sprintf("Merge %s's #%d before %s's #%d: pieces of %s build on pieces of %s.", fn, f.Number, an, a.Number, an, fn))
	}
	if len(lines) == 0 {
		return "They do not depend on each other, so they can be merged in any order."
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}
