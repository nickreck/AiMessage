package config

import (
	"strings"
	"testing"
)

func goodSkill() Skill {
	s := Skill{ID: "db", Name: "Database", Projects: []string{"*"}, ReadOnly: true,
		MCPServers: map[string]MCPServer{"pg": {Command: "pg-mcp", Env: map[string]string{"PGPASSWORD": "keychain:pg-pass", "PGHOST": "db.local"}}},
		Env:        map[string]string{"DB_TOKEN": "env:DB_TOKEN"}}
	s.Normalize()
	return s
}

func TestSkillValidation(t *testing.T) {
	if err := ValidateSkills([]Skill{goodSkill()}); err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(*Skill){
		"bad id":              func(s *Skill) { s.ID = "Not A Slug" },
		"empty id":            func(s *Skill) { s.ID = "" },
		"no name":             func(s *Skill) { s.Name = " " },
		"empty project":       func(s *Skill) { s.Projects = []string{""} },
		"star mixed":          func(s *Skill) { s.Projects = []string{"*", "a"} },
		"literal secret":      func(s *Skill) { s.Env["DB_TOKEN"] = "hunter2" },
		"bad keychain ref":    func(s *Skill) { s.Env["DB_TOKEN"] = "keychain:has space" },
		"bad env ref":         func(s *Skill) { s.Env["DB_TOKEN"] = "env:1BAD" },
		"forbidden env name":  func(s *Skill) { s.Env["PATH"] = "env:X" },
		"guild env":           func(s *Skill) { s.Env["GUILD_HOME"] = "env:X" },
		"stdio without cmd":   func(s *Skill) { s.MCPServers["pg"] = MCPServer{} },
		"http without url":    func(s *Skill) { s.MCPServers["pg"] = MCPServer{Type: "http"} },
		"unknown type":        func(s *Skill) { s.MCPServers["pg"] = MCPServer{Type: "ws", URL: "x"} },
		"reserved server":     func(s *Skill) { s.MCPServers["guild-work"] = MCPServer{Command: "x"} },
		"bad server name":     func(s *Skill) { s.MCPServers["a b"] = MCPServer{Command: "x"} },
		"bad ref in server":   func(s *Skill) { s.MCPServers["pg"] = MCPServer{Command: "x", Env: map[string]string{"A": "env:"}} },
		"empty allow command": func(s *Skill) { s.AllowCommands = []string{" "} },
		"empty risk":          func(s *Skill) { s.Risk = []string{""} },
	}
	for name, mut := range cases {
		s := goodSkill()
		mut(&s)
		if err := ValidateSkills([]Skill{s}); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

func TestSkillLibraryUniqueness(t *testing.T) {
	a, b := goodSkill(), goodSkill()
	if err := ValidateSkills([]Skill{a, b}); err == nil || !strings.Contains(err.Error(), "twice") {
		t.Errorf("duplicate id: %v", err)
	}
	b.ID = "db2"
	if err := ValidateSkills([]Skill{a, b}); err == nil || !strings.Contains(err.Error(), "name") {
		t.Errorf("duplicate name: %v", err)
	}
	b.Name = "Other"
	if err := ValidateSkills([]Skill{a, b}); err == nil || !strings.Contains(err.Error(), "server name") {
		t.Errorf("duplicate server: %v", err)
	}
	b.MCPServers = map[string]MCPServer{"other": {Command: "x"}}
	if err := ValidateSkills([]Skill{a, b}); err != nil {
		t.Error(err)
	}
}

func TestConfigValidatesSkillsAndSetKey(t *testing.T) {
	c := Default()
	c.Skills = []Skill{goodSkill()}
	if err := Validate(&c); err != nil {
		t.Fatal(err)
	}
	c.Skills[0].Env["X"] = "plain-secret"
	if err := Validate(&c); err == nil {
		t.Error("a literal credential in settings must be refused")
	}
	d := Default()
	if err := SetKey(&d, "skills", `[{"id":"x","name":"X","projects":["*"],"env":{"A":"env:A"}}]`); err != nil {
		t.Fatal(err)
	}
	if len(d.Skills) != 1 {
		t.Fatalf("skills %v", d.Skills)
	}
}

func TestCheckSessionSkills(t *testing.T) {
	ro, rw := goodSkill(), goodSkill()
	rw.ID, rw.Name, rw.ReadOnly, rw.MCPServers, rw.Projects = "aws", "AWS", false, map[string]MCPServer{}, []string{"api"}
	c := Config{Skills: []Skill{ro, rw}}
	if err := c.CheckSessionSkills([]string{"db"}, "web", true); err != nil {
		t.Errorf("read-only skill in a read-only session: %v", err)
	}
	if err := c.CheckSessionSkills([]string{"aws"}, "api", true); err == nil || !strings.Contains(err.Error(), "not read-only") {
		t.Errorf("write skill in a read-only session must be refused: %v", err)
	}
	if err := c.CheckSessionSkills([]string{"aws"}, "api", false); err != nil {
		t.Error(err)
	}
	if err := c.CheckSessionSkills([]string{"aws"}, "web", false); err == nil {
		t.Error("project restriction ignored")
	}
	if err := c.CheckSessionSkills([]string{"nope"}, "web", false); err == nil {
		t.Error("unknown skill")
	}
	if err := c.CheckSessionSkills([]string{"db", "db"}, "web", false); err == nil {
		t.Error("duplicate skill")
	}
}

func TestWithSkillsAddsSharedSkillsAndTheOwnersWin(t *testing.T) {
	own := goodSkill()
	c := Config{Skills: []Skill{own}}
	theirs := goodSkill()
	theirs.Name = "Their database"
	other := goodSkill()
	other.ID, other.Name, other.Projects = "docs", "Docs", []string{"app"}
	got := c.WithSkills([]Skill{theirs, other})
	if len(got.Skills) != 2 || got.Skills[0].Name != "Database" || got.Skills[1].ID != "docs" {
		t.Fatalf("skills %+v", got.Skills)
	}
	if s, ok := got.Skill("docs"); !ok || !s.AllowedIn("app") || s.AllowedIn("site") {
		t.Fatalf("the shared skill %+v %v", s, ok)
	}
	if len(c.Skills) != 1 || c.Skills[0].Name != "Database" {
		t.Fatalf("the config itself changed: %+v", c.Skills)
	}
	// The copy has its own list: changing it leaves the config's alone.
	got.Skills[0].Name = "changed"
	if c.Skills[0].Name != "Database" {
		t.Fatal("the copy shares the config's list")
	}
	if none := (Config{}).WithSkills(nil); len(none.Skills) != 0 {
		t.Fatalf("%+v", none.Skills)
	}
}
