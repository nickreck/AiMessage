package config

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

// Skill is one entry of the skill library: instructions (a Claude plugin folder), tools (MCP
// servers) and credentials (secret references, never values) that a session can be given.
type Skill struct {
	// ID is the slug that names the skill's folder ($GUILD_HOME/skills/<id>) and its keychain service.
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// Projects are the repo names the skill may be used in, or ["*"] for every project.
	Projects []string `json:"projects"`
	// ReadOnly marks a skill that cannot change anything outside the session; only those may be
	// given to the read-only planner and reviewer.
	ReadOnly bool `json:"read_only"`
	// Plugin is true when the skill has a plugin folder ($GUILD_HOME/skills/<id>/plugin).
	Plugin bool `json:"plugin"`
	// MCPServers are the tool servers the skill adds, in Claude's mcp-config server shape. Values
	// of a server's env and headers that look like a secret reference are resolved at launch.
	MCPServers map[string]MCPServer `json:"mcp_servers"`
	// Env maps environment variable names of the agent process to secret references.
	Env map[string]string `json:"env"`
	// AllowCommands are command prefixes the read-only guard may allow for this skill's scripts.
	AllowCommands []string `json:"allow_commands"`
	// Risk lists fact ids of the grading rubric. A work piece that uses the skill has those facts
	// set to yes by code ("uses skill <name>"), which raises its grade and so its builder's tier.
	// Settings validation checks the ids against the grading rubric in force.
	Risk      []string  `json:"risk"`
	CreatedAt time.Time `json:"created_at"`
}

// MCPServer is one server of a skill, as Claude's --mcp-config file spells it.
type MCPServer struct {
	Type    string            `json:"type,omitempty"`
	Command string            `json:"command,omitempty"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	URL     string            `json:"url,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
}

