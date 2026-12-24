package daemon

import (
	"errors"
	"net/http"
	"strings"

	"github.com/nickreck/guild/internal/agents"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/sessions"
)

// settingsStoreErr is a failure to load or save the settings, as opposed to a change refused.
type settingsStoreErr struct {
	op  string
	err error
}

func (e *settingsStoreErr) Error() string { return e.op + " settings: " + e.err.Error() }

func (e *settingsStoreErr) Unwrap() error { return e.err }

// updateConfig loads the settings, applies fn and saves the result, one update at a time so two
// cannot interleave. A failed load is returned before fn runs: the defaults a failed load leaves
// are never saved over the owner's settings. fn's error is returned as it is, and nothing is saved.
func (s *Server) updateConfig(fn func(*config.Config) error) (config.Config, error) {
	s.configMu.Lock()
	defer s.configMu.Unlock()
	cfg, err := s.store.LoadConfig()
	if err != nil {
		return cfg, &settingsStoreErr{"loading", err}
	}
	if err := fn(&cfg); err != nil {
		return cfg, err
	}
	if err := s.store.SaveConfig(cfg); err != nil {
		return cfg, &settingsStoreErr{"saving", err}
	}
	return cfg, nil
}

// loadSettings reads the settings for a handler that goes on to change something with them,
// answering 500 itself when they cannot be read: the defaults must not stand in for them.
func (s *Server) loadSettings(w http.ResponseWriter) (config.Config, bool) {
	cfg, err := s.store.LoadConfig()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, (&settingsStoreErr{"loading", err}).Error())
		return cfg, false
	}
	return cfg, true
}

// saveConfigWith updates the settings with fn, validated, and applies them. When the update fails
// it answers the error itself: 500 when the settings cannot be loaded or saved, the httpErr's code
// fn returns, or 400.
func (s *Server) saveConfigWith(w http.ResponseWriter, fn func(*config.Config) error) (config.Config, bool) {
	cfg, err := s.updateConfig(func(c *config.Config) error {
		if err := fn(c); err != nil {
			return err
		}
		return config.Validate(c)
	})
	if err != nil {
		writeErr(w, updateErrStatus(err), err.Error())
		return cfg, false
	}
	s.applyConfig(cfg)
	return cfg, true
}

func updateErrStatus(err error) int {
	var storeErr *settingsStoreErr
	var refused *httpErr
	switch {
	case errors.As(err, &storeErr):
		return http.StatusInternalServerError
	case errors.As(err, &refused):
		return refused.code
	}
	return http.StatusBadRequest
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
				return &httpErr{http.StatusBadRequest, "unknown repo " + body.Name + " (GET /v1/repos lists them)"}
			}
		}
		c.ActiveRepo = body.Name
		return nil
	})
	if ok {
		writeJSON(w, http.StatusOK, map[string]string{"active": cfg.ActiveRepo})
	}
}

// httpErr is a change refused with an HTTP status.
type httpErr struct {
	code int
	msg  string
}

func (e *httpErr) Error() string { return e.msg }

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
		return &httpErr{http.StatusBadRequest, "field must be path, args or fallback"}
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
		return &httpErr{http.StatusBadRequest, "no scheme named " + body.Name}
	})
	if ok {
		writeJSON(w, http.StatusOK, map[string]any{"schemes": cfg.Schemes, "active": cfg.ActiveScheme})
	}
}
