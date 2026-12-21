package config

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSetKey(t *testing.T) {
	c := Default()
	if err := SetKey(&c, "model", `"opus"`); err != nil {
		t.Fatal(err)
	}
	if c.Model != "opus" {
		t.Fatalf("model %q", c.Model)
	}
	if err := SetKey(&c, "tools", "claude, grok"); err != nil {
		t.Fatal(err)
	}
	if len(c.Tools) != 2 {
		t.Fatalf("tools %#v", c.Tools)
	}
	if err := SetKey(&c, "tool", `"nope"`); err == nil {
		t.Fatal("expected validation error")
	}
	if _, err := GetKey(c, "missing"); err == nil {
		t.Fatal("expected missing key")
	}
}

func TestSetKeyDeletesMapEntries(t *testing.T) {
	c := Default()
	for _, kv := range [][2]string{{"monthly_budget.claude", "50"}, {"monthly_budget.grok", "20"}, {"monthly_token_budget.claude", "1000"}} {
		if err := SetKey(&c, kv[0], kv[1]); err != nil {
			t.Fatal(err)
		}
	}
	if c.MonthlyBudget["claude"] != 50 || c.MonthlyTokenBudget["claude"] != 1000 {
		t.Fatalf("%+v %+v", c.MonthlyBudget, c.MonthlyTokenBudget)
	}
	for _, v := range []string{"", "null"} {
		c2 := c
		c2.MonthlyBudget = map[string]float64{"claude": 50, "grok": 20}
		if err := SetKey(&c2, "monthly_budget.claude", v); err != nil {
			t.Fatal(err)
		}
		if _, ok := c2.MonthlyBudget["claude"]; ok || c2.MonthlyBudget["grok"] != 20 {
			t.Fatalf("value %q did not clear claude: %+v", v, c2.MonthlyBudget)
		}
	}
	if err := SetKey(&c, "monthly_token_budget.claude", ""); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.MonthlyTokenBudget["claude"]; ok {
		t.Fatalf("%+v", c.MonthlyTokenBudget)
	}
}

func TestMergeBuiltinSchemes(t *testing.T) {
	names := func(l []Scheme) []string {
		var out []string
		for _, s := range l {
			out = append(out, s.Name)
		}
		return out
	}
	builtin := BuiltinSchemes()
	want := names(builtin)

	t.Run("old list gains new built-ins", func(t *testing.T) {
		got := MergeBuiltinSchemes(builtin[:3])
		if strings.Join(names(got), ",") != strings.Join(want, ",") {
			t.Fatalf("%v", names(got))
		}
	})
	t.Run("outdated built-in is replaced", func(t *testing.T) {
		old := []Scheme{{Name: "night", Builtin: true, Background: "#000000"}}
		got := MergeBuiltinSchemes(old)
		for _, s := range got {
			if s.Name == "night" && s.Background != "#16181D" {
				t.Fatalf("night not refreshed: %+v", s)
			}
		}
	})
	t.Run("custom kept after built-ins", func(t *testing.T) {
		got := MergeBuiltinSchemes([]Scheme{{Name: "zed"}, {Name: "alpha"}})
		n := names(got)
		if len(n) != len(want)+2 || n[len(n)-2] != "zed" || n[len(n)-1] != "alpha" {
			t.Fatalf("%v", n)
		}
	})
	t.Run("custom with built-in name kept not duplicated", func(t *testing.T) {
		got := MergeBuiltinSchemes([]Scheme{{Name: "nordic", Background: "#123456"}})
		count := 0
		for _, s := range got {
			if s.Name == "nordic" {
				count++
				if s.Builtin || s.Background != "#123456" {
					t.Fatalf("%+v", s)
				}
			}
		}
		if count != 1 || len(got) != len(want) {
			t.Fatalf("%v", names(got))
		}
	})
}

func TestRepoTitleValidation(t *testing.T) {
	if got, err := CleanRepoTitle("  Shop front  "); err != nil || got != "Shop front" {
		t.Fatalf("%q %v", got, err)
	}
	if got, err := CleanRepoTitle("   "); err != nil || got != "" {
		t.Fatalf("blank clears: %q %v", got, err)
	}
	if _, err := CleanRepoTitle(strings.Repeat("é", 60)); err != nil {
		t.Fatalf("60 characters is allowed: %v", err)
	}
	if _, err := CleanRepoTitle(strings.Repeat("é", 61)); err == nil {
		t.Fatal("61 characters must fail")
	}
	c := Default()
	c.Repos = []Repo{{Name: "a", Path: "/a", Title: " Alpha "}}
	if err := Validate(&c); err != nil || c.Repos[0].Title != "Alpha" {
		t.Fatalf("%v %+v", err, c.Repos)
	}
	c.Repos[0].Title = strings.Repeat("x", 61)
	if err := Validate(&c); err == nil {
		t.Fatal("long title must fail validation")
	}
}

func TestRepoTitleRoundTrip(t *testing.T) {
	b, err := json.Marshal(Repo{Name: "a", Path: "/a", Title: "Alpha"})
	if err != nil || !strings.Contains(string(b), `"title":"Alpha"`) {
		t.Fatalf("%s %v", b, err)
	}
	var back Repo
	if err := json.Unmarshal(b, &back); err != nil || back.Title != "Alpha" {
		t.Fatalf("%+v %v", back, err)
	}
	b, _ = json.Marshal(Repo{Name: "a", Path: "/a"})
	if strings.Contains(string(b), "title") {
		t.Fatalf("empty title is omitted: %s", b)
	}
}

// A config saved while remote access existed still loads, validates and saves: its remote_ keys
// are dropped, and SetKey no longer knows them.
func TestStoredRemoteAccessKeysAreIgnored(t *testing.T) {
	stored := `{"model":"opus","remote_enabled":true,"remote_port":7787,"remote_github_logins":["octocat"]}`
	c := Default()
	if err := json.Unmarshal([]byte(stored), &c); err != nil {
		t.Fatal(err)
	}
	if c.Model != "opus" {
		t.Fatalf("model %q, want opus", c.Model)
	}
	if err := Validate(&c); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "remote_") {
		t.Fatalf("saved config still has remote keys: %s", raw)
	}
	if err := SetKey(&c, "remote_enabled", "true"); err == nil {
		t.Fatal("remote_enabled is still a setting")
	}
}