var (
	skillIDRe     = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$`)
	serverNameRe  = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	keychainRefRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)
	envRefRe      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
)

// reservedServers are MCP server names Guild uses itself.
var reservedServers = map[string]bool{"guild-work": true, "guild-memory": true}

// Secret reference prefixes.
const (
	RefKeychain = "keychain:"
	RefEnv      = "env:"
)

// IsRef reports whether v is written as a secret reference (well formed or not).
func IsRef(v string) bool { return strings.HasPrefix(v, RefKeychain) || strings.HasPrefix(v, RefEnv) }

// ValidSkillID reports whether id is a usable skill slug.
func ValidSkillID(id string) bool { return skillIDRe.MatchString(id) }

// ValidateRef checks a secret reference: keychain:<name> or env:<NAME>.
func ValidateRef(ref string) error {
	switch {
	case strings.HasPrefix(ref, RefKeychain):
		if !keychainRefRe.MatchString(strings.TrimPrefix(ref, RefKeychain)) {
			return fmt.Errorf("secret reference %q: the keychain name must be 1 to 64 letters, digits, dots, dashes or underscores", ref)
		}
	case strings.HasPrefix(ref, RefEnv):
		if !envRefRe.MatchString(strings.TrimPrefix(ref, RefEnv)) {
			return fmt.Errorf("secret reference %q: the environment variable name is not valid", ref)
		}
	default:
		return fmt.Errorf("a secret reference is keychain:NAME or env:NAME; secret values are never stored in settings")
	}
	return nil
}

// forbiddenEnv are variables a skill may not set on the agent: they would change where the agent
// runs code from or talks to Guild.
func forbiddenEnv(name string) bool {
	u := strings.ToUpper(name)
	return strings.HasPrefix(u, "GUILD_") || strings.HasPrefix(u, "LD_") || strings.HasPrefix(u, "DYLD_") ||
		u == "PATH" || u == "HOME" || u == "SHELL" || u == "NODE_OPTIONS"
}

// Normalize fills the defaults of a skill: all projects when none are named, empty lists not null.
func (s *Skill) Normalize() {
	if len(s.Projects) == 0 {
		s.Projects = []string{"*"}
	}
	if s.MCPServers == nil {
		s.MCPServers = map[string]MCPServer{}
	}
	if s.Env == nil {
		s.Env = map[string]string{}
	}
	if s.AllowCommands == nil {
		s.AllowCommands = []string{}
	}
	if s.Risk == nil {
		s.Risk = []string{}
	}
}

// AllowedIn reports whether the skill may be used in a project ("" is a session without one).
func (s Skill) AllowedIn(repo string) bool {
	for _, p := range s.Projects {
		if p == "*" || (repo != "" && p == repo) {
			return true
		}
	}
	return false
}

// SecretRefs lists the distinct secret references of the skill: its env and the references in its
// servers' env and headers.
func (s Skill) SecretRefs() []string {
	var out []string
	seen := map[string]bool{}
	add := func(v string) {
		if IsRef(v) && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	for _, k := range sortedKeys(s.Env) {
		add(s.Env[k])
	}
	for _, n := range sortedKeys(s.MCPServers) {
		srv := s.MCPServers[n]
		for _, k := range sortedKeys(srv.Env) {
			add(srv.Env[k])
		}
		for _, k := range sortedKeys(srv.Headers) {
			add(srv.Headers[k])
		}
	}
	return out
}

// Validate checks one skill on its own.
func (s Skill) Validate() error {
	if !skillIDRe.MatchString(s.ID) {
		return fmt.Errorf("skill id %q must be a slug of lowercase letters, digits and dashes (1 to 40 characters)", s.ID)
	}
	if strings.TrimSpace(s.Name) == "" {
		return fmt.Errorf("skill %s: a name is required", s.ID)
	}
	if len(s.Projects) == 0 {
		return fmt.Errorf("skill %s: projects must be [\"*\"] or repo names", s.ID)
	}
	for _, p := range s.Projects {
		if strings.TrimSpace(p) == "" {
			return fmt.Errorf("skill %s: projects must not contain an empty name", s.ID)
		}
		if p == "*" && len(s.Projects) > 1 {
			return fmt.Errorf("skill %s: projects \"*\" must stand alone", s.ID)
		}
	}
	for name, srv := range s.MCPServers {
		if !serverNameRe.MatchString(name) {
			return fmt.Errorf("skill %s: server name %q must be letters, digits, dashes and underscores", s.ID, name)
		}
		if reservedServers[name] {
			return fmt.Errorf("skill %s: server name %q is reserved", s.ID, name)
		}
		switch srv.Type {
		case "", "stdio":
			if strings.TrimSpace(srv.Command) == "" || srv.URL != "" || len(srv.Headers) > 0 {
				return fmt.Errorf("skill %s: server %s is a stdio server: it needs a command and no url or headers", s.ID, name)
			}
		case "http", "sse":
			if strings.TrimSpace(srv.URL) == "" || srv.Command != "" || len(srv.Args) > 0 || len(srv.Env) > 0 {
				return fmt.Errorf("skill %s: server %s is a %s server: it needs a url and no command, args or env", s.ID, name, srv.Type)
			}
		default:
			return fmt.Errorf("skill %s: server %s: unknown type %q (use stdio, http or sse)", s.ID, name, srv.Type)
		}
		for k, v := range srv.Env {
			if k == "" || strings.ContainsAny(k, "=\x00") {
				return fmt.Errorf("skill %s: server %s: env name %q is not valid", s.ID, name, k)
			}
			if IsRef(v) {
				if err := ValidateRef(v); err != nil {
					return fmt.Errorf("skill %s: server %s env %s: %w", s.ID, name, k, err)
				}
			}
		}
		for k, v := range srv.Headers {
			if k == "" {
				return fmt.Errorf("skill %s: server %s: empty header name", s.ID, name)
			}
			if IsRef(v) {
				if err := ValidateRef(v); err != nil {
					return fmt.Errorf("skill %s: server %s header %s: %w", s.ID, name, k, err)
				}
			}
		}
	}
	for k, v := range s.Env {
		if !envRefRe.MatchString(k) || forbiddenEnv(k) {
			return fmt.Errorf("skill %s: env name %q is not allowed", s.ID, k)
		}
		if err := ValidateRef(v); err != nil {
			return fmt.Errorf("skill %s: env %s: %w", s.ID, k, err)
		}
	}
	for _, c := range s.AllowCommands {
		if strings.TrimSpace(c) == "" {
			return fmt.Errorf("skill %s: allow_commands must not contain an empty command", s.ID)
		}
	}
	for _, r := range s.Risk {
		if strings.TrimSpace(r) == "" {
			return fmt.Errorf("skill %s: risk must not contain an empty entry", s.ID)
		}
	}
	return nil
}

// ValidateSkills checks the whole library: each skill, and that ids, names (ignoring case) and
// MCP server names are unique across it.
func ValidateSkills(list []Skill) error {
	ids, names, servers := map[string]bool{}, map[string]bool{}, map[string]string{}
	for _, s := range list {
		if err := s.Validate(); err != nil {
			return err
		}
		if ids[s.ID] {
			return fmt.Errorf("skill id %q is used twice", s.ID)
		}
		ids[s.ID] = true
		n := strings.ToLower(strings.TrimSpace(s.Name))
		if names[n] {
			return fmt.Errorf("skill name %q is used twice", s.Name)
		}
		names[n] = true
		for _, name := range sortedKeys(s.MCPServers) {
			if other, ok := servers[name]; ok {
				return fmt.Errorf("server name %q is used by skills %s and %s", name, other, s.ID)
			}
			servers[name] = s.ID
		}
	}
	return nil
}

// Skill returns the library entry with id.
func (c Config) Skill(id string) (Skill, bool) {
	for _, s := range c.Skills {
		if s.ID == id {
			return s, true
		}
	}
	return Skill{}, false
}

// WithSkills is the config with extra skills (a synced repo's shared skills) after its own. A skill
// whose id the library already has is left out: the owner's own always wins. The config itself is
// left as it was.
func (c Config) WithSkills(extra []Skill) Config {
	c.Skills = slices.Clone(c.Skills)
	for _, s := range extra {
		if _, ok := c.Skill(s.ID); !ok {
			c.Skills = append(c.Skills, s)
		}
	}
	return c
}

// CheckSessionSkills reports why a session in repo (readOnly for the planner, the reviewer and
// read-only sessions) may not be given the skills ids, or nil. A skill that is not read-only is
// refused for a read-only session, never dropped.
func (c Config) CheckSessionSkills(ids []string, repo string, readOnly bool) error {
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			return fmt.Errorf("skill %q is listed twice", id)
		}
		seen[id] = true
		s, ok := c.Skill(id)
		if !ok {
			return fmt.Errorf("unknown skill %q", id)
		}
		if readOnly && !s.ReadOnly {
			return fmt.Errorf("skill %q is not read-only, so a read-only session (planner, reviewer, read-only chat) cannot have it", id)
		}
		if !s.AllowedIn(repo) {
			return fmt.Errorf("skill %q is not allowed in project %q", id, repo)
		}
	}
	return nil
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
