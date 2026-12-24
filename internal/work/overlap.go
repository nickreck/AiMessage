package work

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
)

// KindOverlap is a system notice to the master that other live work in the same repo overlaps its
// work item: data.overlap is the Overlap.
const KindOverlap = "overlap"

// Kinds of Activity.
const (
	ActivityCommission = "commission"
	ActivityErrand     = "errand"
)

// Overlap bases: which side of self meets which side of the other activity (self first).
const (
	BasisScopeScope     = "scope_scope"
	BasisScopeChanged   = "scope_changed"
	BasisChangedScope   = "changed_scope"
	BasisChangedChanged = "changed_changed"
)

// MaxOverlapPaths is how many overlapping paths an Overlap lists; Truncated counts the rest.
const MaxOverlapPaths = 50

// Activity is one live piece of work in a repo, as overlap detection sees it.
type Activity struct {
	Kind        string   `json:"kind"` // ActivityCommission or ActivityErrand
	ID          string   `json:"id"`   // work id or session id
	Title       string   `json:"title"`
	Objective   string   `json:"objective,omitempty"`    // commission objective or errand prompt, truncated
	Phase       string   `json:"phase,omitempty"`        // commission phase or session status
	PlanExcerpt string   `json:"plan_excerpt,omitempty"` // current plan, truncated
	Scopes      []string `json:"scopes,omitempty"`       // declared piece scopes
	Changed     []string `json:"changed,omitempty"`      // repo-relative files changed vs base, committed or not
	Branches    []string `json:"branches,omitempty"`
}

// Overlap is where another activity meets this work item.
type Overlap struct {
	Kind  string `json:"kind"` // of the other activity
	ID    string `json:"id"`
	Title string `json:"title"`
	// Basis lists the sides that meet, from BasisScopeScope, BasisScopeChanged, BasisChangedScope
	// and BasisChangedChanged (self first), in that order.
	Basis []string `json:"basis"`
	// Paths are the overlapping entries, deduplicated and sorted, at most MaxOverlapPaths;
	// Truncated is how many more there were.
	Paths     []string `json:"paths"`
	Truncated int      `json:"truncated,omitempty"`
}

