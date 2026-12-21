package cloudsync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/nickreck/guild/internal/cloud/wire"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/memory"
	"github.com/nickreck/guild/internal/rubrics"
	"github.com/nickreck/guild/internal/store"
)

// ShareRequest is POST /v1/cloud/share: one of the owner's rubrics, skills or the repo's memory
// rule, put in (or with Remove, taken out of) a synced repo's shared settings.
type ShareRequest struct {
	// Repo is the synced repo, "owner/repo".
	Repo string `json:"repo"`
	// Kind is rubric, skill or memory_rule.
	Kind string `json:"kind"`
	// Use and File name a rubric file; ID a skill. The memory rule is projects.toml's for the repo.
	Use  string `json:"use,omitempty"`
	File string `json:"file,omitempty"`
	ID   string `json:"id,omitempty"`
	// Remove takes the item out of the shared settings instead.
	Remove bool `json:"remove,omitempty"`
}

// ErrNothingToShare: the owner has no rubric, skill or memory rule of that name to share.
var ErrNothingToShare = errors.New("there is nothing of that name to share")

// ErrCannotShare: a share request that names no kind of item, or the wrong things for its kind.
var ErrCannotShare = errors.New("share a rubric (use and file), a skill (id) or the memory rule")

// shareTries is how many times a share is merged into shared settings that keep changing under it.
const shareTries = 3

// Share puts one of the owner's items in the repo's shared settings, replacing the one of the same
// name, or takes it out. It is merged into the settings as the mirror has them; when a teammate
// wrote later settings first, it is merged into theirs and written again. It returns the settings
// the cloud keeps.
func (a *Agent) Share(ctx context.Context, req ShareRequest) (SettingsBody, error) {
	c, err := a.syncedClient(req.Repo)
	if err != nil {
		return SettingsBody{}, err
	}
	cfg, err := a.o.Store.LoadConfig()
	if err != nil {
		return SettingsBody{}, err
	}
	slug, _ := wire.ParseSlug(req.Repo) // syncedClient checked it
	repos := a.syncedRepos(cfg)
	i := slices.IndexFunc(repos, func(r Repo) bool { return r.Slug == slug })
	if i < 0 { // turned off since syncedClient looked
		return SettingsBody{}, fmt.Errorf("%w (%s)", ErrNotSynced, slug)
	}
	r := repos[i]
	change, err := shareChange(cfg, r, req)
	if err != nil {
		return SettingsBody{}, err
	}
	machine, err := a.machineID()
	if err != nil {
		return SettingsBody{}, err
	}
	for range shareTries {
		body, rec, err := mirroredSettings(a.o.Store, slug)
		if err != nil {
			return SettingsBody{}, err
		}
		change(&body)
		raw, err := a.settingsJSON(r, body)
		if err != nil {
			return SettingsBody{}, err
		}
		version := max(a.o.Now().UnixNano(), rec.Version+1)
		got, err := c.putRecord(ctx, slug, wire.KindRepoSettings, SettingsID, wire.RecordPut{MachineID: machine, Version: version, Body: raw})
		if err != nil {
			return SettingsBody{}, err
		}
		if err := a.o.Store.PutCloudRecord(store.CloudRecord{Repo: slug, Record: got}); err != nil {
			return SettingsBody{}, err
		}
		if got.Version == version {
			var kept SettingsBody
			return kept, json.Unmarshal(got.Body, &kept)
		}
	}
	return SettingsBody{}, errors.New("the repo's shared settings kept changing while they were shared; try again")
}

// shareChange is the change a share request makes to shared settings, made of the owner's item
// as it is now.
func shareChange(cfg config.Config, r Repo, req ShareRequest) (func(*SettingsBody), error) {
	switch req.Kind {
	case ItemRubric:
		if req.Use == "" || req.File == "" {
			return nil, ErrCannotShare
		}
		same := func(sr SharedRubric) bool { return sr.Use == req.Use && strings.EqualFold(sr.File, req.File) }
		if req.Remove {
			return func(b *SettingsBody) { b.Rubrics = slices.DeleteFunc(b.Rubrics, same) }, nil
		}
		files, err := rubrics.List(req.Use)
		if err != nil {
			return nil, err
		}
		i := slices.IndexFunc(files, func(f rubrics.File) bool { return f.File == req.File })
		if i < 0 {
			return nil, fmt.Errorf("%w: no rubric %s in %s", ErrNothingToShare, req.File, req.Use)
		}
		f := files[i]
		sr := SharedRubric{Use: req.Use, File: f.File, Kind: rubricKind(f.Kind), Content: f.Content}
		return func(b *SettingsBody) { b.Rubrics = append(slices.DeleteFunc(b.Rubrics, same), sr) }, nil
	case ItemSkill:
		if req.ID == "" {
			return nil, ErrCannotShare
		}
		same := func(ss SharedSkill) bool { return ss.ID == req.ID }
		if req.Remove {
			return func(b *SettingsBody) { b.Skills = slices.DeleteFunc(b.Skills, same) }, nil
		}
		sk, ok := cfg.Skill(req.ID)
		if !ok {
			return nil, fmt.Errorf("%w: no skill %s", ErrNothingToShare, req.ID)
		}
		ss := SharedSkill{Skill: shareableSkill(sk)}
		return func(b *SettingsBody) { b.Skills = append(slices.DeleteFunc(b.Skills, same), ss) }, nil
	case ItemMemoryRule:
		if req.Remove {
			return func(b *SettingsBody) { b.MemoryRules = nil }, nil
		}
		rule, ok := memory.ProjectRule(memoryProject(r))
		if !ok {
			return nil, fmt.Errorf("%w: projects.toml has no rule for %s", ErrNothingToShare, r.Slug)
		}
		mr := MemoryRules{Name: rule.Name, Aliases: rule.Aliases, Exclude: []string{}}
		if rule.Excluded {
			mr.Exclude = []string{rule.Key}
		}
		return func(b *SettingsBody) { b.MemoryRules = &mr }, nil
	}
	return nil, ErrCannotShare
}

// settingsJSON is the body sent of shared settings: cleaned like every body (no local folder, no
// secret), with the sha256 of each item's content as cleaned, which is what a teammate approves.
func (a *Agent) settingsJSON(r Repo, body SettingsBody) (json.RawMessage, error) {
	raw, _, err := a.scrubberFor(r).clean(body)
	if err != nil {
		return nil, err
	}
	var out SettingsBody
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	out.Rubrics, out.Skills = nonNil(out.Rubrics), nonNil(out.Skills)
	for i := range out.Rubrics {
		out.Rubrics[i].SHA256 = contentSHA(out.Rubrics[i].Content)
	}
	for i := range out.Skills {
		out.Skills[i].SHA256 = skillSHA(out.Skills[i].Skill)
	}
	return json.Marshal(out)
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
