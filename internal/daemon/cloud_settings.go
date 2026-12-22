package daemon

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/nickreck/guild/internal/cloudsync"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/rubrics"
	"github.com/nickreck/guild/internal/skills"
)

// sharedFor is what this Mac takes of the shared settings of the repo (its name or folder): its
// rubrics and skills only once cloudsync.SharedFor has checked them. Nothing when the repo does
// not sync or the mirror cannot be read.
func (s *Server) sharedFor(cfg config.Config, repo string) cloudsync.Shared {
	sh, err := cloudsync.SharedFor(s.store, cfg, repo, nil)
	if err != nil {
		slog.Warn("cloud: reading a repo's shared settings; none are used", "repo", repo, "err", err)
	}
	return sh
}

// workRubrics are the rubrics a new work item in the repo (its name or folder) records.
func (s *Server) workRubrics(cfg config.Config, repo string) factory.Rubrics {
	return rubricsFor(cfg, s.sharedFor(cfg, repo).Rubrics)
}

// sharedSkills are the repo's shared skills this Mac may use (sessions.Manager.SharedSkills).
func (s *Server) sharedSkills(repo string) []config.Skill {
	return s.sharedFor(configOf(s.store), repo).Skills
}

// skillsFor is the skill library of a session or work item in the repo: the owner's skills, then
// the repo's shared skills this Mac uses, with the resolver of their secrets, which keeps each
// shared skill's apart from the owner's own and never lets one read the environment.
func (s *Server) skillsFor(repo string) (config.Config, skills.Resolver) {
	cfg := configOf(s.store)
	sh := s.sharedFor(cfg, repo)
	ids := make([]string, len(sh.Skills))
	for i, sk := range sh.Skills {
		ids[i] = sk.ID
	}
	return cfg.WithSkills(sh.Skills), skills.SharedResolver(s.secretStore(), nil, sh.Slug, ids...)
}

// secretSkill is the skill whose secret a request names ({id}), and the store its secrets are kept
// in: the owner's own skill of that id, else the skill a synced repo shares under it (the repo
// query, owner/repo, says which when several do). It answers the request itself when there is
// none, or more than one.
func (s *Server) secretSkill(w http.ResponseWriter, r *http.Request) (config.Skill, skills.Store, bool) {
	id, slug := r.PathValue("id"), r.URL.Query().Get("repo")
	cfg := configOf(s.store)
	if sk, ok := cfg.Skill(id); ok {
		return sk, s.secretStore(), true
	}
	var found []config.Skill
	var from string
	for _, repo := range cfg.Repos {
		sh := s.sharedFor(cfg, repo.Name)
		for _, sk := range sh.Skills {
			if sk.ID == id && (slug == "" || sh.Slug == slug) {
				found, from = append(found, sk), sh.Slug
			}
		}
	}
	switch len(found) {
	case 0:
		writeErr(w, http.StatusNotFound, "no such skill")
		return config.Skill{}, nil, false
	case 1:
		return found[0], skills.SharedSecrets(s.secretStore(), from, id), true
	}
	writeErr(w, http.StatusConflict, "several synced repos share a skill "+id+"; name one with ?repo=owner/repo")
	return config.Skill{}, nil, false
}

// CloudApprovals is GET /v1/cloud/approvals: every item the synced repos share, with what this Mac
// makes of it.
type CloudApprovals struct {
	Items []cloudsync.SharedItem `json:"items"`
}

// CloudApprovalRequest is POST /v1/cloud/approvals: approve, or withdraw the approval of, shared
// content that needs it (a Python rubric, a skill that connects to anything), by its sha256.
type CloudApprovalRequest struct {
	SHA256   string `json:"sha256"`
	Approved bool   `json:"approved"`
}

func (s *Server) cloudApprovals(w http.ResponseWriter, r *http.Request) {
	items, err := cloudsync.SharedItems(s.store, configOf(s.store), &skills.Resolver{Store: s.secretStore()})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, CloudApprovals{Items: items})
}

func (s *Server) cloudApprove(w http.ResponseWriter, r *http.Request) {
	var req CloudApprovalRequest
	if err := readJSON(r, &req); err != nil || req.SHA256 == "" {
		writeErr(w, http.StatusBadRequest, "give the sha256 of the content to approve")
		return
	}
	switch err := cloudsync.Approve(s.store, configOf(s.store), req.SHA256, req.Approved, time.Now()); {
	case errors.Is(err, cloudsync.ErrNotShared):
		writeErr(w, http.StatusNotFound, err.Error())
		return
	case err != nil:
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.cloudApprovals(w, r)
}

func (s *Server) cloudShare(w http.ResponseWriter, r *http.Request) {
	a, ok := s.cloudAgent(w)
	if !ok {
		return
	}
	var req cloudsync.ShareRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	switch body, err := a.Share(r.Context(), req); {
	case errors.Is(err, cloudsync.ErrNothingToShare), errors.Is(err, rubrics.ErrUnknownUse):
		writeErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, cloudsync.ErrCannotShare):
		writeErr(w, http.StatusBadRequest, err.Error())
	case err != nil:
		cloudErr(w, err)
	default:
		writeJSON(w, http.StatusOK, body)
	}
}
