package daemon

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nickreck/aimessage/internal/config"
	"github.com/nickreck/aimessage/internal/skills"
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

// saveSkills validates and saves the settings; the caller holds skillsMu. It answers the error itself.
func (s *Server) saveSkills(w http.ResponseWriter, cfg config.Config) bool {
	if err := config.Validate(&cfg); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return false
	}
	if err := s.store.SaveConfig(cfg); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return false
	}
	s.applyConfig(cfg)
	return true
}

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
	cfg := configOf(s.store)
	if _, dup := cfg.Skill(sk.ID); dup {
		writeErr(w, http.StatusConflict, "a skill with this id exists")
		return
	}
	cfg.Skills = append(cfg.Skills, sk)
	if s.saveSkills(w, cfg) {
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
	cfg := configOf(s.store)
	idx := -1
	for i, sk := range cfg.Skills {
		if sk.ID == r.PathValue("id") {
			idx = i
		}
	}
	if idx < 0 {
		writeErr(w, http.StatusNotFound, "no such skill")
		return
	}
	cfg.Skills = append([]config.Skill(nil), cfg.Skills...)
	sk := &cfg.Skills[idx]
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
	if s.saveSkills(w, cfg) {
		writeJSON(w, http.StatusOK, s.skillView(*sk))
	}
}

func (s *Server) deleteSkill(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.skillsMu.Lock()
	defer s.skillsMu.Unlock()
	cfg := configOf(s.store)
	sk, ok := cfg.Skill(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "no such skill")
		return
	}
	if open, _ := s.store.ListSessions(false); len(open) > 0 {
		for _, sess := range open {
			for _, used := range sess.Skills {
				if used == id {
					writeErr(w, http.StatusConflict, "session "+sess.ID+" uses this skill; close it first")
					return
				}
			}
		}
	}
	var rest []config.Skill
	for _, x := range cfg.Skills {
		if x.ID != id {
			rest = append(rest, x)
		}
	}
	cfg.Skills = rest
	if !s.saveSkills(w, cfg) {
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
	s.skillsMu.Lock()
	defer s.skillsMu.Unlock()
	cfg := configOf(s.store)
	if _, dup := cfg.Skill(id); dup {
		writeErr(w, http.StatusConflict, "a skill with this id exists")
		return
	}
	got, err := skills.Import(src, id, req.Description)
	if err != nil {
		_ = skills.RemoveFiles(id)
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	sk := config.Skill{ID: id, Name: firstNonEmptyStr(req.Name, id), Description: req.Description, Projects: req.Projects,
		ReadOnly: req.ReadOnly, Plugin: true, CreatedAt: time.Now().UTC()}
	sk.Normalize()
	cfg.Skills = append(cfg.Skills, sk)
	if !s.saveSkills(w, cfg) {
		_ = skills.RemoveFiles(id)
		return
	}
	writeJSON(w, http.StatusOK, SkillImportReply{SkillView: s.skillView(sk), ImportedSkills: got.Skills})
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
	sk, ok := configOf(s.store).Skill(r.PathValue("id"))
	if !ok {
		writeErr(w, http.StatusNotFound, "no such skill")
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
	if err := s.secretStore().Set(sk.ID, name, req.Value); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, SecretStatus{Name: name, Ref: config.RefKeychain + name, Set: true})
}

func (s *Server) deleteSecret(w http.ResponseWriter, r *http.Request) {
	sk, ok := configOf(s.store).Skill(r.PathValue("id"))
	if !ok {
		writeErr(w, http.StatusNotFound, "no such skill")
		return
	}
	name := r.PathValue("name")
	if err := keychainName(sk, name); err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	if err := s.secretStore().Delete(sk.ID, name); err != nil {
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
	cfg := configOf(s.store)
	idx := -1
	for i, sk := range cfg.Skills {
		if sk.ID == id {
			idx = i
		}
	}
	if idx < 0 {
		writeErr(w, http.StatusNotFound, "no such skill")
		return
	}
	sk := cfg.Skills[idx]
	if err := skills.WriteDoc(id, name, firstNonEmptyStr(req.Description, sk.Description), req.Markdown); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if !sk.Plugin { // the skill now has a plugin folder a session is given
		cfg.Skills = append([]config.Skill(nil), cfg.Skills...)
		cfg.Skills[idx].Plugin = true
		if !s.saveSkills(w, cfg) {
			return
		}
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
