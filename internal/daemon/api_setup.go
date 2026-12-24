package daemon

import (
	"context"
	"fmt"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/nickreck/guild/internal/agents"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/id"
	"github.com/nickreck/guild/internal/memory"
)

// SetupStatus is GET /v1/setup: everything the Mac app's welcome wizard shows.
type SetupStatus struct {
	Complete      bool         `json:"complete"`
	ReposDir      string       `json:"repos_dir"`
	MemoryEnabled bool         `json:"memory_enabled"`
	MemoryWired   bool         `json:"memory_wired"`
	Brew          bool         `json:"brew"`
	Chrome        ChromeStatus `json:"chrome"`
	Tools         []ToolInfo   `json:"tools"`
	// Audience is the saved audience, "engineer" or "domain_expert"; empty means it was never
	// chosen (engineer applies), so the wizard asks it.
	Audience string `json:"audience"`
}

// SetupJobRequest is POST /v1/setup/jobs. Kind is install or login.
type SetupJobRequest struct {
	Kind string `json:"kind"`
	Tool string `json:"tool"`
	// Method is the Claude sign-in method: claudeai (default), console or sso.
	Method string `json:"method,omitempty"`
}

// SetupJob is one installer or sign-in run in the background, without a
// terminal. Output is the tail of what it printed, which for a sign-in
// usually holds the page the browser was sent to.
type SetupJob struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Tool    string `json:"tool"`
	Command string `json:"command"`
	State   string `json:"state"` // running, done or failed
	Output  string `json:"output"`
	Error   string `json:"error,omitempty"`
}

// SetupFinish is POST /v1/setup/finish: the wizard's choices.
type SetupFinish struct {
	Tools    []string `json:"tools"`
	ReposDir string   `json:"repos_dir"`
	Memory   bool     `json:"memory"`
	// Model is the default model for new sessions; empty leaves it alone.
	Model string `json:"model,omitempty"`
	// UsageMode is how spend is tracked, "cost" (dollars) or "tokens"; empty leaves it alone.
	UsageMode string `json:"usage_mode,omitempty"`
	// Chrome turns Claude in Chrome on or off for new Claude sessions; nil leaves it alone.
	Chrome *bool `json:"chrome,omitempty"`
	// Audience is who the owner is, "engineer" or "domain_expert"; empty leaves it alone.
	Audience string `json:"audience,omitempty"`
	// ClearReposDir forgets the repositories folder (a blank repos_dir leaves it alone).
	ClearReposDir bool `json:"clear_repos_dir,omitempty"`
}

// installCommand is a variable so tests never run a real installer.
var installCommand = func(tool string) string {
	if tool == agents.Grok {
		return agents.GrokSetupCommand()
	}
	return agents.InstallCommand(tool)
}

const jobOutputMax = 8 << 10

type setupJobs struct {
	mu   sync.Mutex
	jobs map[string]*SetupJob
}

func (j *setupJobs) get(id string) (SetupJob, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	job, ok := j.jobs[id]
	if !ok {
		return SetupJob{}, false
	}
	return *job, true
}

func (j *setupJobs) update(id string, fn func(*SetupJob)) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if job := j.jobs[id]; job != nil {
		fn(job)
	}
}

// jobWriter appends a command's output to its job, keeping only the tail.
type jobWriter struct {
	jobs *setupJobs
	id   string
}

func (w jobWriter) Write(p []byte) (int, error) {
	w.jobs.update(w.id, func(job *SetupJob) {
		job.Output += string(p)
		if len(job.Output) > jobOutputMax {
			job.Output = job.Output[len(job.Output)-jobOutputMax:]
		}
	})
	return len(p), nil
}

func (s *Server) setupStatus(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.store.LoadConfig()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	exe, _ := wireExe()
	_, brewErr := exec.LookPath("brew")
	writeJSON(w, http.StatusOK, SetupStatus{
		Complete:      cfg.SetupComplete,
		ReposDir:      cfg.ReposDir,
		MemoryEnabled: cfg.MemoryEnabled,
		MemoryWired:   memory.Wired(exe),
		Brew:          brewErr == nil,
		Chrome:        chromeStatus(cfg.ChromeDefault || memory.ClaudeChrome()),
		Tools:         toolList(cfg).Tools,
		Audience:      cfg.Audience,
	})
}

