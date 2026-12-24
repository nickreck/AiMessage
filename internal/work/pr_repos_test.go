package work

import (
	"errors"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
)

// The commission's phase is the least advanced of its open pull requests; once every one ended, it
// is merged only when all merged.
func TestAggregatePRPhase(t *testing.T) {
	for _, c := range []struct {
		phases []string
		want   string
	}{
		{[]string{PhasePROpen}, PhasePROpen},
		{[]string{PhaseInReview}, PhaseInReview},
		{[]string{PhaseDraftReady, PhasePROpen}, PhasePROpen},
		{[]string{PhaseInReview, PhaseDraftReady}, PhaseDraftReady},
		{[]string{PhaseInReview, PhaseInReview}, PhaseInReview},
		{[]string{PhaseMerged, PhaseInReview}, PhaseInReview},
		{[]string{PhaseNotMerged, PhaseDraftReady}, PhaseDraftReady},
		{[]string{PhaseMerged}, PhaseMerged},
		{[]string{PhaseMerged, PhaseMerged}, PhaseMerged},
		{[]string{PhaseMerged, PhaseNotMerged}, PhaseNotMerged},
		{[]string{PhaseNotMerged}, PhaseNotMerged},
	} {
		if got := aggregatePRPhase(c.phases); got != c.want {
			t.Errorf("%v: %s, want %s", c.phases, got, c.want)
		}
	}
}

func TestPieceRepo(t *testing.T) {
	w := store.Work{Repo: "app", ExtraRepos: []store.WorkRepo{{Repo: "mobile"}}}
	for name, want := range map[string]string{"": "", "app": "", "mobile": "mobile"} {
		if got, err := PieceRepo(w, name); err != nil || got != want {
			t.Errorf("%q: %q %v, want %q", name, got, err, want)
		}
	}
	if _, err := PieceRepo(w, "elsewhere"); !errors.Is(err, ErrBadRequest) || !strings.Contains(err.Error(), "app, mobile") {
		t.Fatalf("an unknown project is refused with the projects named: %v", err)
	}
}

// One project's pull request is named as before projects; with several, by project.
func TestPRRefs(t *testing.T) {
	one := store.Work{Repo: "app"}
	if got := prRefs(one, []Deliverable{{Number: 3}}); got != "#3" {
		t.Fatalf("%q", got)
	}
	two := store.Work{Repo: "app", ExtraRepos: []store.WorkRepo{{Repo: "mobile"}, {Repo: "cloud"}}}
	got := prRefs(two, []Deliverable{{Number: 3}, {Repo: "mobile", Number: 3}, {Repo: "cloud", Number: 1}})
	if got != "#3 (app), #3 (mobile) and #1 (cloud)" {
		t.Fatalf("%q", got)
	}
}

// The links section lists every pull request and marks the reader's own, and says which merges
// first when a piece of one project depends on a piece of another.
func TestPRLinksText(t *testing.T) {
	w := store.Work{Repo: "app", ExtraRepos: []store.WorkRepo{{Repo: "mobile"}, {Repo: "cloud"}}}
	graph := func(pieces ...factory.Piece) *ExecGraph { return &ExecGraph{Graph: factory.Graph{Pieces: pieces}} }
	prs := []Deliverable{{Number: 1, URL: "u1"}, {Repo: "mobile", Number: 2, URL: "u2"}}
	if got := PRLinksText(w, graph(), prs[:1], ""); got != "" {
		t.Fatalf("one pull request links nothing: %q", got)
	}
	for _, c := range []struct {
		name   string
		pieces []factory.Piece
		want   string
	}{
		{"independent", []factory.Piece{{ID: "a"}, {ID: "m", Repo: "mobile"}}, "They do not depend on each other, so they can be merged in any order."},
		{"mobile on app", []factory.Piece{{ID: "a"}, {ID: "m", Repo: "mobile", DependsOn: []string{"a"}}}, "Merge app's #1 before mobile's #2: pieces of mobile build on pieces of app."},
		{"app on mobile", []factory.Piece{{ID: "a", DependsOn: []string{"m"}}, {ID: "m", Repo: "mobile"}}, "Merge mobile's #2 before app's #1: pieces of app build on pieces of mobile."},
		{"each other", []factory.Piece{{ID: "a", DependsOn: []string{"m2"}}, {ID: "m", Repo: "mobile", DependsOn: []string{"a"}}, {ID: "m2", Repo: "mobile"}},
			"Pieces of app and mobile build on each other: merge #1 and #2 together."},
		{"a project with no pull request", []factory.Piece{{ID: "a", DependsOn: []string{"c"}}, {ID: "m", Repo: "mobile"}, {ID: "c", Repo: "cloud"}},
			"They do not depend on each other, so they can be merged in any order."},
	} {
		got := PRLinksText(w, graph(c.pieces...), prs, "mobile")
		if !strings.Contains(got, "- app: #1 u1\n- mobile: #2 u2 (this one)\n") || !strings.HasSuffix(got, "\n"+c.want+"\n") || strings.Count(got, "\n") != 9 {
			t.Errorf("%s:\n%s", c.name, got)
		}
	}
}

// The primary project's pull request keeps the keys and entry data it had before projects.
func TestRepoKeysKeepThePrimaryProjects(t *testing.T) {
	if repoKey("deliverable:pr:w1", "") != "deliverable:pr:w1" || repoKey("deliverable:pr:w1", "mobile") != "deliverable:pr:w1:mobile" {
		t.Fatal("keys")
	}
	if d := withRepo(map[string]any{"number": 1}, ""); len(d) != 1 {
		t.Fatalf("no repo for the primary project: %v", d)
	}
	e := store.WorkEntry{Data: withRepo(map[string]any{}, "mobile")}
	if entryRepo(e) != "mobile" || entryRepo(store.WorkEntry{}) != "" {
		t.Fatal("entryRepo")
	}
}

func TestPRPhaseOf(t *testing.T) {
	recorded := map[string]string{"mobile": PhaseInReview}
	for _, c := range []struct {
		d    Deliverable
		want string
	}{
		{Deliverable{Repo: "mobile", State: "MERGED"}, PhaseMerged},
		{Deliverable{Repo: "mobile", State: "CLOSED"}, PhaseNotMerged},
		{Deliverable{Repo: "mobile", State: "OPEN"}, PhaseInReview},
		{Deliverable{State: "OPEN"}, PhasePROpen},
	} {
		if got := prPhaseOf(c.d, recorded); got != c.want {
			t.Errorf("prPhaseOf(%+v) = %s, want %s", c.d, got, c.want)
		}
	}
}
