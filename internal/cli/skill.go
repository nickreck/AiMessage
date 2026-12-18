package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/nickreck/aimessage/internal/client"
	"github.com/nickreck/aimessage/internal/config"
	"github.com/nickreck/aimessage/internal/daemon"
)

const skillUsage = `skill list
       aimessage skill add ID NAME [--description TEXT] [--project REPO]... [--read-only]
                                   [--env VAR=keychain:NAME|env:NAME]... [--mcp FILE] [--allow-command CMD]...
       aimessage skill import PATH [--id ID] [--name NAME] [--description TEXT] [--project REPO]... [--read-only]
       aimessage skill rm ID
       aimessage skill secret set ID NAME   (reads the value from standard input)
       aimessage skill secret rm ID NAME`

// skillFlags is what the add and import commands accept after their positional arguments.
type skillFlags struct {
	positional []string
	id, name   string
	desc       string
	projects   []string
	readOnly   bool
	env        map[string]string
	mcpFile    string
	allow      []string
}

func parseSkillFlags(args []string) (skillFlags, error) {
	f := skillFlags{env: map[string]string{}}
	for i := 0; i < len(args); i++ {
		a := args[i]
		val := func() (string, error) {
			if i+1 >= len(args) {
				return "", fmt.Errorf("%s needs a value", a)
			}
			i++
			return args[i], nil
		}
		var err error
		var v string
		switch a {
		case "--read-only":
			f.readOnly = true
		case "--id":
			f.id, err = val()
		case "--name":
			f.name, err = val()
		case "--description":
			f.desc, err = val()
		case "--mcp":
			f.mcpFile, err = val()
		case "--project":
			if v, err = val(); err == nil {
				f.projects = append(f.projects, v)
			}
		case "--allow-command":
			if v, err = val(); err == nil {
				f.allow = append(f.allow, v)
			}
		case "--env":
			if v, err = val(); err == nil {
				k, ref, ok := strings.Cut(v, "=")
				if !ok || k == "" {
					return f, fmt.Errorf("--env wants VAR=keychain:NAME or VAR=env:NAME, got %q", v)
				}
				f.env[k] = ref
			}
		default:
			if strings.HasPrefix(a, "--") {
				return f, fmt.Errorf("unknown flag %s", a)
			}
			f.positional = append(f.positional, a)
		}
		if err != nil {
			return f, err
		}
	}
	return f, nil
}

// readMCPFile reads Claude's mcp-config shape ({"mcpServers": {...}}, or the bare map of servers).
func readMCPFile(path string) (map[string]config.MCPServer, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Servers map[string]config.MCPServer `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &doc); err == nil && doc.Servers != nil {
		return doc.Servers, nil
	}
	var bare map[string]config.MCPServer
	if err := json.Unmarshal(raw, &bare); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return bare, nil
}

// skillFromFlags builds the skill `skill add` creates.
func skillFromFlags(f skillFlags) (config.Skill, error) {
	if len(f.positional) != 2 {
		return config.Skill{}, errors.New("skill add needs ID and NAME")
	}
	sk := config.Skill{ID: f.positional[0], Name: f.positional[1], Description: f.desc, Projects: f.projects,
		ReadOnly: f.readOnly, Env: f.env, AllowCommands: f.allow}
	if f.mcpFile != "" {
		servers, err := readMCPFile(f.mcpFile)
		if err != nil {
			return sk, err
		}
		sk.MCPServers = servers
	}
	return sk, nil
}

// readSecretValue reads a secret from r: one line, trailing newline dropped.
func readSecretValue(r io.Reader) (string, error) {
	raw, err := io.ReadAll(io.LimitReader(r, 64<<10))
	if err != nil {
		return "", err
	}
	v := strings.TrimRight(string(raw), "\r\n")
	if v == "" {
		return "", errors.New("no value on standard input")
	}
	if strings.ContainsAny(v, "\r\n") {
		return "", errors.New("a secret must be a single line")
	}
	return v, nil
}

func skillCmd(args []string) error {
	if len(args) == 0 || args[0] == "list" || args[0] == "ls" {
		var list daemon.SkillList
		if err := client.Do(http.MethodGet, "/v1/skills", nil, &list); err != nil {
			return err
		}
		if len(list.Skills) == 0 {
			fmt.Println("No skills. Use aimessage skill import PATH or skill add ID NAME.")
			return nil
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(w, "ID\tNAME\tACCESS\tPROJECTS\tSECRETS")
		for _, s := range list.Skills {
			access := "read-write"
			if s.ReadOnly {
				access = "read-only"
			}
			set := 0
			for _, x := range s.Secrets {
				if x.Set {
					set++
				}
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%d of %d set\n", s.ID, s.Name, access, strings.Join(s.Projects, ","), set, len(s.Secrets))
		}
		return w.Flush()
	}
	switch args[0] {
	case "add":
		f, err := parseSkillFlags(args[1:])
		if err != nil {
			return err
		}
		sk, err := skillFromFlags(f)
		if err != nil {
			return usageErr("skill add ID NAME [flags] (" + err.Error() + ")")
		}
		return printJSON(http.MethodPost, "/v1/skills", sk)
	case "import":
		f, err := parseSkillFlags(args[1:])
		if err != nil || len(f.positional) != 1 {
			return usageErr("skill import PATH [--id ID] [--name NAME] [--description TEXT] [--project REPO]... [--read-only]")
		}
		abs, err := filepath.Abs(f.positional[0])
		if err != nil {
			return err
		}
		return printJSON(http.MethodPost, "/v1/skills/import", daemon.SkillImportRequest{
			Path: abs, ID: f.id, Name: f.name, Description: f.desc, Projects: f.projects, ReadOnly: f.readOnly})
	case "rm", "remove":
		if len(args) != 2 {
			return usageErr("skill rm ID")
		}
		return client.Do(http.MethodDelete, "/v1/skills/"+url.PathEscape(args[1]), nil, nil)
	case "secret":
		if len(args) >= 4 && args[1] == "set" && len(args) == 4 {
			v, err := readSecretValue(os.Stdin)
			if err != nil {
				return err
			}
			if err := client.Do(http.MethodPut, "/v1/skills/"+url.PathEscape(args[2])+"/secrets/"+url.PathEscape(args[3]), daemon.SecretRequest{Value: v}, nil); err != nil {
				return err
			}
			fmt.Printf("Set %s for skill %s.\n", args[3], args[2])
			return nil
		}
		if len(args) == 4 && (args[1] == "rm" || args[1] == "remove") {
			if err := client.Do(http.MethodDelete, "/v1/skills/"+url.PathEscape(args[2])+"/secrets/"+url.PathEscape(args[3]), nil, nil); err != nil {
				return err
			}
			fmt.Printf("Removed %s from skill %s.\n", args[3], args[2])
			return nil
		}
	}
	return usageErr(skillUsage)
}