// setupStartJob is POST /v1/setup/jobs. It runs an installer or a sign-in
// with no terminal and no stdin; the app polls the job for progress.
func (s *Server) setupStartJob(w http.ResponseWriter, r *http.Request) {
	var req SetupJobRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if !validTool(w, req.Tool) {
		return
	}
	cfg, _ := s.store.LoadConfig()
	var argv []string
	var timeout time.Duration
	switch req.Kind {
	case "install":
		command := installCommand(req.Tool)
		if command == "" {
			writeErr(w, http.StatusBadRequest, "no automatic installer for "+req.Tool)
			return
		}
		argv, timeout = []string{"/bin/sh", "-c", command}, 15*time.Minute
	case "login":
		var info agents.Info
		var err error
		switch req.Tool {
		case agents.Grok:
			info, err = agents.GrokBin(cfg.GrokPath)
		default:
			info, err = agents.Find(req.Tool, cfg.ClaudePath)
		}
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		argv, timeout = []string{info.Path, "login"}, 10*time.Minute
		if req.Tool == agents.Claude {
			argv = append([]string{info.Path}, agents.ClaudeLoginArgs(req.Method)...)
		}
	default:
		writeErr(w, http.StatusBadRequest, "kind must be install or login")
		return
	}
	job := &SetupJob{ID: id.New(), Kind: req.Kind, Tool: req.Tool, Command: strings.Join(argv, " "), State: "running"}
	s.setup.mu.Lock()
	if s.setup.jobs == nil {
		s.setup.jobs = map[string]*SetupJob{}
	}
	s.setup.jobs[job.ID] = job
	s.setup.mu.Unlock()
	go s.runSetupJob(job.ID, argv, timeout)
	writeJSON(w, http.StatusOK, *job)
}

func (s *Server) runSetupJob(jobID string, argv []string, timeout time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	out := jobWriter{jobs: &s.setup, id: jobID}
	cmd.Stdout, cmd.Stderr = out, out
	err := cmd.Run()
	s.setup.update(jobID, func(job *SetupJob) {
		if err != nil {
			job.State = "failed"
			job.Error = err.Error()
			if ctx.Err() != nil {
				job.Error = fmt.Sprintf("timed out after %s", timeout)
			}
			return
		}
		job.State = "done"
	})
}

func (s *Server) setupJob(w http.ResponseWriter, r *http.Request) {
	job, ok := s.setup.get(r.PathValue("id"))
	if !ok {
		writeErr(w, http.StatusNotFound, "no such setup job")
		return
	}
	writeJSON(w, http.StatusOK, job)
}

// setupFinish is POST /v1/setup/finish: save the wizard's choices, wire
// memory and mark setup done.
func (s *Server) setupFinish(w http.ResponseWriter, r *http.Request) {
	var req SetupFinish
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	for _, t := range req.Tools {
		if t != agents.Claude && t != agents.Grok {
			writeErr(w, http.StatusBadRequest, "unknown tool "+t)
			return
		}
	}
	audience := strings.TrimSpace(req.Audience)
	switch audience {
	case "", config.AudienceEngineer, config.AudienceDomainExpert:
	default:
		writeErr(w, http.StatusBadRequest, "audience must be engineer or domain_expert")
		return
	}
	cfg, ok := s.saveConfigWith(w, func(c *config.Config) error { return applySetup(c, req, audience) })
	if ok {
		writeJSON(w, http.StatusOK, cfg)
	}
}

// applySetup puts the wizard's choices in c and, once they are valid, wires memory and the browser
// to match: an invalid choice changes nothing outside the settings.
func applySetup(c *config.Config, req SetupFinish, audience string) error {
	if audience != "" {
		c.Audience = audience
	}
	c.Tools = req.Tools
	if c.Tools == nil {
		c.Tools = []string{}
	}
	if req.ClearReposDir {
		c.ReposDir = ""
	} else if dir := strings.TrimSpace(req.ReposDir); dir != "" {
		c.ReposDir = dir
	}
	if req.Chrome != nil {
		c.ChromeDefault = *req.Chrome
	}
	if model := strings.TrimSpace(req.Model); model != "" {
		c.Model = model
	}
	if mode := strings.TrimSpace(req.UsageMode); mode != "" {
		c.UsageMode = mode
	}
	c.MemoryEnabled = req.Memory
	c.SetupComplete = true
	if err := config.Validate(c); err != nil {
		return err
	}
	exe, _ := wireExe()
	// Always on: Claude Code's own settings turn it on too, so a plain `claude` in a
	// terminal can use the browser. A preview build leaves the user's global files alone.
	if req.Chrome != nil && !memory.IsPreview(exe) && memory.ClaudeChrome() != *req.Chrome {
		if err := memory.SetClaudeChrome(*req.Chrome); err != nil {
			return &httpErr{http.StatusInternalServerError, "claude chrome setting: " + err.Error()}
		}
	}
	if req.Memory {
		// Leave an existing, working wiring alone when the wizard is run again.
		if !memory.Wired(exe) {
			if err := memory.Wire(exe); err != nil {
				return &httpErr{http.StatusInternalServerError, "memory wiring: " + err.Error()}
			}
		}
	} else if memory.Wired(exe) {
		// Turning memory off in a repeat run removes the hooks and MCP entries.
		if err := memory.Unwire(); err != nil {
			return &httpErr{http.StatusInternalServerError, "memory unwiring: " + err.Error()}
		}
	}
	return nil
}
