package cloudsync

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/memory"
	"github.com/nickreck/guild/internal/rubrics"
	"github.com/nickreck/guild/internal/skills"
	"github.com/nickreck/guild/internal/store"
)

// Kinds of a shared item.
const (
	ItemRubric     = "rubric"
	ItemSkill      = "skill"
	ItemMemoryRule = "memory_rule"
)

// States of a shared item on this Mac.
const (
	// StateReady: it is used.
	StateReady = "ready"
	// StateNeedsSecret: it is used, but a session given it cannot start until the owner sets the
	// secrets it names.
	StateNeedsSecret = "needs_secret"
	// StateNeedsApproval: it runs code on this Mac or connects to something, and the owner has not
	// approved this content.
	StateNeedsApproval = "needs_approval"
	// StateLocalWins: the owner has one of their own of the same name, which is used instead.
	StateLocalWins = "local_wins"
	// StateInvalid: it is not a valid item; Reason says why.
	StateInvalid = "invalid"
)

// SharedItem is one item of a synced repo's shared settings, and what this Mac makes of it.
type SharedItem struct {
	// Repo is the repo's name in the settings; Slug the GitHub repo it syncs as.
	Repo string `json:"repo"`
	Slug string `json:"slug"`
	Kind string `json:"kind"`
	// Use and File name a rubric; ID a skill. Name is what to call it.
	Use  string `json:"use,omitempty"`
	File string `json:"file,omitempty"`
	ID   string `json:"id,omitempty"`
	Name string `json:"name"`
	// Content is what it is, for the owner to read before approving it: the rubric's text, the
	// skill's JSON or the memory rule's.
	Content string `json:"content"`
	SHA256  string `json:"sha256"`
	// NeedsApproval marks what is used only once the owner approves its exact content: a Python
	// rubric, and a skill that connects to anything (needsApproval).
	NeedsApproval bool   `json:"needs_approval"`
	Approved      bool   `json:"approved"`
	State         string `json:"state"`
	Reason        string `json:"reason,omitempty"`
	// Login is the GitHub account that last changed the repo's shared settings.
	Login string `json:"login"`
}

// usable reports whether this Mac uses the item.
func (it SharedItem) usable() bool { return it.State == StateReady || it.State == StateNeedsSecret }

// Shared is what this Mac takes of a synced repo's shared settings.
type Shared struct {
	// Slug is the repo's; empty when it does not sync.
	Slug string
	// Rubrics and Skills are the items it uses: valid, not given way to the owner's own, and
	// approved when they run code. Each skill is allowed in the repo only.
	Rubrics []rubrics.Shared
	Skills  []config.Skill
	// Items is every item shared, with its state.
	Items []SharedItem
}

// SharedFor is what this Mac takes of the shared settings of the repo (its name or folder in the
// settings) while it syncs: nothing for a repo that does not. This is the one place a shared item
// is checked: approval of what runs code or connects anywhere, the owner's own winning, and
// validity. With secrets set,
// each skill's secret references are looked up too; nothing is looked up without it.
func SharedFor(st *store.Store, cfg config.Config, repo string, secrets *skills.Resolver) (Shared, error) {
	r, ok := syncedRepo(cfg, repo)
	if !ok {
		return Shared{}, nil
	}
	body, rec, err := mirroredSettings(st, r.Slug)
	if err != nil {
		return Shared{}, err
	}
	approved, err := st.CloudApprovedSet()
	if err != nil {
		return Shared{}, err
	}
	out := Shared{Slug: r.Slug}
	seen := map[string]bool{}
	// add lists an item: a problem that keeps it from use comes first, then approval of what runs
	// code, then the secrets it still needs. It reports whether the item is used.
	add := func(it SharedItem, state, reason string, missing []string) bool {
		it.Repo, it.Slug, it.Login, it.Approved = r.Name, r.Slug, rec.Login, approved[it.SHA256]
		key := it.Kind + "\x00" + strings.ToLower(it.Use+"/"+it.File+it.ID)
		switch {
		case seen[key]:
			state, reason = StateInvalid, "it is shared twice; the first is used"
		case state != "":
		case it.NeedsApproval && !it.Approved:
			state, reason = StateNeedsApproval, "it runs code on this Mac or connects to a service: approve this version to use it"
		case len(missing) > 0:
			state, reason = StateNeedsSecret, "needs your secret: "+strings.Join(missing, ", ")
		default:
			state = StateReady
		}
		seen[key] = true
		it.State, it.Reason = state, reason
		out.Items = append(out.Items, it)
		return it.usable()
	}
	for _, sr := range body.Rubrics {
		sh, err := rubrics.NewShared(sr.Use, sr.File, sr.Content)
		it := SharedItem{Kind: ItemRubric, Use: sr.Use, File: sr.File, Name: cmp.Or(sh.Name, sr.File), Content: sr.Content,
			SHA256: contentSHA(sr.Content), NeedsApproval: err == nil && sh.Kind == rubrics.Python}
		state, reason := rubricProblem(sr, sh, err)
		if add(it, state, reason, nil) {
			out.Rubrics = append(out.Rubrics, sh)
		}
	}
	for _, ss := range body.Skills {
		sk := ss.Skill
		sk.Projects, sk.Plugin = []string{r.Name}, false
		raw, _ := json.MarshalIndent(ss.Skill, "", "  ") // it was just decoded from JSON: it always encodes
		it := SharedItem{Kind: ItemSkill, ID: sk.ID, Name: sk.Name, Content: string(raw), SHA256: skillSHA(ss.Skill),
			NeedsApproval: needsApproval(sk)}
		state, reason := skillProblem(cfg, out.Skills, ss, sk)
		if add(it, state, reason, missingSecrets(r.Slug, sk, secrets)) {
			out.Skills = append(out.Skills, sk)
		}
	}
	if mr := body.MemoryRules; mr != nil {
		raw, _ := json.MarshalIndent(mr, "", "  ") // strings and lists of them: it always encodes
		it := SharedItem{Kind: ItemMemoryRule, Name: r.Slug, Content: string(raw), SHA256: contentSHA(string(raw))}
		state, reason := "", ""
		if _, ok := memory.ProjectRule(memoryProject(r)); ok {
			state, reason = StateLocalWins, "your projects.toml has a rule for this repo"
		}
		add(it, state, reason, nil)
	}
	return out, nil
}

