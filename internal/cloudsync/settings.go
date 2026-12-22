package cloudsync

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"maps"
	"strings"

	"github.com/nickreck/guild/internal/cloud/wire"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/memory"
	"github.com/nickreck/guild/internal/rubrics"
	"github.com/nickreck/guild/internal/store"
)

// SettingsID is the record id of a repo's one repo_settings record.
const SettingsID = "settings"

// SettingsBody is the body of a repo's repo_settings record: the rubrics, skills and memory rule
// its teammates shared. Any machine of the repo writes it (Share), the latest write winning, and
// every machine uses what it may of it, its owner's own settings always winning.
type SettingsBody struct {
	Rubrics []SharedRubric `json:"rubrics"`
	Skills  []SharedSkill  `json:"skills"`
	// MemoryRules is null when no memory rule is shared.
	MemoryRules *MemoryRules `json:"memory_rules"`
}

// SharedRubric is a rubric file of one of the uses (rubrics.Uses), with the sha256 of its content.
type SharedRubric struct {
	Use     string `json:"use"`
	File    string `json:"file"`
	Kind    string `json:"kind"`
	Content string `json:"content"`
	SHA256  string `json:"sha256"`
}

// Kinds of a shared rubric.
const (
	RubricMarkdown = "md"
	RubricPython   = "py"
)

// SharedSkill is a skill of the library, with the sha256 of the skill's JSON (skillSHA). It holds
// secret references only, never a secret, and no projects or plugin: it is for its repo, and its
// plugin folder stays on the Mac it came from.
type SharedSkill struct {
	SHA256 string `json:"sha256"`
	config.Skill
}

// MemoryRules is the memory rule of the repo: what projects.toml says of it, never a path.
// Exclude lists the repo itself when its memory is kept out.
type MemoryRules struct {
	Name    string   `json:"name"`
	Aliases []string `json:"aliases"`
	Exclude []string `json:"exclude"`
}

func contentSHA(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

// skillSHA is the sha256 of a skill's JSON as shared.
func skillSHA(s config.Skill) string {
	raw, _ := json.Marshal(s) // plain strings, lists and maps: it always encodes
	return contentSHA(string(raw))
}

// rubricKind is the shared kind of a rubric file's kind.
func rubricKind(k rubrics.Kind) string {
	if k == rubrics.Python {
		return RubricPython
	}
	return RubricMarkdown
}

// mirroredSettings is the repo's shared settings as the mirror holds them, and who wrote them
// last; an empty body when there are none.
func mirroredSettings(st *store.Store, slug string) (SettingsBody, store.CloudRecord, error) {
	var body SettingsBody
	rec, ok, err := st.GetCloudRecord(slug, wire.KindRepoSettings, SettingsID)
	if err != nil || !ok || rec.Deleted {
		return body, rec, err
	}
	if err := json.Unmarshal(rec.Body, &body); err != nil {
		slog.Warn("cloud repo settings are unreadable; none are used", "repo", slug, "err", err)
		return SettingsBody{}, rec, nil
	}
	return body, rec, nil
}

// excludesRepo reports whether an exclude list names the repo key (github.com/owner/repo): by any
// form of its remote, its key or its name. Every other entry is ignored: a repo's rule never
// reaches another repo.
func excludesRepo(exclude []string, key string) bool {
	name := key[strings.LastIndex(key, "/")+1:]
	for _, e := range exclude {
		e = strings.TrimSpace(e)
		if memory.NormalizeRemote(e) == key || strings.EqualFold(e, key) || strings.EqualFold(e, name) {
			return true
		}
	}
	return false
}

// sharedProject is the memory rule of the repo as projects.shared.json keeps it.
func sharedProject(r Repo, mr MemoryRules) memory.SharedProject {
	key := memoryProject(r)
	return memory.SharedProject{Key: key, Name: mr.Name, Aliases: mr.Aliases, Excluded: excludesRepo(mr.Exclude, key)}
}

// applyMemoryRules keeps projects.shared.json to the memory rules shared for the synced repos;
// the file is written only when they changed.
func (a *Agent) applyMemoryRules(repos []Repo) error {
	var list []memory.SharedProject
	for _, r := range repos {
		body, _, err := mirroredSettings(a.o.Store, r.Slug)
		if err != nil {
			return err
		}
		if body.MemoryRules != nil {
			list = append(list, sharedProject(r, *body.MemoryRules))
		}
	}
	want, _ := json.Marshal(list) // compared as written: an empty list of aliases is left out
	if kept, _ := json.Marshal(memory.SharedProjects()); string(kept) == string(want) {
		return nil
	}
	return memory.WriteSharedProjects(list)
}

// shareableSkill is a skill as it is shared: secret references only (a value written into a
// server's env or headers stays home), and neither its projects nor its plugin.
func shareableSkill(s config.Skill) config.Skill {
	s.Projects, s.Plugin = []string{}, false
	s.Env = refsOnly(s.Env)
	servers := make(map[string]config.MCPServer, len(s.MCPServers))
	for name, srv := range s.MCPServers {
		srv.Env, srv.Headers = refsOnly(srv.Env), refsOnly(srv.Headers)
		servers[name] = srv
	}
	s.MCPServers = servers
	return s
}

// refsOnly is m with only its secret references; nil stays nil.
func refsOnly(m map[string]string) map[string]string {
	if m == nil {
		return nil
	}
	out := maps.Clone(m)
	maps.DeleteFunc(out, func(_, v string) bool { return !config.IsRef(v) })
	return out
}
