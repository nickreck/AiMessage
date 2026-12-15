package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/nickreck/aimessage/internal/client"
	"github.com/nickreck/aimessage/internal/memory"
	"github.com/nickreck/aimessage/internal/paths"
	"github.com/nickreck/aimessage/internal/store"
)

const memoryUsage = "memory status|search QUERY|ingest PATH|sources|explore NAME|review|tidy [--apply]|projects [--json]|wire|unwire"

func memoryCmd(args []string) error {
	if len(args) == 0 {
		return usageErr(memoryUsage)
	}
	switch args[0] {
	case "wire", "install":
		exe, err := memory.StableExe()
		if err != nil {
			return err
		}
		wired, err := wireGlobal(exe)
		if err != nil {
			return err
		}
		if wired {
			setMemoryEnabled(true)
			fmt.Println("Memory hooks and the MCP server are installed for Claude and Grok.")
		} else {
			fmt.Println(previewWireNote)
		}
		return nil
	case "unwire", "uninstall":
		if err := memory.Unwire(); err != nil {
			return err
		}
		// Off stays off: the daemon only re-wires while memory_enabled is on.
		setMemoryEnabled(false)
		fmt.Println("Removed aimessage's memory hooks from Claude and Grok. Your other hooks were kept.")
		return nil
	case "projects":
		return memoryProjects(os.Stdout, args[1:])
	case "search":
		q := strings.Join(args[1:], " ")
		return withDaemonErr(func() error {
			var body struct {
				Hits []struct {
					Label   string  `json:"label"`
					Name    string  `json:"name"`
					Summary string  `json:"summary"`
					Score   float64 `json:"score"`
				} `json:"hits"`
			}
			if err := client.Do(http.MethodPost, "/v1/memory/search", map[string]string{"query": q}, &body); err != nil {
				return err
			}
			if len(body.Hits) == 0 {
				fmt.Println("Nothing found.")
			}
			for _, h := range body.Hits {
				fmt.Printf("%-11s %s\n            %s\n", h.Label, h.Name, h.Summary)
			}
			return nil
		})
	case "ingest":
		if len(args) < 2 {
			return usageErr("memory ingest PATH")
		}
		abs, err := filepath.Abs(args[1])
		if err != nil {
			return err
		}
		return withDaemonErr(func() error { return printJSON("POST", "/v1/memory/ingest", map[string]string{"path": abs}) })
	case "sources":
		return withDaemonErr(func() error { return printJSON("GET", "/v1/memory/sources", nil) })
	case "status":
		return withDaemonErr(func() error { return printJSON("GET", "/v1/memory/status", nil) })
	case "review":
		return withDaemonErr(func() error { return printJSON("GET", "/v1/memory/review", nil) })
	case "explore":
		if len(args) < 2 {
			return usageErr("memory explore NAME")
		}
		return withDaemonErr(func() error {
			return printJSON("POST", "/v1/memory/explore", map[string]any{"name": strings.Join(args[1:], " "), "depth": 2})
		})
	case "tidy":
		return withDaemonErr(func() error {
			return printJSON("POST", "/v1/memory/tidy", map[string]bool{"apply": hasFlag(args, "--apply")})
		})
	default:
		return usageErr(memoryUsage)
	}
}

// projectsReport is what `memory projects --json` prints.
type projectsReport struct {
	File     string               `json:"projects_file"`
	FileOK   bool                 `json:"projects_file_exists"`
	Cwd      string               `json:"cwd"`
	Identity memory.ProjectRef    `json:"identity"`
	Projects []memory.ProjectInfo `json:"projects"`
}

// memoryProjects shows how memory identifies projects: where projects.toml
// is, what this directory resolves to, and every project known so far.
func memoryProjects(w interface{ Write([]byte) (int, error) }, args []string) error {
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	rep := projectsReport{File: memory.ProjectsFile(), Cwd: cwd, Identity: memory.ResolveProject(cwd), Projects: memory.KnownProjects(paths.MemoryDB())}
	if st, err := os.Stat(rep.File); err == nil && !st.IsDir() {
		rep.FileOK = true
	}
	if hasFlag(args, "--json") {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(rep)
	}
	state := "not created; copy repos, paths, aliases and exclude rules into it to group or hide projects"
	if rep.FileOK {
		state = "found"
	}
	fmt.Fprintf(w, "Projects file: %s (%s)\n\n", rep.File, state)
	id := rep.Identity
	fmt.Fprintf(w, "This directory: %s\n", rep.Cwd)
	if id.Key == "" {
		fmt.Fprintln(w, "  no project resolved")
	} else {
		fmt.Fprintf(w, "  project key: %s\n  name:        %s\n", id.Key, id.Name)
		if id.RemoteKey != "" && id.RemoteKey != id.Key {
			fmt.Fprintf(w, "  remote key:  %s\n", id.RemoteKey)
		}
		if id.LocalKey != "" {
			fmt.Fprintf(w, "  local key:   %s\n", id.LocalKey)
		}
		if id.Root != "" {
			fmt.Fprintf(w, "  checkout:    %s\n", id.Root)
		}
		if id.Ignored {
			fmt.Fprintln(w, "  ignored:     yes (memory is not captured here)")
		}
	}
	fmt.Fprintf(w, "\nKnown projects (%d):\n", len(rep.Projects))
	for _, p := range rep.Projects {
		line := fmt.Sprintf("  %-44s %5d records", p.Key, p.Records)
		switch {
		case p.Configured && p.Name != "":
			line += "  (projects.toml: " + p.Name + ")"
		case p.Configured:
			line += "  (projects.toml)"
		}
		if p.Key == id.Key {
			line += "  <- here"
		}
		fmt.Fprintln(w, line)
	}
	return nil
}

// setMemoryEnabled records the choice so the daemon knows whether to keep
// memory wired. Failing to save is not fatal to wire or unwire.
func setMemoryEnabled(on bool) {
	st, err := store.Open(paths.DB())
	if err != nil {
		return
	}
	defer st.Close()
	if cfg, err := st.LoadConfig(); err == nil {
		cfg.MemoryEnabled = on
		_ = st.SaveConfig(cfg)
	}
}
