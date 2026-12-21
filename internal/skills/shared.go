package skills

import (
	"slices"
)

// SharedSkillKey is the name a skill shared through a synced repo keeps its secrets under in a
// Store, in place of its id: apart from the owner's own skill of that id (a skill id has no space
// or slash) and from the same skill shared through another repo. A teammate who shares a skill
// with the id of one of the owner's never gets the owner's secrets.
func SharedSkillKey(slug, id string) string { return "shared " + slug + " " + id }

// SharedResolver resolves the secrets of sessions whose skills ids are shared through the repo slug:
// their keychain: references from their own namespace (SharedSecrets), never from the owner's, and
// their env: references not at all. Every other skill resolves as with Resolver{Store: base}.
func SharedResolver(base Store, getenv func(string) string, slug string, ids ...string) Resolver {
	return Resolver{Store: SharedSecrets(base, slug, ids...), Getenv: getenv, shared: ids}
}

// SharedSecrets is base with the secrets of the skills ids, shared through the repo slug, kept
// under their SharedSkillKey; every other skill's secrets are base's as they are.
func SharedSecrets(base Store, slug string, ids ...string) Store {
	return sharedSecrets{base: base, slug: slug, ids: ids}
}

type sharedSecrets struct {
	base Store
	slug string
	ids  []string
}

func (s sharedSecrets) key(skill string) string {
	if slices.Contains(s.ids, skill) {
		return SharedSkillKey(s.slug, skill)
	}
	return skill
}

func (s sharedSecrets) Get(skill, name string) (string, error) { return s.base.Get(s.key(skill), name) }

func (s sharedSecrets) Set(skill, name, value string) error {
	return s.base.Set(s.key(skill), name, value)
}

func (s sharedSecrets) Delete(skill, name string) error { return s.base.Delete(s.key(skill), name) }
