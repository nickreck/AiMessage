package store

import (
	"reflect"
	"testing"
)

func TestWorkReposListsThePrimaryFirst(t *testing.T) {
	w := Work{Repo: "guild", Base: "master", RubricsJSON: "{1}", RubricsHash: "h1",
		ExtraRepos: []WorkRepo{{Repo: "guild-mobile", Base: "main", RubricsJSON: "{2}", RubricsHash: "h2"}, {Repo: "guild-cloud"}}}
	want := []WorkRepo{
		{Repo: "guild", Base: "master", RubricsJSON: "{1}", RubricsHash: "h1"},
		{Repo: "guild-mobile", Base: "main", RubricsJSON: "{2}", RubricsHash: "h2"},
		{Repo: "guild-cloud"},
	}
	if got := w.Repos(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Repos() = %+v, want %+v", got, want)
	}
}

// A work item in one project has just its primary one, as before.
func TestWorkReposOfOneProject(t *testing.T) {
	w := Work{Repo: "guild", Base: "master"}
	if got := w.Repos(); !reflect.DeepEqual(got, []WorkRepo{{Repo: "guild", Base: "master"}}) {
		t.Fatalf("Repos() = %+v", got)
	}
}

func TestWorkRepoNamed(t *testing.T) {
	w := Work{Repo: "guild", Base: "master", ExtraRepos: []WorkRepo{{Repo: "guild-mobile", Base: "main"}}}
	cases := []struct {
		name string
		want WorkRepo
		ok   bool
	}{
		{"", WorkRepo{Repo: "guild", Base: "master"}, true},
		{"guild", WorkRepo{Repo: "guild", Base: "master"}, true},
		{"guild-mobile", WorkRepo{Repo: "guild-mobile", Base: "main"}, true},
		{"guild-cloud", WorkRepo{}, false},
	}
	for _, c := range cases {
		got, ok := w.RepoNamed(c.name)
		if got != c.want || ok != c.ok {
			t.Errorf("RepoNamed(%q) = %+v, %v; want %+v, %v", c.name, got, ok, c.want, c.ok)
		}
	}
}

// The rubrics recorded for each extra project survive the stored form, and none is the empty
// string.
func TestExtraReposStoredFormRoundTrips(t *testing.T) {
	repos := []WorkRepo{{Repo: "guild-mobile", Base: "main", RubricsJSON: `{"a":1}`, RubricsHash: "h"}, {Repo: "guild-cloud"}}
	raw, err := extraReposJSON(repos)
	if err != nil {
		t.Fatal(err)
	}
	got, err := parseExtraRepos(raw)
	if err != nil || !reflect.DeepEqual(got, repos) {
		t.Fatalf("parseExtraRepos(%s) = %+v, %v; want %+v", raw, got, err, repos)
	}
	if raw, err := extraReposJSON(nil); raw != "" || err != nil {
		t.Fatalf("extraReposJSON(nil) = %q, %v; want empty", raw, err)
	}
	if got, err := parseExtraRepos(""); got != nil || err != nil {
		t.Fatalf("parseExtraRepos(\"\") = %+v, %v; want none", got, err)
	}
	if _, err := parseExtraRepos("not json"); err == nil {
		t.Fatal("a damaged column must be an error")
	}
}

func TestPRRepo(t *testing.T) {
	cases := map[string]string{
		"https://github.com/NickReck/Guild/pull/5":       "nickreck/guild",
		"https://github.com/o/guild-mobile/pull/5/files": "o/guild-mobile",
		"http://ghe.example/team/app/pull/12":            "team/app",
		"github.com/o/r/pull/1":                          "o/r",
		"https://github.com/o/r/issues/1":                "",
		"https://github.com/pull/1":                      "",
		"u3":                                             "",
		"":                                               "",
	}
	for url, want := range cases {
		if got := PRRepo(url); got != want {
			t.Errorf("PRRepo(%q) = %q, want %q", url, got, want)
		}
	}
}