// cleanPaths trims, drops empty entries, deduplicates and sorts.
func cleanPaths(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, p := range in {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// moreSpecific is the narrower of two overlapping scope entries: one without wildcards over one
// with, otherwise the longer (a deeper prefix), otherwise the first.
func moreSpecific(a, b string) string {
	wa, wb := strings.ContainsAny(a, "*?["), strings.ContainsAny(b, "*?[")
	switch {
	case wa != wb:
		if wa {
			return b
		}
		return a
	case len(b) > len(a):
		return b
	}
	return a
}

// FindOverlaps compares self's declared scopes and changed files with every other activity's and
// returns where they meet, sorted by Kind and ID. Activities with self's ID are skipped. It is pure.
func FindOverlaps(self Activity, others []Activity) []Overlap {
	selfScopes, selfChanged := cleanPaths(self.Scopes), cleanPaths(self.Changed)
	out := []Overlap{}
	for _, o := range others {
		if o.ID == self.ID {
			continue
		}
		oScopes, oChanged := cleanPaths(o.Scopes), cleanPaths(o.Changed)
		paths := map[string]bool{}
		var basis []string
		// Each pair is (self side, other side, basis, whether a side is a changed file: 0 none, 1 self, 2 other).
		pairs := []struct {
			a, b  []string
			basis string
			file  int
		}{
			{selfScopes, oScopes, BasisScopeScope, 0},
			{selfScopes, oChanged, BasisScopeChanged, 2},
			{selfChanged, oScopes, BasisChangedScope, 1},
			{selfChanged, oChanged, BasisChangedChanged, 1},
		}
		for _, p := range pairs {
			hit := false
			for _, x := range p.a {
				for _, y := range p.b {
					if !factory.ScopesOverlap(x, y) {
						continue
					}
					hit = true
					switch p.file {
					case 1:
						paths[x] = true
					case 2:
						paths[y] = true
					default:
						paths[moreSpecific(x, y)] = true
					}
				}
			}
			if hit {
				basis = append(basis, p.basis)
			}
		}
		if len(basis) == 0 {
			continue
		}
		list := make([]string, 0, len(paths))
		for p := range paths {
			list = append(list, p)
		}
		sort.Strings(list)
		ov := Overlap{Kind: o.Kind, ID: o.ID, Title: o.Title, Basis: basis, Paths: list}
		if len(list) > MaxOverlapPaths {
			ov.Paths, ov.Truncated = list[:MaxOverlapPaths], len(list)-MaxOverlapPaths
		}
		out = append(out, ov)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// DeclaredScopes is the union of the scopes of the pieces of the work item's newest graph that
// change the project repo ("" for its main one), except pieces that were skipped: deduplicated and
// sorted, empty without a graph. It takes no lock.
func (s *Service) DeclaredScopes(w store.Work, repo string) []string {
	g, ok, err := s.Store.LatestGraph(w.ID, 0)
	if err != nil || !ok {
		return []string{}
	}
	var graph factory.Graph
	if err := json.Unmarshal([]byte(g.GraphJSON), &graph); err != nil {
		return []string{}
	}
	skipped := map[string]bool{}
	if rows, err := s.Store.Pieces(w.ID, g.Version); err == nil {
		for _, r := range rows {
			if r.Status == store.PieceStatusSkipped {
				skipped[r.ID] = true
			}
		}
	}
	var all []string
	for _, p := range graph.Pieces {
		if !skipped[p.ID] && p.Repo == repo {
			all = append(all, p.Scope...)
		}
	}
	return cleanPaths(all)
}

// ProjectActivity is the activity of a work item in one of its projects, and the other live work
// in that project. Repo names the project in the paths AcrossProjects gives.
type ProjectActivity struct {
	Repo   string
	Self   Activity
	Others []Activity
}

// AcrossProjects is the activity of a work item and of the other live work, compared over every
// project of the item, of which there is at least one. With one project it is that project's,
// unchanged. With several, each path is named "<repo>:/<path>", so that the same path in two
// projects never overlaps, and an item met in several projects is one activity: its paths in
// each, joined in project order.
func AcrossProjects(projects []ProjectActivity) (Activity, []Activity) {
	if len(projects) == 1 {
		return projects[0].Self, projects[0].Others
	}
	self := inProject(projects[0].Self, projects[0].Repo)
	others := []Activity{}
	at := map[string]int{}
	for i, p := range projects {
		if i > 0 {
			self = joinActivity(self, inProject(p.Self, p.Repo))
		}
		for _, o := range p.Others {
			key := o.Kind + " " + o.ID
			j, seen := at[key]
			if !seen {
				at[key] = len(others)
				others = append(others, inProject(o, p.Repo))
				continue
			}
			others[j] = joinActivity(others[j], inProject(o, p.Repo))
		}
	}
	return self, others
}

// inProject is a copy of a with its scopes and changed files named as paths of the project repo.
func inProject(a Activity, repo string) Activity {
	a.Scopes, a.Changed = projectPaths(repo, a.Scopes), projectPaths(repo, a.Changed)
	return a
}

func projectPaths(repo string, paths []string) []string {
	if paths == nil {
		return nil
	}
	out := make([]string, len(paths))
	for i, p := range paths {
		if p = strings.Trim(strings.TrimSpace(p), "/"); p == "" || p == "." {
			p = "**" // the whole project
		}
		out[i] = repo + ":/" + p
	}
	return out
}

// joinActivity is a with b's scopes, changed files and branches added; a's other fields stay.
func joinActivity(a, b Activity) Activity {
	a.Scopes = append(a.Scopes, b.Scopes...)
	a.Changed = append(a.Changed, b.Changed...)
	a.Branches = cleanPaths(slices.Concat(a.Branches, b.Branches))
	return a
}

// errNoActivity is the error of related_work when the daemon supplies no activity.
var errNoActivity = errors.New("related work is not available")

// relatedWork is the manager's related_work tool: this item's activity, the other live work in its
// repo, where they overlap, and the work linked to this item. A failure to list the links is told in
// linked_error and keeps the rest. It runs under this item's lock and never takes another's.
func (s *Service) relatedWork(workID string) (any, error) {
	if s.Activity == nil {
		return nil, errNoActivity
	}
	w, err := s.Store.GetWork(workID)
	if err != nil {
		return nil, err
	}
	self, others, err := s.Activity(w)
	if err != nil {
		return nil, fmt.Errorf("related work could not be gathered: %w", err)
	}
	if others == nil {
		others = []Activity{}
	}
	out := map[string]any{"self": self, "others": others, "overlaps": FindOverlaps(self, others), "linked": []LinkedWork{}}
	if s.Links == nil {
		return out, nil
	}
	linked, err := s.Links(w)
	if err != nil {
		out["linked_error"] = err.Error()
		return out, nil
	}
	if linked != nil {
		out["linked"] = linked
	}
	return out, nil
}

// ScanOverlaps finds where other live work in the repo overlaps the open work item and tells its
// master: one overlap entry per overlap, appended once for the same set of paths and again when
// the set changes. It returns the current overlaps; a closed item gives none. The activity is
// gathered outside any lock; only this item's lock is taken, never another's.
func (s *Service) ScanOverlaps(workID string) ([]Overlap, error) {
	return s.ScanOverlapsWith(workID, s.Activity)
}

// ScanOverlapsWith is ScanOverlaps gathering the activity with gather instead of Activity, so a
// pass over every open item can hand each scan activities it gathered once. Nil gathers none.
func (s *Service) ScanOverlapsWith(workID string, gather func(store.Work) (Activity, []Activity, error)) ([]Overlap, error) {
	w, err := s.open(workID)
	if errors.Is(err, ErrClosed) {
		return []Overlap{}, nil
	}
	if err != nil {
		return nil, err
	}
	if gather == nil {
		return []Overlap{}, nil
	}
	self, others, err := gather(w)
	if err != nil {
		return nil, err
	}
	overlaps := FindOverlaps(self, others)
	if len(overlaps) == 0 {
		return overlaps, nil
	}
	defer s.lock(workID)()
	if w, err = s.open(workID); errors.Is(err, ErrClosed) {
		return []Overlap{}, nil
	} else if err != nil {
		return nil, err
	}
	created := false
	for _, ov := range overlaps {
		_, c, err := s.appendEntry(w, store.WorkEntry{Kind: KindOverlap, FromRole: RoleSystem, ToRole: RoleManager,
			Title:   "Overlapping work: " + ov.Title,
			Body:    overlapBody(ov),
			Data:    map[string]any{"overlap": ov},
			IdemKey: overlapKey(workID, ov)})
		if err != nil {
			return nil, err
		}
		created = created || c
	}
	if created {
		s.changed(workID)
		s.wake(workID)
	}
	return overlaps, nil
}

// overlapKey identifies an overlap by the other activity and the set of paths, so the same overlap
// is announced once and a changed one again.
func overlapKey(workID string, ov Overlap) string {
	text := strings.Join(ov.Paths, "\n")
	if ov.Truncated > 0 {
		text += fmt.Sprintf("\n+%d", ov.Truncated)
	}
	sum := sha256.Sum256([]byte(text))
	return "overlap:" + workID + ":" + ov.Kind + ":" + ov.ID + ":" + hex.EncodeToString(sum[:])[:12]
}

var basisText = map[string]string{
	BasisScopeScope:     "your declared scopes meet its declared scopes",
	BasisScopeChanged:   "files it changed are in your declared scopes",
	BasisChangedScope:   "files your work changed are in its declared scopes",
	BasisChangedChanged: "both changed the same files",
}

// overlapBody is the notice to the master: what overlaps and what to do about it.
func overlapBody(ov Overlap) string {
	var b strings.Builder
	kind := ov.Kind
	if kind == "" {
		kind = "work"
	}
	fmt.Fprintf(&b, "Overlapping work appeared in this repo: the %s %q (id %s).", kind, ov.Title, ov.ID)
	if len(ov.Basis) > 0 {
		why := make([]string, 0, len(ov.Basis))
		for _, x := range ov.Basis {
			if t, ok := basisText[x]; ok {
				why = append(why, t)
			} else {
				why = append(why, x)
			}
		}
		b.WriteString(" Where: " + strings.Join(why, "; ") + ".")
	}
	if len(ov.Paths) > 0 {
		b.WriteString("\nPaths:\n- " + strings.Join(ov.Paths, "\n- "))
		if ov.Truncated > 0 {
			fmt.Fprintf(&b, "\n- and %d more", ov.Truncated)
		}
	}
	b.WriteString("\n\nCall related_work for the details (what that work is for, its plan, scopes and changed files). If it matters, post a risk checkpoint, adapt your plan (update_plan), a review or your instructions, or ask the owner. If it does not matter, carry on.")
	return b.String()
}
