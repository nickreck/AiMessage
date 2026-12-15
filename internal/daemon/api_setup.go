package daemon

import (
	"context"
	"fmt"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/nickreck/aimessage/internal/agents"
	"github.com/nickreck/aimessage/internal/id"
	"github.com/nickreck/aimessage/internal/memory"
)

// SetupStatus is GET /v1/setup: everything the Mac app's welcome wizard shows.
type SetupStatus struct {
	Complete      bool       `json:"complete"`
	ReposDir      string     `json:"repos_dir"`
	MemoryEnabled bool       `json:"memory_enabled"`
	MemoryWired   bool       `json:"memory_wired"`
	Brew          bool       `json:"brew"`
	Tools         []ToolInfo `json:"tools"`
}

// SetupJobRequest is POST /v1/setup/jobs. Kind is install or login.
type SetupJobRequest struct {
	Kind string `json:"kind"`
	Tool string `json:"tool"`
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
}

// installCommand is a variable so tests never run a real installer.
var installCommand = agents.InstallCommand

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
		Tools:         toolList(cfg).Tools,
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
	// "cursor" is only a sign-in: Cursor Agent runs the grok agent's models.
	if !(req.Tool == CursorTool && req.Kind == "login") && !validTool(w, req.Tool) {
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
			grok, _ := agents.GrokCLIs(cfg.GrokPath, cfg.CursorPath)
			if grok == nil {
				writeErr(w, http.StatusBadRequest, "grok not found")
				return
			}
			info = *grok
		case CursorTool:
			_, cursor := agents.GrokCLIs(cfg.GrokPath, cfg.CursorPath)
			if cursor == nil {
				writeErr(w, http.StatusBadRequest, "cursor-agent not found")
				return
			}
			info = *cursor
		default:
			info, err = agents.Find(req.Tool, cfg.ClaudePath)
		}
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		argv, timeout = []string{info.Path, "login"}, 10*time.Minute
		if req.Tool == agents.Claude {
			argv = []string{info.Path, "auth", "login"}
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
	cfg, err := s.store.LoadConfig()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	cfg.Tools = req.Tools
	if cfg.Tools == nil {
		cfg.Tools = []string{}
	}
	if dir := strings.TrimSpace(req.ReposDir); dir != "" {
		cfg.ReposDir = dir
	}
	if model := strings.TrimSpace(req.Model); model != "" {
		cfg.Model = model
	}
	if mode := strings.TrimSpace(req.UsageMode); mode != "" {
		cfg.UsageMode = mode
	}
	cfg.MemoryEnabled = req.Memory
	cfg.SetupComplete = true
	if req.Memory {
		exe, _ := wireExe()
		if err := memory.Wire(exe); err != nil {
			writeErr(w, http.StatusInternalServerError, "memory wiring: "+err.Error())
			return
		}
	}
	if err := s.store.SaveConfig(cfg); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.applyConfig(cfg)
	writeJSON(w, http.StatusOK, cfg)
}
