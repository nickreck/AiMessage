package skills

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/nickreck/aimessage/internal/config"
)

// Resolved is what a session's skills add to its launch. It holds secret values (in MCPServers and
// Env), so it is only ever written to the session's 0600 mcp-config file and the agent's environment.
type Resolved struct {
	// PluginDirs are the --plugin-dir folders.
	PluginDirs []string
	// MCPServers are the servers for the session's mcp-config file, secrets resolved.
	MCPServers map[string]map[string]any
	// Env is KEY=VALUE for the agent process.
	Env []string
	// AllowTools are the permission rules for the skills' MCP tools (mcp__<server>__*).
	AllowTools []string
	// AllowCommands are the guard's extra command prefixes for a read-only session.
	AllowCommands []string
}

// Resolve checks ids against the library for a session in repo (readOnly: planner, reviewer or
// read-only session) and resolves their secrets. Any skill that cannot be given, or whose secret is
// not set, is an error: the session does not start without it.
func Resolve(cfg config.Config, ids []string, repo string, readOnly bool, r Resolver) (Resolved, error) {
	out := Resolved{MCPServers: map[string]map[string]any{}}
	if len(ids) == 0 {
		return out, nil
	}
	if err := cfg.CheckSessionSkills(ids, repo, readOnly); err != nil {
		return out, err
	}
	env := map[string]string{}
	for _, id := range ids {
		s, _ := cfg.Skill(id)
		if s.Plugin {
			if !HasPlugin(id) {
				return out, fmt.Errorf("skill %s: its plugin folder %s is missing; import it again", id, PluginDir(id))
			}
			out.PluginDirs = append(out.PluginDirs, PluginDir(id))
		}
		for _, name := range sortedNames(s.MCPServers) {
			srv, err := resolveServer(r, id, s.MCPServers[name])
			if err != nil {
				return Resolved{}, fmt.Errorf("skill %s, server %s: %w", id, name, err)
			}
			out.MCPServers[name] = srv
			out.AllowTools = append(out.AllowTools, "mcp__"+name+"__*")
		}
		for _, k := range sortedNames(s.Env) {
			v, err := r.Resolve(id, s.Env[k])
			if err != nil {
				return Resolved{}, err
			}
			if prev, dup := env[k]; dup && prev != v {
				return Resolved{}, fmt.Errorf("skill %s: environment variable %s is set by two skills with different values", id, k)
			}
			env[k] = v
		}
		if readOnly {
			for _, c := range s.AllowCommands {
				if c = strings.TrimSpace(c); c != "" {
					out.AllowCommands = append(out.AllowCommands, c)
				}
			}
		}
	}
	for _, k := range sortedNames(env) {
		out.Env = append(out.Env, k+"="+env[k])
	}
	return out, nil
}

func resolveServer(r Resolver, skill string, s config.MCPServer) (map[string]any, error) {
	m := map[string]any{}
	if s.Type != "" {
		m["type"] = s.Type
	}
	if s.Command != "" {
		m["command"] = s.Command
	}
	if len(s.Args) > 0 {
		m["args"] = s.Args
	}
	if s.URL != "" {
		m["url"] = s.URL
	}
	sub := func(in map[string]string) (map[string]string, error) {
		out := make(map[string]string, len(in))
		for k, v := range in {
			if config.IsRef(v) {
				val, err := r.Resolve(skill, v)
				if err != nil {
					return nil, err
				}
				v = val
			}
			out[k] = v
		}
		return out, nil
	}
	if len(s.Env) > 0 {
		e, err := sub(s.Env)
		if err != nil {
			return nil, err
		}
		m["env"] = e
	}
	if len(s.Headers) > 0 {
		h, err := sub(s.Headers)
		if err != nil {
			return nil, err
		}
		m["headers"] = h
	}
	return m, nil
}

// MergeMCPConfig writes the one mcp-config file of a session at path (mode 0600): the servers the
// file at existing already has (the work server; "" for none) plus the skills' servers. It
// returns path, or existing unchanged when there is nothing to add.
func MergeMCPConfig(existing, path string, servers map[string]map[string]any) (string, error) {
	if len(servers) == 0 {
		return existing, nil
	}
	doc := map[string]any{}
	all := map[string]any{}
	if existing != "" {
		raw, err := os.ReadFile(existing)
		if err != nil {
			return "", err
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			return "", fmt.Errorf("reading %s: %w", existing, err)
		}
		if m, ok := doc["mcpServers"].(map[string]any); ok {
			all = m
		}
	}
	for name, s := range servers {
		if _, taken := all[name]; taken {
			return "", fmt.Errorf("MCP server name %q is already used by this session", name)
		}
		all[name] = s
	}
	doc["mcpServers"] = all
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	// The file may hold secrets: create it 0600 (WriteFile keeps an older file's mode, so remove first).
	_ = os.Remove(path)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		return "", err
	}
	return path, nil
}

func sortedNames[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
