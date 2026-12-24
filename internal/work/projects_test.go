package work

import (
	"reflect"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/store"
)

func twoProjectWork() store.Work {
	return store.Work{ID: "w1", Title: "Sync", Repo: "guild", Base: "master", Objective: "Change the wire format.", Autonomy: 5,
		ExtraRepos: []store.WorkRepo{{Repo: "guild-mobile", Base: "main"}, {Repo: "guild-cloud"}}}
}

// The master of work in several projects is told about every project and how pieces, branches
// and pull requests divide between them, right after the read-only section.
func TestManagerPromptNamesEveryProject(t *testing.T) {
	prompt := ManagerPromptFor(twoProjectWork(), Resolve(5), nil, "")
	for _, want := range []string{"# Several projects", "- guild (main): start point master", "- guild-mobile: start point main",
		"- guild-cloud: start point the default branch", "in its repo field", "git -C <that project's folder> show <integration branch>:<file>",
		"contracts between the projects", "refresh_workspace takes repo"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the prompt lacks %q", want)
		}
	}
	readOnly, projects, investigate := strings.Index(prompt, "# Read-only, and why"), strings.Index(prompt, "# Several projects"), strings.Index(prompt, "# Investigate before you ask")
	if !(readOnly < projects && projects < investigate) {
		t.Errorf("the projects section is at %d, want between read-only (%d) and investigate (%d)", projects, readOnly, investigate)
	}
}

// A master of work in one project gets the prompt it always had: no projects section, and its
// sections in the order they were.
func TestManagerPromptOfOneProjectIsUnchanged(t *testing.T) {
	w := twoProjectWork()
	w.ExtraRepos = nil
	prompt := ManagerPromptFor(w, Resolve(5), nil, "")
	if strings.Contains(prompt, "Several projects") || strings.Contains(prompt, "repo field") {
		t.Fatal("a one-project prompt talks about several projects")
	}
	secs := strings.Split(prompt, "\n\n# ")
	if !strings.HasPrefix(secs[1], "Read-only, and why") || !strings.HasPrefix(secs[2], "Investigate before you ask") || !strings.HasPrefix(secs[3], "Who the owner is") {
		t.Fatalf("the sections moved: %q, %q, %q", firstLine(secs[1]), firstLine(secs[2]), firstLine(secs[3]))
	}
	if projectsSection(w) != "" {
		t.Fatal("projectsSection is not empty for one project")
	}
}

func firstLine(s string) string { return strings.SplitN(s, "\n", 2)[0] }

// The kickoff lists every project with its start point; a one-project kickoff does not.
func TestKickoffNamesEveryProject(t *testing.T) {
	w := twoProjectWork()
	kick := KickoffMessage(w, Resolve(5), nil, w.Base)
	for _, want := range []string{"Repository: guild. Start point: master", "This work changes several projects", "- guild-mobile: start point main", "- guild-cloud: start point the default branch"} {
		if !strings.Contains(kick, want) {
			t.Errorf("the kickoff lacks %q:\n%s", want, kick)
		}
	}
	w.ExtraRepos = nil
	if kick := KickoffMessage(w, Resolve(5), nil, w.Base); strings.Contains(kick, "several projects") || strings.Contains(kick, "guild-mobile") {
		t.Fatalf("a one-project kickoff names projects:\n%s", kick)
	}
}

func TestProjectIndex(t *testing.T) {
	w := twoProjectWork()
	for repo, want := range map[string]int{"": 0, "guild": 0, "guild-mobile": 1, "guild-cloud": 2} {
		if got, err := ProjectIndex(w, repo); err != nil || got != want {
			t.Errorf("ProjectIndex(%q) = %d, %v; want %d", repo, got, err, want)
		}
	}
	_, err := ProjectIndex(w, "elsewhere")
	if err == nil || !strings.Contains(err.Error(), `repo "elsewhere" is not a project of this work: it changes guild, guild-mobile, guild-cloud`) {
		t.Fatalf("an unknown repo: %v", err)
	}
}

// With one project, AcrossProjects is that project's activity as it is.
func TestAcrossProjectsOfOneProjectIsUnchanged(t *testing.T) {
	self := Activity{Kind: ActivityCommission, ID: "w1", Scopes: []string{"pkg/**"}, Changed: []string{"pkg/a.go"}}
	others := []Activity{{Kind: ActivityErrand, ID: "s1", Changed: []string{"pkg/a.go"}}}
	gotSelf, gotOthers := AcrossProjects([]ProjectActivity{{Repo: "guild", Self: self, Others: others}})
	if !reflect.DeepEqual(gotSelf, self) || !reflect.DeepEqual(gotOthers, others) {
		t.Fatalf("got %+v, %+v; want them unchanged", gotSelf, gotOthers)
	}
}

// Across several projects the same path overlaps only within one project, an item met in two
// projects is one activity, and a whole-project scope still covers its project.
func TestAcrossProjectsComparesEachProjectApart(t *testing.T) {
	self, others := AcrossProjects([]ProjectActivity{
		{Repo: "guild", Self: Activity{Kind: ActivityCommission, ID: "w1", Title: "Me", Scopes: []string{"cloudapi/**"}},
			Others: []Activity{{Kind: ActivityCommission, ID: "w2", Title: "Both", Changed: []string{"docs/x.md"}}}},
		{Repo: "guild-mobile", Self: Activity{Kind: ActivityCommission, ID: "w1", Title: "Me", Scopes: []string{"."}, Branches: []string{"agent/w1"}},
			Others: []Activity{
				{Kind: ActivityCommission, ID: "w2", Title: "Both", Changed: []string{"App/Sync.swift"}, Branches: []string{"agent/w2"}},
				{Kind: ActivityErrand, ID: "e1", Title: "Mobile errand", Changed: []string{"cloudapi/wire.go"}},
			}},
	})
	if want := []string{"guild:/cloudapi/**", "guild-mobile:/**"}; !reflect.DeepEqual(self.Scopes, want) || self.ID != "w1" || self.Title != "Me" {
		t.Fatalf("self = %+v, want scopes %v", self, want)
	}
	if len(others) != 2 || others[0].ID != "w2" || others[1].ID != "e1" {
		t.Fatalf("others = %+v, want w2 once, then e1", others)
	}
	if want := []string{"guild:/docs/x.md", "guild-mobile:/App/Sync.swift"}; !reflect.DeepEqual(others[0].Changed, want) || !reflect.DeepEqual(others[0].Branches, []string{"agent/w2"}) {
		t.Fatalf("w2 = %+v, want changed %v", others[0], want)
	}
	ovs := FindOverlaps(self, others)
	if len(ovs) != 2 {
		t.Fatalf("overlaps = %+v, want w2 and e1, both in guild-mobile", ovs)
	}
	for _, ov := range ovs {
		for _, p := range ov.Paths {
			if !strings.HasPrefix(p, "guild-mobile:/") {
				t.Errorf("%s overlaps at %q, want only paths in guild-mobile (cloudapi/wire.go in guild-mobile is not guild's cloudapi/**)", ov.ID, p)
			}
		}
	}
}