// syncedRepo is the repo of the settings named or kept at repo, when it syncs.
func syncedRepo(cfg config.Config, repo string) (Repo, bool) {
	for _, r := range cfg.Repos {
		if (r.Name == repo || r.Path == repo) && repo != "" && cfg.CloudSyncs(r.Name) {
			slug, err := RepoSlug(r.Path)
			return Repo{Name: r.Name, Path: r.Path, Slug: slug}, err == nil
		}
	}
	return Repo{}, false
}

// rubricProblem is what keeps a shared rubric from use, if anything but approval does.
func rubricProblem(sr SharedRubric, sh rubrics.Shared, err error) (string, string) {
	switch {
	case err != nil:
		return StateInvalid, err.Error()
	case sr.Kind != rubricKind(sh.Kind):
		return StateInvalid, fmt.Sprintf("it is shared as %q, but its file is %q", sr.Kind, rubricKind(sh.Kind))
	case sr.SHA256 != contentSHA(sr.Content):
		return StateInvalid, "its sha256 is not its content's"
	}
	if local, err := rubrics.HasLocal(sr.Use, sr.File); err != nil {
		return StateInvalid, err.Error()
	} else if local {
		return StateLocalWins, "you have a rubric of this name"
	}
	return "", ""
}

// skillProblem is what keeps a shared skill (sk, as this Mac takes it) from use, if anything but
// approval does: it must be valid, read nothing of the environment (env:), not have the id of one
// of the owner's skills, and share no name or server name with theirs or with a shared skill used
// before it.
func skillProblem(cfg config.Config, used []config.Skill, ss SharedSkill, sk config.Skill) (string, string) {
	if ss.SHA256 != skillSHA(ss.Skill) {
		return StateInvalid, "its sha256 is not its content's"
	}
	if err := sk.Validate(); err != nil {
		return StateInvalid, err.Error()
	}
	if ref, ok := envRef(sk); ok {
		return StateInvalid, "shared skills can't read your environment; use a secret instead (" + ref + ")"
	}
	if _, ok := cfg.Skill(sk.ID); ok {
		return StateLocalWins, "you have a skill with this id"
	}
	if err := config.ValidateSkills(append(slices.Concat(cfg.Skills, used), sk)); err != nil {
		return StateInvalid, err.Error()
	}
	return "", ""
}

// missingSecrets are the secret references of a skill shared through the repo slug that have no
// value in its own namespace (skills.SharedSecrets); none are looked up without secrets.
func missingSecrets(slug string, sk config.Skill, secrets *skills.Resolver) []string {
	if secrets == nil {
		return nil
	}
	own := skills.SharedResolver(secrets.Store, secrets.Getenv, slug, sk.ID)
	var missing []string
	for _, ref := range sk.SecretRefs() {
		if !own.IsSet(sk.ID, ref) {
			missing = append(missing, ref)
		}
	}
	return missing
}

// needsApproval reports whether a skill does more than give instructions, so it is used only once
// its exact content is approved: it has an MCP server of any kind (a stdio server starts a command
// on this Mac; an http or sse one sends the skill's secrets to its URL), allow_commands (the
// read-only guard lets them run) or env (set on the agent's process).
func needsApproval(s config.Skill) bool {
	return len(s.MCPServers) > 0 || len(s.AllowCommands) > 0 || len(s.Env) > 0
}

// envRef is the first env: reference of a skill: in its env, or in a server's url, env or headers.
func envRef(s config.Skill) (string, bool) {
	isEnv := func(v string) bool { return strings.HasPrefix(strings.TrimSpace(v), config.RefEnv) }
	for _, k := range slices.Sorted(maps.Keys(s.Env)) {
		if isEnv(s.Env[k]) {
			return s.Env[k], true
		}
	}
	for _, name := range slices.Sorted(maps.Keys(s.MCPServers)) {
		srv := s.MCPServers[name]
		vals := []string{srv.URL}
		for _, m := range []map[string]string{srv.Env, srv.Headers} {
			for _, k := range slices.Sorted(maps.Keys(m)) {
				vals = append(vals, m[k])
			}
		}
		for _, v := range vals {
			if isEnv(v) {
				return v, true
			}
		}
	}
	return "", false
}
