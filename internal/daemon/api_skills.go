package daemon

import (
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/skills"
)

// SecretStatus is whether one secret a skill refers to has a value. The value is never returned.
type SecretStatus struct {
	// Name is the keychain item name or the environment variable name.
	Name string `json:"name"`
	// Ref is the reference as written in the skill, keychain:NAME or env:NAME.
	Ref string `json:"ref"`
	Set bool   `json:"set"`
}

// SkillView is a library entry with the state of its secrets.
type SkillView struct {
	config.Skill
	Secrets []SecretStatus `json:"secrets"`
}

// SkillList is every skill in the library.
type SkillList struct {
	Skills []SkillView `json:"skills"`
}

// SkillPatch changes the fields of a skill that are present. id and plugin cannot change.
type SkillPatch struct {
	Name          *string                      `json:"name,omitempty"`
	Description   *string                      `json:"description,omitempty"`
	Projects      *[]string                    `json:"projects,omitempty"`
	ReadOnly      *bool                        `json:"read_only,omitempty"`
	MCPServers    *map[string]config.MCPServer `json:"mcp_servers,omitempty"`
	Env           *map[string]string           `json:"env,omitempty"`
	AllowCommands *[]string                    `json:"allow_commands,omitempty"`
	Risk          *[]string                    `json:"risk,omitempty"`
}

// SkillImportRequest imports a skill folder, a folder of skills, a plugin folder or a .zip of one.
// id defaults to the source's name and name to the id.
type SkillImportRequest struct {
	Path        string   `json:"path"`
	ID          string   `json:"id,omitempty"`
	Name        string   `json:"name,omitempty"`
	Description string   `json:"description,omitempty"`
	Projects    []string `json:"projects,omitempty"`
	ReadOnly    bool     `json:"read_only,omitempty"`
}

// SkillImportReply is the new skill and the skills (folders with a SKILL.md) its plugin holds.
type SkillImportReply struct {
	SkillView
	ImportedSkills []string `json:"imported_skills"`
}

// SecretRequest sets a secret. It is write-only: no endpoint returns the value.
type SecretRequest struct {
	Value string `json:"value"`
}

func (s *Server) skillView(sk config.Skill) SkillView {
	r := skills.Resolver{Store: s.secretStore()}
	v := SkillView{Skill: sk, Secrets: []SecretStatus{}}
	for _, ref := range sk.SecretRefs() {
		name := strings.TrimPrefix(strings.TrimPrefix(ref, config.RefKeychain), config.RefEnv)
		v.Secrets = append(v.Secrets, SecretStatus{Name: name, Ref: ref, Set: r.IsSet(sk.ID, ref)})
	}
	return v
}

// skillIndex is the index of the skill with id in cfg's library, or a 404.
func skillIndex(cfg *config.Config, id string) (int, error) {
	for i, sk := range cfg.Skills {
		if sk.ID == id {
			return i, nil
		}
	}
	return -1, &httpErr{http.StatusNotFound, "no such skill"}
}

// errSkillExists refuses a new skill whose id is taken.
var errSkillExists = &httpErr{http.StatusConflict, "a skill with this id exists"}

