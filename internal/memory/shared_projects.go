package memory

import (
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

// SharedProject is the memory rule a synced GitHub repo's teammates shared for it: what a
// projects.toml entry would say of the repo, never a path and never another repo.
type SharedProject struct {
	// Key is the repo's project key, github.com/owner/repo.
	Key     string   `json:"key"`
	Name    string   `json:"name,omitempty"`
	Aliases []string `json:"aliases,omitempty"`
	// Excluded keeps the repo out of memory, as an exclude entry naming it would.
	Excluded bool `json:"excluded,omitempty"`
}

// SharedProjectsFile is where the shared rules are kept: projects.shared.json, next to
// projects.toml. Cloud sync writes it; nobody edits it by hand.
func SharedProjectsFile() string {
	return filepath.Join(filepath.Dir(ProjectsFile()), "projects.shared.json")
}

// WriteSharedProjects replaces the shared rules with list, through a temporary file renamed into
// place; an empty list removes the file. Projects resolved before are resolved again.
func WriteSharedProjects(list []SharedProject) error {
	path := SharedProjectsFile()
	defer ForgetResolvedProjects()
	if len(list) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	raw, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".projects.shared-*")
	if err != nil {
		return err
	}
	_, err = tmp.Write(raw)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}

// ForgetResolvedProjects drops the projects resolved so far (they are kept for 30 seconds), so the
// next lookups see a changed .memoryignore or projects.toml at once.
func ForgetResolvedProjects() {
	projectMu.Lock()
	defer projectMu.Unlock()
	projectCache = map[string]cachedRef{}
}

// SharedProjects are the shared rules kept now; none when the file is not there or unreadable.
func SharedProjects() []SharedProject { return readSharedProjects(SharedProjectsFile()) }

// readSharedProjects reads the shared rules; a file that is not there has none, and one that
// cannot be read is logged and counts as none.
func readSharedProjects(path string) []SharedProject {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	var list []SharedProject
	if err == nil {
		err = json.Unmarshal(raw, &list)
	}
	if err != nil {
		slog.Warn("memory: ignoring the shared project rules", "file", path, "err", err)
		return nil
	}
	return list
}

// withShared adds the shared rules to cfg, read from projects.toml. A rule is for its own repo
// only: it names the project and adds aliases that resolve to the repo's key, and it can exclude
// the repo itself. A repo projects.toml has an entry for keeps that entry and ignores the rule.
func withShared(cfg projectsConfig, shared []SharedProject) projectsConfig {
	for _, sp := range shared {
		key := strings.ToLower(strings.TrimSpace(sp.Key))
		if !looksLikeRemoteKey(key) || localEntry(cfg, key) {
			continue
		}
		cfg.Projects = append(cfg.Projects, projectMap{Key: key, Name: sp.Name, Repos: []string{key}, Aliases: sp.Aliases})
		if sp.Excluded {
			cfg.Exclude = append(cfg.Exclude, key)
		}
	}
	return cfg
}

// localEntry reports whether one of cfg's own entries is for the repo key.
func localEntry(cfg projectsConfig, key string) bool {
	for _, m := range cfg.Projects {
		if m.Key == key || m.matchesRepo(key, lastSegment(key)) {
			return true
		}
	}
	return false
}

// ProjectRule is what projects.toml says of the repo key (github.com/owner/repo) that can be shared
// with the repo's teammates: the name and aliases of its entry, and whether it is excluded. The
// entry's paths, its own key and every other repo stay out of it. False when projects.toml says
// nothing of the repo.
func ProjectRule(key string) (SharedProject, bool) {
	key = strings.ToLower(key)
	cfg := projectsConfig{}
	if b, err := os.ReadFile(ProjectsFile()); err == nil {
		cfg = parseProjects(string(b))
	}
	rule := SharedProject{Key: key, Aliases: []string{}, Excluded: excluded(cfg, key, lastSegment(key), "")}
	found := rule.Excluded
	for _, m := range cfg.Projects {
		if m.Key == key || m.matchesRepo(key, lastSegment(key)) {
			rule.Name, rule.Aliases, found = m.Name, append(rule.Aliases, m.Aliases...), true
			break
		}
	}
	return rule, found
}
