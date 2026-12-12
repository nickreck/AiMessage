package daemon

import (
	"net/http"
	"strings"

	"github.com/nickreck/agentctl/internal/agents"
	"github.com/nickreck/agentctl/internal/config"
	"github.com/nickreck/agentctl/internal/sessions"
)

// saveConfigWith loads the config, applies fn, validates, saves, and writes
// the new config back, or a 400 with the reason.
func (s *Server) saveConfigWith(w http.ResponseWriter, fn func(*config.Config) error) (config.Config, bool) {
	cfg, err := s.store.LoadConfig()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return cfg, false
	}
	if err := fn(&cfg); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return cfg, false
	}
	if err := config.Validate(&cfg); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return cfg, false
	}
	if err := s.store.SaveConfig(cfg); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return cfg, false
	}
	s.applyConfig(cfg)
	return cfg, true
}

// resize tells a running session's program its terminal changed size.
// Attached clients can also send an 'R' frame on the attach stream.
func (s *Server) resize(w http.ResponseWriter, r *http.Request) {
	var body ResizeRequest
	if err := readJSON(r, &body); err != nil || body.Cols <= 0 || body.Rows <= 0 {
		writeErr(w, http.StatusBadRequest, "cols and rows must be positive integers")
		return
	}
	proc, err := s.sess.Attach(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	s.act(w, proc.Resize(body.Cols, body.Rows))
}

// setDefaultModel stores the default model, and optionally the default tool.
func (s *Server) setDefaultModel(w http.ResponseWriter, r *http.Request) {
	var body DefaultModelRequest
	if err := readJSON(r, &body); err != nil || strings.TrimSpace(body.Model) == "" {
		writeErr(w, http.StatusBadRequest, "model is required")
		return
	}
	cfg, ok := s.saveConfigWith(w, func(c *config.Config) error {
		if body.Tool != "" {
			if err := config.SetKey(c, "tool", body.Tool); err != nil {
				return err
			}
		}
		return config.SetKey(c, "model", body.Model)
	})
	if ok {
		writeJSON(w, http.StatusOK, cfg)
	}
}

// setActiveRepo validates and stores the current repo; an empty name clears it.
func (s *Server) setActiveRepo(w http.ResponseWriter, r *http.Request) {
	var body ActiveRepoRequest
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	cfg, ok := s.saveConfigWith(w, func(c *config.Config) error {
		if body.Name != "" {
			found := false
			for _, repo := range sessions.Repos(*c) {
				found = found || repo.Name == body.Name
			}
			if !found {
				return &httpErr{"unknown repo " + body.Name + " (GET /v1/repos lists them)"}
			}
		}
		c.ActiveRepo = body.Name
		return nil
	})
	if ok {
		writeJSON(w, http.StatusOK, map[string]string{"active": cfg.ActiveRepo})
	}
}

type httpErr struct{ msg string }

func (e *httpErr) Error() string { return e.msg }

// updateTodo changes only the fields present in the body.
func (s *Server) updateTodo(w http.ResponseWriter, r *http.Request) {
	var body TodoChange
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	id := r.PathValue("id")
	list, err := s.store.ListTodos("")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	for _, td := range list {
		if td.ID != id {
			continue
		}
		if body.Title != nil {
			td.Title = *body.Title
		}
		if body.Notes != nil {
			td.Notes = *body.Notes
		}
		if body.Repo != nil {
			td.Repo = *body.Repo
		}
		if body.Done != nil {
			td.Done = *body.Done
		}
		if err := s.store.SaveTodo(td); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, td)
		return
	}
	writeErr(w, http.StatusNotFound, "no todo "+id)
}

func validTool(w http.ResponseWriter, tool string) bool {
	if tool != agents.Claude && tool != agents.Grok {
		writeErr(w, http.StatusBadRequest, "unknown tool "+tool+" (claude or grok)")
		return false
	}
	return true
}

// setTool changes one tool setting: path, args (space separated) or fallback.
func (s *Server) setTool(w http.ResponseWriter, r *http.Request) {
	tool := r.PathValue("tool")
	if !validTool(w, tool) {
		return
	}
	var body ToolSetRequest
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	cfg, ok := s.saveConfigWith(w, func(c *config.Config) error {
		switch body.Field {
		case "path":
			return config.SetKey(c, tool+"_path", body.Value)
		case "fallback":
			return config.SetKey(c, tool+"_fallback", body.Value)
		case "args":
			list := strings.Fields(body.Value)
			if tool == agents.Grok {
				c.GrokArgs = list
			} else {
				c.ClaudeArgs = list
			}
			return nil
		}
		return &httpErr{"field must be path, args or fallback"}
	})
	if ok {
		writeJSON(w, http.StatusOK, cfg)
	}
}

// removeTool stops using a tool; the program stays installed.
func (s *Server) removeTool(w http.ResponseWriter, r *http.Request) {
	tool := r.PathValue("tool")
	if !validTool(w, tool) {
		return
	}
	cfg, ok := s.saveConfigWith(w, func(c *config.Config) error {
		keep := []string{}
		for _, t := range c.Tools {
			if t != tool {
				keep = append(keep, t)
			}
		}
		c.Tools = keep
		return nil
	})
	if ok {
		writeJSON(w, http.StatusOK, cfg)
	}
}

// checkToolByPath is POST /v1/tools/{tool}/check, the path form of /v1/tools/check.
func (s *Server) checkToolByPath(w http.ResponseWriter, r *http.Request) {
	if !validTool(w, r.PathValue("tool")) {
		return
	}
	r.Body = http.NoBody
	s.checkToolNamed(w, r.PathValue("tool"))
}

// useScheme activates an existing scheme by name.
func (s *Server) useScheme(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	cfg, ok := s.saveConfigWith(w, func(c *config.Config) error {
		for _, sc := range c.Schemes {
			if sc.Name == body.Name {
				c.ActiveScheme = body.Name
				return nil
			}
		}
		return &httpErr{"no scheme named " + body.Name}
	})
	if ok {
		writeJSON(w, http.StatusOK, map[string]any{"schemes": cfg.Schemes, "active": cfg.ActiveScheme})
	}
}