func (s *Server) listSkills(w http.ResponseWriter, r *http.Request) {
	cfg := configOf(s.store)
	out := SkillList{Skills: []SkillView{}}
	for _, sk := range cfg.Skills {
		out.Skills = append(out.Skills, s.skillView(sk))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) getSkill(w http.ResponseWriter, r *http.Request) {
	sk, ok := configOf(s.store).Skill(r.PathValue("id"))
	if !ok {
		writeErr(w, http.StatusNotFound, "no such skill")
		return
	}
	writeJSON(w, http.StatusOK, s.skillView(sk))
}

func (s *Server) createSkill(w http.ResponseWriter, r *http.Request) {
	var sk config.Skill
	if err := readJSON(r, &sk); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	sk.Plugin, sk.CreatedAt = false, time.Now().UTC()
	sk.Normalize()
	s.skillsMu.Lock()
	defer s.skillsMu.Unlock()
	if _, ok := s.saveConfigWith(w, func(c *config.Config) error {
		if _, dup := c.Skill(sk.ID); dup {
			return errSkillExists
		}
		c.Skills = append(c.Skills, sk)
		return nil
	}); ok {
		writeJSON(w, http.StatusOK, s.skillView(sk))
	}
}

func (s *Server) patchSkill(w http.ResponseWriter, r *http.Request) {
	var p SkillPatch
	if err := readJSON(r, &p); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.skillsMu.Lock()
	defer s.skillsMu.Unlock()
	var patched config.Skill
	if _, ok := s.saveConfigWith(w, func(c *config.Config) error {
		idx, err := skillIndex(c, r.PathValue("id"))
		if err != nil {
			return err
		}
		c.Skills = append([]config.Skill(nil), c.Skills...)
		p.applyTo(&c.Skills[idx])
		patched = c.Skills[idx]
		return nil
	}); ok {
		writeJSON(w, http.StatusOK, s.skillView(patched))
	}
}

// applyTo sets the fields the patch carries on sk.
func (p SkillPatch) applyTo(sk *config.Skill) {
	if p.Name != nil {
		sk.Name = *p.Name
	}
	if p.Description != nil {
		sk.Description = *p.Description
	}
	if p.Projects != nil {
		sk.Projects = *p.Projects
	}
	if p.ReadOnly != nil {
		sk.ReadOnly = *p.ReadOnly
	}
	if p.MCPServers != nil {
		sk.MCPServers = *p.MCPServers
	}
	if p.Env != nil {
		sk.Env = *p.Env
	}
	if p.AllowCommands != nil {
		sk.AllowCommands = *p.AllowCommands
	}
	if p.Risk != nil {
		sk.Risk = *p.Risk
	}
	sk.Normalize()
}

func (s *Server) deleteSkill(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.skillsMu.Lock()
	defer s.skillsMu.Unlock()
	var sk config.Skill
	if _, ok := s.saveConfigWith(w, func(c *config.Config) error {
		idx, err := skillIndex(c, id)
		if err != nil {
			return err
		}
		if err := s.skillUnused(id); err != nil {
			return err
		}
		sk = c.Skills[idx]
		c.Skills = append(c.Skills[:idx:idx], c.Skills[idx+1:]...)
		return nil
	}); !ok {
		return
	}
	// Its files and keychain items go with it (best effort: the entry is already gone).
	_ = skills.RemoveFiles(id)
	for _, ref := range sk.SecretRefs() {
		if name, ok := strings.CutPrefix(ref, config.RefKeychain); ok {
			_ = s.secretStore().Delete(id, name)
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// skillUnused refuses, with a 409, a skill an open session uses, and with a 500 when the open
// sessions cannot be listed.
func (s *Server) skillUnused(id string) error {
	open, err := s.store.ListSessions(false)
	if err != nil {
		return &httpErr{http.StatusInternalServerError, "listing the open sessions: " + err.Error()}
	}
	for _, sess := range open {
		for _, used := range sess.Skills {
			if used == id {
				return &httpErr{http.StatusConflict, "session " + sess.ID + " uses this skill; close it first"}
			}
		}
	}
	return nil
}

func (s *Server) importSkill(w http.ResponseWriter, r *http.Request) {
	var req SkillImportRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	src := req.Path
	if strings.HasPrefix(src, "~/") {
		home, _ := os.UserHomeDir()
		src = filepath.Join(home, src[2:])
	}
	if !filepath.IsAbs(src) {
		writeErr(w, http.StatusBadRequest, "path must be absolute")
		return
	}
	id := req.ID
	if id == "" {
		id = skills.Slug(filepath.Base(strings.TrimSuffix(strings.TrimSuffix(src, "/"), ".zip")))
	}
	if !config.ValidSkillID(id) {
		writeErr(w, http.StatusBadRequest, "skill id must be a slug of lowercase letters, digits and dashes; send id")
		return
	}
	sk := config.Skill{ID: id, Name: firstNonEmptyStr(req.Name, id), Description: req.Description, Projects: req.Projects,
		ReadOnly: req.ReadOnly, Plugin: true, CreatedAt: time.Now().UTC()}
	sk.Normalize()
	s.skillsMu.Lock()
	defer s.skillsMu.Unlock()
	cfg, ok := s.loadSettings(w)
	if !ok {
		return
	}
	if _, dup := cfg.Skill(id); dup {
		writeErr(w, errSkillExists.code, errSkillExists.msg)
		return
	}
	// Copying or unzipping can take a while, so it runs before the settings update, not inside it.
	got, err := skills.Import(src, id, req.Description)
	if err != nil {
		removeImportedFiles(id)
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, ok := s.saveConfigWith(w, func(c *config.Config) error {
		if _, dup := c.Skill(id); dup {
			return errSkillExists
		}
		c.Skills = append(c.Skills, sk)
		return nil
	}); !ok {
		removeImportedFiles(id)
		return
	}
	writeJSON(w, http.StatusOK, SkillImportReply{SkillView: s.skillView(sk), ImportedSkills: got.Skills})
}

// removeImportedFiles removes the files of a skill whose import failed, logging a failure to remove them.
func removeImportedFiles(id string) {
	if err := skills.RemoveFiles(id); err != nil {
		slog.Warn("the files of a skill that failed to import stay", "skill", id, "err", err)
	}
}

// keychainName checks that name is one of the skill's keychain: references.
func keychainName(sk config.Skill, name string) error {
	for _, ref := range sk.SecretRefs() {
		if ref == config.RefKeychain+name {
			return nil
		}
	}
	return errors.New("the skill has no keychain:" + name + " reference; add it to env or a server first")
}

func (s *Server) setSecret(w http.ResponseWriter, r *http.Request) {
	sk, secrets, ok := s.secretSkill(w, r)
	if !ok {
		return
	}
	name := r.PathValue("name")
	if err := keychainName(sk, name); err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	var req SecretRequest
	if err := readJSONLimit(r, &req, 64<<10); err != nil {
		writeErr(w, http.StatusBadRequest, "bad request body")
		return
	}
	if err := secrets.Set(sk.ID, name, req.Value); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, SecretStatus{Name: name, Ref: config.RefKeychain + name, Set: true})
}

func (s *Server) deleteSecret(w http.ResponseWriter, r *http.Request) {
	sk, secrets, ok := s.secretSkill(w, r)
	if !ok {
		return
	}
	name := r.PathValue("name")
	if err := keychainName(sk, name); err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	if err := secrets.Delete(sk.ID, name); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, SecretStatus{Name: name, Ref: config.RefKeychain + name, Set: false})
}

// SkillDocList is the skills (SKILL.md files) of one library skill's plugin.
type SkillDocList struct {
	Docs []skills.Doc `json:"docs"`
}

// SkillDocWrite is the text of one SKILL.md. description goes in the front matter when the
// markdown has none; it defaults to the first line.
type SkillDocWrite struct {
	Markdown    string `json:"markdown"`
	Description string `json:"description,omitempty"`
}

func (s *Server) listSkillDocs(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := configOf(s.store).Skill(id); !ok {
		writeErr(w, http.StatusNotFound, "no such skill")
		return
	}
	docs, err := skills.Docs(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if docs == nil {
		docs = []skills.Doc{}
	}
	writeJSON(w, http.StatusOK, SkillDocList{Docs: docs})
}

func (s *Server) putSkillDoc(w http.ResponseWriter, r *http.Request) {
	id, name := r.PathValue("id"), r.PathValue("name")
	var req SkillDocWrite
	if err := readJSONLimit(r, &req, skills.MaxDocBytes+(16<<10)); err != nil {
		writeErr(w, http.StatusBadRequest, "bad request body")
		return
	}
	s.skillsMu.Lock()
	defer s.skillsMu.Unlock()
	cfg, ok := s.loadSettings(w)
	if !ok {
		return
	}
	sk, ok := cfg.Skill(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "no such skill")
		return
	}
	if err := skills.WriteDoc(id, name, firstNonEmptyStr(req.Description, sk.Description), req.Markdown); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if !sk.Plugin && !s.markPlugin(w, id) {
		return
	}
	docs, _ := skills.Docs(id)
	for _, d := range docs {
		if d.Name == name {
			writeJSON(w, http.StatusOK, d)
			return
		}
	}
	writeErr(w, http.StatusInternalServerError, "the skill was written but cannot be read back")
}

// markPlugin records that the skill with id now has a plugin folder a session is given. It answers
// the error itself.
func (s *Server) markPlugin(w http.ResponseWriter, id string) bool {
	_, ok := s.saveConfigWith(w, func(c *config.Config) error {
		idx, err := skillIndex(c, id)
		if err != nil {
			return err
		}
		c.Skills = append([]config.Skill(nil), c.Skills...)
		c.Skills[idx].Plugin = true
		return nil
	})
	return ok
}

func (s *Server) deleteSkillDoc(w http.ResponseWriter, r *http.Request) {
	id, name := r.PathValue("id"), r.PathValue("name")
	s.skillsMu.Lock()
	defer s.skillsMu.Unlock()
	if _, ok := configOf(s.store).Skill(id); !ok {
		writeErr(w, http.StatusNotFound, "no such skill")
		return
	}
	if err := skills.RemoveDoc(id, name); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeErr(w, http.StatusNotFound, "the skill has no instructions called "+name)
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
