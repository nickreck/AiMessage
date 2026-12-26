package cli

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"

	"golang.org/x/term"

	"github.com/nickreck/guild/internal/agents"
	"github.com/nickreck/guild/internal/client"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/issues"
	"github.com/nickreck/guild/internal/paths"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/usage"
)

var errUsage = errors.New("usage")

// usageErr prints a usage line and makes the command exit 2.
// newErr reports a refused combination of `guild new` arguments.
func newErr(msg string) error {
	fmt.Fprintln(os.Stderr, "guild new: "+msg)
	return errUsage
}

func usageErr(line string) error {
	fmt.Fprintln(os.Stderr, "usage: guild "+line)
	return errUsage
}

func dispatch(cmd string, args []string) int {
	var err error
	switch cmd {
	case "usage", "budget":
		err = withDaemonErr(func() error { return usageCmd(args) })
	case "cost":
		err = withDaemonErr(func() error { return costCmd(args) })
	case "session":
		err = withDaemonErr(func() error { return sessionCmd(args) })
	case "analytics", "timesheet":
		err = withDaemonErr(func() error { return analyticsCmd(cmd, args) })
	case "config":
		err = configCmd(args)
	case "models":
		err = withDaemonErr(func() error { return modelsCmd(args) })
	case "model":
		if len(args) == 0 {
			return exitFor(usageErr("model ID"))
		}
		err = setConfig("model", args[0])
	case "status":
		err = withDaemonErr(statusCmd)
	case "repo":
		err = repoCmd(args)
	case "worktrees":
		err = withDaemonErr(func() error { return worktreesCmd(args) })
	case "tools":
		err = withDaemonErr(func() error { return toolsCmd(args) })
	case "meetings":
		err = meetingsCmd(args)
	case "memory":
		err = memoryCmd(args)
	case "issue", "feedback", "bug":
		err = withDaemonErr(func() error { return issueCmd(cmd, args) })
	case "prompts":
		err = withDaemonErr(func() error { return promptsCmd(args) })
	case "todos", "todo":
		err = withDaemonErr(func() error { return todosCmd(args) })
	case "work":
		err = withDaemonErr(func() error { return workCmd(args) })
	case "link":
		err = withDaemonErr(func() error { return linkCmd(args) })
	case "skill", "skills":
		err = withDaemonErr(func() error { return skillCmd(args) })
	case "attach", "open":
		err = withDaemonErr(func() error {
			if len(args) == 0 {
				return usageErr(cmd + " SESSION")
			}
			row, err := findSession(args[0])
			if err != nil {
				return err
			}
			return attach("/v1/sessions/" + row.ID + "/attach")
		})
	case "kill", "close", "rm", "retry", "reopen":
		err = withDaemonErr(func() error { return sessionAction(cmd, args) })
	case "pin", "unpin":
		err = withDaemonErr(func() error {
			if len(args) == 0 {
				return usageErr(cmd + " SESSION")
			}
			row, err := findSession(args[0])
			if err != nil {
				return err
			}
			if err := client.Do(http.MethodPost, "/v1/sessions/"+row.ID+"/pin", map[string]bool{"pinned": cmd == "pin"}, nil); err != nil {
				return err
			}
			fmt.Printf("%sned %s\n", cmd, row.Name)
			return nil
		})
	case "rename":
		err = withDaemonErr(func() error {
			if len(args) < 2 {
				return usageErr("rename SESSION NEW NAME")
			}
			row, err := findSession(args[0])
			if err != nil {
				return err
			}
			return client.Do(http.MethodPost, "/v1/sessions/"+row.ID+"/rename", map[string]string{"name": strings.Join(args[1:], " ")}, nil)
		})
	case "switch":
		err = withDaemonErr(func() error { return switchCmd(args) })
	case "diff":
		err = withDaemonErr(func() error {
			if len(args) == 0 {
				return usageErr("diff SESSION")
			}
			row, err := findSession(args[0])
			if err != nil {
				return err
			}
			var body struct {
				Diff string `json:"diff"`
			}
			if err := client.Do(http.MethodGet, "/v1/sessions/"+row.ID+"/diff", nil, &body); err != nil {
				return err
			}
			fmt.Print(body.Diff)
			return nil
		})
	case "ship":
		err = withDaemonErr(func() error { return shipCmd(args) })
	case "history":
		err = withDaemonErr(func() error { return historyCmd(args) })
	default:
		return 2
	}
	return exitFor(err)
}

func exitFor(err error) int {
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errUsage):
		return 2
	default:
		fmt.Fprintln(os.Stderr, client.FormatError(err))
		return 1
	}
}

func withDaemonErr(fn func() error) error {
	if err := ensureDaemon(); err != nil {
		return err
	}
	return fn()
}

func setConfig(pairs ...string) error {
	return withDaemonErr(func() error {
		for i := 0; i+1 < len(pairs); i += 2 {
			if err := client.Do(http.MethodPost, "/v1/settings", map[string]string{"key": pairs[i], "value": pairs[i+1]}, nil); err != nil {
				return err
			}
		}
		return nil
	})
}

func loadConfig() (config.Config, error) {
	var cfg config.Config
	err := client.Do(http.MethodGet, "/v1/settings", nil, &cfg)
	return cfg, err
}

// findSession resolves an id, an id prefix, or a unique name among open and
// closed sessions.
func findSession(ref string) (sessions.Row, error) {
	var open struct {
		Sessions []sessions.Row `json:"sessions"`
	}
	if err := client.Do(http.MethodGet, "/v1/sessions", nil, &open); err != nil {
		return sessions.Row{}, err
	}
	var closed struct {
		Sessions []store.Session `json:"sessions"`
	}
	_ = client.Do(http.MethodGet, "/v1/history", nil, &closed)
	all := open.Sessions
	for _, s := range closed.Sessions {
		all = append(all, sessions.Row{Session: s})
	}
	var matches []sessions.Row
	lower := strings.ToLower(ref)
	for _, row := range all {
		switch {
		case row.ID == ref:
			return row, nil
		case strings.HasPrefix(row.ID, ref), strings.EqualFold(row.Name, ref):
			matches = append(matches, row)
		}
	}
	if len(matches) == 0 {
		for _, row := range all {
			if strings.Contains(strings.ToLower(row.Name), lower) {
				matches = append(matches, row)
			}
		}
	}
	switch len(matches) {
	case 0:
		return sessions.Row{}, fmt.Errorf("no session matches %q", ref)
	case 1:
		return matches[0], nil
	default:
		var names []string
		for _, m := range matches {
			names = append(names, m.ID[:8]+" "+m.Name)
		}
		return sessions.Row{}, fmt.Errorf("%q matches several sessions: %s", ref, strings.Join(names, ", "))
	}
}

func sessionAction(cmd string, args []string) error {
	if len(args) == 0 {
		return usageErr(cmd + " SESSION")
	}
	row, err := findSession(args[0])
	if err != nil {
		return err
	}
	path := "/v1/sessions/" + row.ID + "/" + map[string]string{"kill": "kill", "close": "close", "rm": "remove", "retry": "retry"}[cmd]
	if cmd == "reopen" {
		path = "/v1/history/" + row.ID + "/reopen"
	}
	if err := client.Do(http.MethodPost, path, map[string]any{}, nil); err != nil {
		return err
	}
	fmt.Printf("%s %s\n", map[string]string{"kill": "stopped", "close": "closed", "rm": "removed", "retry": "restarted", "reopen": "reopened"}[cmd], row.Name)
	return nil
}

func switchCmd(args []string) error {
	if len(args) < 2 {
		return usageErr("switch SESSION MODEL [claude|grok]")
	}
	row, err := findSession(args[0])
	if err != nil {
		return err
	}
	body := map[string]any{"model": args[1], "tool": "auto"}
	if len(args) > 2 {
		body["tool"] = args[2]
	}
	err = client.Do(http.MethodPost, "/v1/sessions/"+row.ID+"/model", body, nil)
	var se *client.StatusError
	if errors.As(err, &se) && se.Code == http.StatusConflict {
		var conflict struct {
			Summary string `json:"summary"`
		}
		_ = json.Unmarshal([]byte(se.Body), &conflict)
		fmt.Println("Handoff summary for the new agent:")
		fmt.Println(conflict.Summary)
		if !confirm("Switch with this summary?") {
			return nil
		}
		body["confirm"] = true
		body["summary"] = conflict.Summary
		err = client.Do(http.MethodPost, "/v1/sessions/"+row.ID+"/model", body, nil)
	}
	if err != nil {
		return err
	}
	fmt.Printf("%s now runs %s\n", row.Name, args[1])
	return nil
}

func shipCmd(args []string) error {
	if len(args) == 0 {
		return usageErr("ship SESSION [-m TITLE] [--base BRANCH] [--yes] [--merge merge|squash|rebase]")
	}
	row, err := findSession(args[0])
	if err != nil {
		return err
	}
	title, mergeMethod, base := "", "", ""
	yes := false
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "-y", "--yes":
			yes = true
		case "--base":
			if i+1 >= len(args) {
				return usageErr("ship SESSION --base BRANCH")
			}
			i++
			base = args[i]
		case "-m", "--title":
			if i+1 >= len(args) {
				return usageErr("ship SESSION -m TITLE")
			}
			i++
			title = args[i]
		case "--merge":
			mergeMethod = "squash"
			if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
				mergeMethod = args[i]
			}
		}
	}
	body := ""
	if title == "" {
		var draft struct {
			Title string `json:"title"`
			Body  string `json:"body"`
		}
		fmt.Println("Drafting a title and description...")
		if err := client.Do(http.MethodPost, "/v1/sessions/"+row.ID+"/ship/text", map[string]any{}, &draft); err != nil {
			return err
		}
		title, body = draft.Title, draft.Body
		fmt.Printf("\n%s\n\n%s\n\n", title, body)
		if err := confirmShip(yes, term.IsTerminal(int(os.Stdin.Fd())), func() bool { return confirm("Commit, push, and open this pull request?") }); err != nil {
			if errors.Is(err, errShipDeclined) {
				return nil
			}
			return err
		}
	}
	var res struct {
		PR struct {
			Number int    `json:"number"`
			URL    string `json:"url"`
		} `json:"pr"`
	}
	if err := client.Do(http.MethodPost, "/v1/sessions/"+row.ID+"/ship", map[string]any{"commit": true, "push": true, "open_pr": true, "title": title, "body": body, "message": title, "base": base}, &res); err != nil {
		return err
	}
	if res.PR.URL != "" {
		fmt.Println(res.PR.URL)
	}
	if mergeMethod != "" {
		if err := client.Do(http.MethodPost, "/v1/sessions/"+row.ID+"/merge", map[string]any{"method": mergeMethod, "number": res.PR.Number}, nil); err != nil {
			return err
		}
		fmt.Println("merged")
	}
	return nil
}

var errShipDeclined = errors.New("cancelled")

// confirmShip decides whether a drafted pull request goes ahead: --yes says
// so, a terminal asks, and anything else is an error rather than a silent no-op.
func confirmShip(yes, tty bool, ask func() bool) error {
	switch {
	case yes:
		return nil
	case !tty:
		return errors.New("no terminal to confirm the drafted pull request: pass -m TITLE to set the title or --yes to use the draft")
	case !ask():
		return errShipDeclined
	}
	return nil
}

func historyCmd(args []string) error {
	var body struct {
		Sessions []store.Session `json:"sessions"`
	}
	if err := client.Do(http.MethodGet, "/v1/history", nil, &body); err != nil {
		return err
	}
	q := strings.ToLower(strings.Join(args, " "))
	w := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	n := 0
	for _, s := range body.Sessions {
		projects := store.JoinProjects(s.RepoNames())
		if q != "" && !strings.Contains(strings.ToLower(s.Name+" "+projects+" "+s.Prompt), q) {
			continue
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", s.ID[:8], s.Name, projects, s.Tool, s.StartedAt.Format("Jan 2 15:04"))
		n++
	}
	_ = w.Flush()
	if n == 0 {
		fmt.Println("No closed sessions.")
	}
	return nil
}

func statusCmd() error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	repo := cfg.ActiveRepo
	if repo == "" {
		repo = "(none)"
	}
	model := cfg.Model
	if model == "" {
		model = "(tool default)"
	}
	fmt.Printf("model  %s\nrepo   %s\n", model, repo)
	return nil
}

func modelsCmd(args []string) error {
	path := "/v1/models"
	method := http.MethodGet
	var filter []string
	for _, a := range args {
		if a == "--refresh" {
			path, method = "/v1/models/refresh", http.MethodPost
			continue
		}
		filter = append(filter, strings.ToLower(a))
	}
	var body struct {
		Models []agents.Model `json:"models"`
	}
	if err := client.Do(method, path, nil, &body); err != nil {
		return err
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	for _, m := range body.Models {
		hay := strings.ToLower(m.ID + " " + m.Tool)
		skip := false
		for _, f := range filter {
			if !strings.Contains(hay, f) {
				skip = true
			}
		}
		if skip {
			continue
		}
		def := ""
		if m.Default {
			def = "default"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\n", m.Tool, m.ID, def)
	}
	return w.Flush()
}

func usageCmd(args []string) error {
	var rep usage.MonthReport
	if err := client.Do(http.MethodGet, "/v1/budget", nil, &rep); err != nil {
		return err
	}
	return renderUsage(os.Stdout, rep, hasFlag(args, "--json"))
}

func humanTokens(n int64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 10_000:
		return fmt.Sprintf("%.0fk", float64(n)/1e3)
	default:
		return strconv.FormatInt(n, 10)
	}
}

func configCmd(args []string) error {
	if len(args) == 0 || args[0] == "show" {
		return withDaemonErr(func() error { return printJSON("GET", "/v1/settings", nil) })
	}
	switch args[0] {
	case "path":
		fmt.Println(paths.DB())
		return nil
	case "get":
		if len(args) < 2 {
			return usageErr("config get KEY")
		}
		return withDaemonErr(func() error {
			cfg, err := loadConfig()
			if err != nil {
				return err
			}
			v, err := config.GetKey(cfg, args[1])
			if err != nil {
				return err
			}
			fmt.Println(v)
			return nil
		})
	case "set":
		if len(args) < 3 {
			return usageErr("config set KEY VALUE   (KEY may be monthly_budget.claude)")
		}
		return setConfig(args[1], strings.Join(args[2:], " "))
	case "edit":
		return withDaemonErr(editConfig)
	default:
		return usageErr("config show|get KEY|set KEY VALUE|edit|path")
	}
}

// editConfig opens the settings as JSON in $EDITOR and saves the fields that
// changed.
func editConfig() error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	before, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding the settings for the editor: %w", err)
	}
	f, err := os.CreateTemp("", "guild-settings-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(before); err != nil {
		_ = f.Close() // the write error is the one worth reporting
		return fmt.Errorf("writing the settings for the editor: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("writing the settings for the editor: %w", err)
	}
	editor := os.Getenv("VISUAL")
	if editor == "" {
		editor = os.Getenv("EDITOR")
	}
	if editor == "" {
		editor = "vi"
	}
	parts := append(strings.Fields(editor), f.Name())
	cmd := exec.Command(parts[0], parts[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return err
	}
	after, err := os.ReadFile(f.Name())
	if err != nil {
		return err
	}
	var old, next map[string]json.RawMessage
	_ = json.Unmarshal(before, &old)
	if err := json.Unmarshal(after, &next); err != nil {
		return fmt.Errorf("the file is not valid JSON: %w", err)
	}
	keys := make([]string, 0, len(next))
	for k := range next {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	changed := 0
	for _, k := range keys {
		if string(compact(old[k])) == string(compact(next[k])) {
			continue
		}
		if err := client.Do(http.MethodPost, "/v1/settings", map[string]string{"key": k, "value": string(next[k])}, nil); err != nil {
			return fmt.Errorf("%s: %w", k, err)
		}
		changed++
	}
	fmt.Printf("saved %d setting(s)\n", changed)
	return nil
}

func compact(raw json.RawMessage) []byte {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return raw
	}
	out, _ := json.Marshal(v)
	return out
}

func repoCmd(args []string) error {
	if len(args) == 0 || args[0] == "ls" {
		return withDaemonErr(func() error {
			var body struct {
				Repos  []config.Repo `json:"repos"`
				Active string        `json:"active"`
			}
			if err := client.Do(http.MethodGet, "/v1/repos", nil, &body); err != nil {
				return err
			}
			if len(body.Repos) == 0 {
				fmt.Println("No repos. Use guild repo add PATH, or set repos_dir.")
				return nil
			}
			w := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
			for _, r := range body.Repos {
				mark := " "
				if r.Name == body.Active {
					mark = "*"
				}
				label := r.Name
				if r.Title != "" {
					label = r.Name + " (" + r.Title + ")"
				}
				fmt.Fprintf(w, "%s %s\t%s\n", mark, label, r.Path)
			}
			return w.Flush()
		})
	}
	switch args[0] {
	case "add":
		if len(args) < 2 {
			return usageErr("repo add PATH [NAME]")
		}
		abs, err := filepath.Abs(args[1])
		if err != nil {
			return err
		}
		name := ""
		if len(args) > 2 {
			name = args[2]
		}
		return withDaemonErr(func() error {
			return printJSON("POST", "/v1/repos", map[string]string{"path": abs, "name": name})
		})
	case "clone":
		if len(args) < 2 {
			return usageErr("repo clone URL [NAME]")
		}
		body := map[string]string{"url": args[1]}
		if len(args) > 2 {
			body["name"] = args[2]
		}
		return withDaemonErr(func() error { return printJSON("POST", "/v1/repos", body) })
	case "rm":
		if len(args) < 2 {
			return usageErr("repo rm NAME")
		}
		return withDaemonErr(func() error {
			return client.Do(http.MethodDelete, "/v1/repos/"+url.PathEscape(args[1]), nil, nil)
		})
	case "rename":
		if len(args) == 3 && args[2] == "--clear" {
			return withDaemonErr(func() error {
				return printJSON("PATCH", "/v1/repos/"+url.PathEscape(args[1]), map[string]string{"title": ""})
			})
		}
		if len(args) < 3 {
			return usageErr("repo rename NAME TITLE | repo rename NAME --clear")
		}
		title := strings.Join(args[2:], " ")
		return withDaemonErr(func() error {
			return printJSON("PATCH", "/v1/repos/"+url.PathEscape(args[1]), map[string]string{"title": title})
		})
	case "deploy":
		return repoDeploy(args[1:])
	case "use":
		return repoUse(args[1:])
	default:
		return usageErr("repo ls|add PATH [NAME]|clone URL [NAME]|rename NAME TITLE|deploy NAME WORKFLOW|rm NAME|use NAME|--none")
	}
}

// repoDeploy sets the GitHub Actions workflow that deploys a repo, or clears it with a lone --clear.
// Any other word starting with -- is refused, so a mistyped flag never becomes part of the name.
func repoDeploy(args []string) error {
	var workflow string
	switch {
	case len(args) == 2 && args[1] == "--clear":
	case len(args) >= 2 && !slices.ContainsFunc(args[1:], func(w string) bool { return strings.HasPrefix(w, "--") }):
		workflow = strings.Join(args[1:], " ")
	default:
		return usageErr("repo deploy NAME WORKFLOW | repo deploy NAME --clear")
	}
	return withDaemonErr(func() error {
		return printJSON("PATCH", "/v1/repos/"+url.PathEscape(args[0])+"/deploy", map[string]string{"workflow": workflow})
	})
}

// repoUse sets the current repo after checking NAME against the known repos.
// With no argument it prints the current one; --none (or an empty string)
// clears it so new sessions ask or run without a repo.
func repoUse(args []string) error {
	return withDaemonErr(func() error {
		var body struct {
			Repos  []config.Repo `json:"repos"`
			Active string        `json:"active"`
		}
		if err := client.Do(http.MethodGet, "/v1/repos", nil, &body); err != nil {
			return err
		}
		if len(args) == 0 {
			if body.Active == "" {
				fmt.Println("No current repo. Pick one with: guild repo use NAME (see guild repo ls)")
			} else {
				fmt.Println(body.Active)
			}
			return nil
		}
		name := args[0]
		if name == "--none" || name == "--clear" || name == "" {
			if err := client.Do(http.MethodPost, "/v1/settings", map[string]string{"key": "active_repo", "value": ""}, nil); err != nil {
				return err
			}
			fmt.Println("Cleared the current repo.")
			return nil
		}
		names := make([]string, 0, len(body.Repos))
		for _, r := range body.Repos {
			if r.Name == name {
				if err := client.Do(http.MethodPost, "/v1/settings", map[string]string{"key": "active_repo", "value": name}, nil); err != nil {
					return err
				}
				fmt.Println("Current repo:", name)
				return nil
			}
			names = append(names, r.Name)
		}
		hint := "see guild repo ls"
		if len(names) == 0 {
			hint = "no repos yet: guild repo add PATH"
		} else if near := nearestName(name, names); near != "" {
			hint = fmt.Sprintf("did you mean %q? see guild repo ls", near)
		}
		return fmt.Errorf("unknown repo %q (%s)", name, hint)
	})
}

func nearestName(want string, names []string) string {
	want = strings.ToLower(want)
	for _, n := range names {
		l := strings.ToLower(n)
		if l == want || strings.HasPrefix(l, want) || strings.Contains(l, want) {
			return n
		}
	}
	return ""
}

func worktreesCmd(args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "prune":
			return client.Do(http.MethodPost, "/v1/worktrees/prune", map[string]any{}, nil)
		case "rm":
			if len(args) < 2 {
				return usageErr("worktrees rm PATH [--force]")
			}
			abs, _ := filepath.Abs(args[1])
			return client.Do(http.MethodPost, "/v1/worktrees/remove", map[string]any{"path": abs, "force": hasFlag(args, "--force")}, nil)
		case "ls":
		default:
			return usageErr("worktrees [ls|prune|rm PATH]")
		}
	}
	var body struct {
		Worktrees []struct {
			Path    string `json:"path"`
			Repo    string `json:"repo"`
			Session string `json:"session"`
		} `json:"worktrees"`
	}
	if err := client.Do(http.MethodGet, "/v1/worktrees", nil, &body); err != nil {
		return err
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	for _, wt := range body.Worktrees {
		fmt.Fprintf(w, "%s\t%s\t%s\n", wt.Repo, wt.Path, wt.Session)
	}
	return w.Flush()
}

func toolsCmd(args []string) error {
	if len(args) > 0 && (args[0] == "list" || args[0] == "ls") {
		args = nil
	}
	if len(args) > 0 {
		switch args[0] {
		case "check":
			if len(args) < 2 {
				return usageErr("tools check claude|grok")
			}
			return printJSON("POST", "/v1/tools/check", map[string]string{"tool": args[1]})
		case "add", "remove":
			if len(args) < 2 {
				return usageErr("tools " + args[0] + " claude|grok")
			}
			if args[1] != agents.Claude && args[1] != agents.Grok {
				return usageErr("tools " + args[0] + " claude|grok")
			}
			cfg, err := loadConfig()
			if err != nil {
				return err
			}
			set := map[string]bool{}
			for _, t := range cfg.Tools {
				set[t] = true
			}
			set[args[1]] = args[0] == "add"
			var list []string
			for _, t := range []string{agents.Claude, agents.Grok} {
				if set[t] {
					list = append(list, t)
				}
			}
			raw, _ := json.Marshal(list)
			if list == nil {
				raw = []byte("[]")
			}
			return client.Do(http.MethodPost, "/v1/settings", map[string]string{"key": "tools", "value": string(raw)}, nil)
		default:
			return usageErr("tools [list|check|add|remove claude|grok]")
		}
	}
	var body struct {
		Tools []struct {
			Name string `json:"name"`
			Path string `json:"path"`
			Auth bool   `json:"authenticated"`
			Err  string `json:"error"`
		} `json:"tools"`
		Enabled []string `json:"enabled"`
	}
	if err := client.Do(http.MethodGet, "/v1/tools", nil, &body); err != nil {
		return err
	}
	enabled := map[string]bool{}
	for _, t := range body.Enabled {
		enabled[t] = true
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	for _, t := range body.Tools {
		state := "signed in"
		switch {
		case t.Err != "":
			state = "not found"
		case !t.Auth:
			state = "signed out"
		}
		on := ""
		if enabled[t.Name] {
			on = "enabled"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", t.Name, state, on, t.Path)
	}
	return w.Flush()
}

func printMeetings(out io.Writer, ms []store.Meeting) error {
	if len(ms) == 0 {
		fmt.Fprintln(out, "no meetings")
		return nil
	}
	w := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
	fmt.Fprintln(w, "start\tend\ttitle\tkind\tcategory\trepo\tid")
	for _, m := range ms {
		repo := m.Repo
		if repo == "" {
			repo = "-"
		}
		kind, category := m.Kind, m.Category
		if kind == "" {
			kind = "meeting"
		}
		if category == "" {
			category = "-"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", m.Start.Local().Format("2006-01-02 15:04"), m.End.Local().Format("15:04"), m.Title, kind, category, repo, m.ID)
	}
	return w.Flush()
}

func meetingsCmd(args []string) error {
	if len(args) == 0 || args[0] == "ls" || args[0] == "--json" {
		if hasFlag(args, "--json") {
			return withDaemonErr(func() error { return printJSON("GET", "/v1/meetings", nil) })
		}
		return withDaemonErr(func() error {
			var out struct {
				Meetings []store.Meeting `json:"meetings"`
			}
			if err := client.Do(http.MethodGet, "/v1/meetings", nil, &out); err != nil {
				return err
			}
			return printMeetings(os.Stdout, out.Meetings)
		})
	}
	switch args[0] {
	case "clear":
		return withDaemonErr(func() error { return client.Do(http.MethodDelete, "/v1/meetings", nil, nil) })
	case "import":
		if len(args) < 2 {
			return usageErr("meetings import FILE.json")
		}
		raw, err := os.ReadFile(args[1])
		if err != nil {
			return err
		}
		var meetings []store.Meeting
		if err := json.Unmarshal(raw, &meetings); err != nil {
			var wrapped struct {
				Meetings []store.Meeting `json:"meetings"`
			}
			if json.Unmarshal(raw, &wrapped) != nil {
				return fmt.Errorf("expected a JSON list of meetings: %w", err)
			}
			meetings = wrapped.Meetings
		}
		return withDaemonErr(func() error {
			var out struct {
				Imported int `json:"imported"`
			}
			if err := client.Do(http.MethodPost, "/v1/meetings", map[string]any{"meetings": meetings}, &out); err != nil {
				return err
			}
			fmt.Printf("imported %d meetings\n", out.Imported)
			return nil
		})
	default:
		return usageErr("meetings ls|import FILE|clear")
	}
}

func issueCmd(cmd string, args []string) error {
	kind := "bug"
	if cmd == "feedback" {
		kind = "feature"
	}
	var titleWords []string
	body := ""
	var images []string
	useTemplate := false
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--feature", "--idea":
			kind = "feature"
		case "--bug":
			kind = "bug"
		case "-m", "--body":
			if i+1 >= len(args) {
				return usageErr("issue TITLE -m BODY")
			}
			i++
			body = args[i]
		case "--template":
			useTemplate = true
		case "--image":
			if i+1 >= len(args) {
				return usageErr("issue TITLE --image FILE")
			}
			i++
			abs, err := filepath.Abs(args[i])
			if err != nil {
				abs = args[i]
			}
			images = append(images, abs)
		default:
			titleWords = append(titleWords, args[i])
		}
	}
	title := strings.Join(titleWords, " ")
	in := bufio.NewReader(os.Stdin)
	interactive := term.IsTerminal(int(os.Stdin.Fd()))
	if title == "" {
		if !interactive {
			return usageErr("issue [--bug|--feature] TITLE [-m BODY]")
		}
		fmt.Print("Title: ")
		line, _ := in.ReadString('\n')
		title = strings.TrimSpace(line)
		if title == "" {
			return fmt.Errorf("an issue needs a title")
		}
	}
	if body == "" && !useTemplate {
		if interactive {
			fmt.Println("Details (finish with an empty line):")
		}
		var lines []string
		for {
			line, err := in.ReadString('\n')
			line = strings.TrimRight(line, "\r\n")
			if interactive && line == "" {
				break
			}
			if line != "" || len(lines) > 0 {
				lines = append(lines, line)
			}
			if err != nil {
				break
			}
		}
		body = strings.TrimSpace(strings.Join(lines, "\n"))
	}
	if body == "" && !useTemplate {
		return fmt.Errorf("an issue needs details: pass -m BODY, type them at the prompt, or use --template")
	}
	prompt := fmt.Sprintf("File this %s as %q?", kind, title)
	if len(images) > 0 {
		prompt = fmt.Sprintf("File this %s as %q and upload %d image(s) to the repo's feedback-attachments release?", kind, title, len(images))
	}
	if interactive && !confirm(prompt) {
		return nil
	}
	var out issues.Result
	req := issues.Request{Kind: kind, Title: title, Body: body, IncludeEnv: true, Images: images}
	if body == "" {
		req.Template = kind
	}
	if err := client.Do(http.MethodPost, "/v1/issues", req, &out); err != nil {
		return err
	}
	fmt.Println(out.URL)
	for _, u := range out.Uploaded {
		fmt.Println("uploaded:", u)
	}
	if out.Warning != "" {
		fmt.Fprintln(os.Stderr, "warning:", out.Warning)
		for _, p := range out.Images {
			fmt.Fprintln(os.Stderr, "saved locally:", p)
		}
	}
	return nil
}

func promptsCmd(args []string) error {
	if len(args) == 0 || args[0] == "ls" {
		var body struct {
			Prompts []store.Prompt `json:"prompts"`
		}
		if err := client.Do(http.MethodGet, "/v1/prompts", nil, &body); err != nil {
			return err
		}
		for _, p := range body.Prompts {
			fmt.Printf("%s  %s\n    %s\n", p.ID[:8], p.Title, firstLine(p.Body))
		}
		return nil
	}
	switch args[0] {
	case "add":
		if len(args) < 3 {
			return usageErr("prompts add NAME TEXT...")
		}
		return client.Do(http.MethodPost, "/v1/prompts", store.Prompt{Title: args[1], Body: strings.Join(args[2:], " ")}, nil)
	case "rm":
		if len(args) < 2 {
			return usageErr("prompts rm ID")
		}
		id, err := resolveID("/v1/prompts", "prompts", args[1])
		if err != nil {
			return err
		}
		return client.Do(http.MethodDelete, "/v1/prompts/"+id, nil, nil)
	default:
		return usageErr("prompts ls|add NAME TEXT|rm ID")
	}
}

// pinMark prefixes pinned session names in listings.
func pinMark(pinned bool) string {
	if pinned {
		return "📌 "
	}
	return ""
}

type todoRow struct {
	store.Todo
	Link *struct {
		Name          string `json:"name"`
		Status        string `json:"status"`
		Branch        string `json:"branch"`
		PRNumber      int    `json:"pr_number"`
		PRURL         string `json:"pr_url"`
		PRState       string `json:"pr_state"`
		Commit        string `json:"commit"`
		CommitSubject string `json:"commit_subject"`
	} `json:"link"`
}

func todosCmd(args []string) error {
	repo := ""
	if cfg, err := loadConfig(); err == nil {
		repo = cfg.ActiveRepo
	}
	// --repo NAME picks a repo for this command; --all lists every repo's to-dos.
	// --tag NAME (repeatable) filters ls and labels add.
	var rest, tagFlags []string
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--tag" && i+1 < len(args):
			tagFlags = append(tagFlags, args[i+1])
			i++
		case args[i] == "--all":
			repo = ""
		case args[i] == "--repo" && i+1 < len(args):
			repo = args[i+1]
			i++
		default:
			rest = append(rest, args[i])
		}
	}
	args = rest
	listPath := "/v1/todos?repo=" + url.QueryEscape(repo)
	lsPath := listPath
	if len(tagFlags) > 0 {
		lsPath += "&tag=" + url.QueryEscape(tagFlags[0])
	}
	if len(args) > 0 && args[0] == "tags" {
		var body struct {
			Tags []store.TagCount `json:"tags"`
		}
		if err := client.Do(http.MethodGet, "/v1/todos/tags", nil, &body); err != nil {
			return err
		}
		if len(body.Tags) == 0 {
			fmt.Println("No tags yet. Add one with: guild todos tag ID NAME")
		}
		for _, t := range body.Tags {
			fmt.Printf("%-20s %d\n", t.Name, t.Count)
		}
		return nil
	}
	if len(args) == 0 || args[0] == "ls" {
		var body struct {
			Todos []todoRow `json:"todos"`
		}
		if err := client.Do(http.MethodGet, lsPath, nil, &body); err != nil {
			return err
		}
		if len(body.Todos) == 0 {
			fmt.Println("No to-dos.")
		}
		for _, t := range body.Todos {
			box := "[ ]"
			if t.Done {
				box = "[x]"
			}
			pri := ""
			if t.Priority > 0 && !t.Done {
				pri = " " + strings.Repeat("!", t.Priority)
			}
			where := ""
			if repo == "" && t.Repo != "" {
				where = " [" + t.Repo + "]"
			}
			for _, tag := range t.Tags {
				where += " #" + strings.ReplaceAll(tag, " ", "-")
			}
			fmt.Printf("%s %s%s %s%s\n", t.ID[:8], box, pri, t.Title, where)
			if l := t.Link; l != nil {
				line := "      " + l.Name + " (" + l.Status + ")"
				if l.PRNumber > 0 {
					line += fmt.Sprintf(" · PR #%d %s", l.PRNumber, strings.ToLower(l.PRState))
				}
				if l.Commit != "" {
					line += " · " + l.Commit + " " + l.CommitSubject
				}
				fmt.Println(line)
			}
		}
		return nil
	}
	need := func(n int, usage string) error {
		if len(args) < n {
			return usageErr("todos " + usage)
		}
		return nil
	}
	change := func(id string, body map[string]any) error {
		return client.Do(http.MethodPost, "/v1/todos/"+id, body, nil)
	}
	switch args[0] {
	case "add":
		if err := need(2, "add TEXT..."); err != nil {
			return err
		}
		return client.Do(http.MethodPost, "/v1/todos", store.Todo{Title: strings.Join(args[1:], " "), Repo: repo, Tags: tagFlags}, nil)
	case "tag":
		// tag ID NAME... adds; a leading - removes (tag ID -NAME).
		if err := need(3, "tag ID NAME... (prefix a name with - to remove it)"); err != nil {
			return err
		}
		var body struct {
			Todos []store.Todo `json:"todos"`
		}
		if err := client.Do(http.MethodGet, "/v1/todos", nil, &body); err != nil {
			return err
		}
		for _, t := range body.Todos {
			if !strings.HasPrefix(t.ID, args[1]) {
				continue
			}
			tags := t.Tags
			for _, name := range args[2:] {
				if rm, ok := strings.CutPrefix(name, "-"); ok && rm != "" {
					var kept []string
					for _, have := range tags {
						if !strings.EqualFold(have, rm) {
							kept = append(kept, have)
						}
					}
					tags = kept
				} else {
					tags = append(tags, name)
				}
			}
			return change(t.ID, map[string]any{"tags": store.NormalizeTags(tags)})
		}
		return fmt.Errorf("no to-do %s", args[1])
	case "done", "undo", "run", "issue", "pri", "link", "prompt":
		usage := map[string]string{"done": "done ID", "undo": "undo ID", "run": "run ID", "issue": "issue ID", "pri": "pri ID 0-3", "link": "link ID SESSION", "prompt": "prompt ID TEXT..."}[args[0]]
		min := 2
		if args[0] == "pri" || args[0] == "link" || args[0] == "prompt" {
			min = 3
		}
		if err := need(min, usage); err != nil {
			return err
		}
		id, err := resolveID(listPath, "todos", args[1])
		if err != nil {
			return err
		}
		switch args[0] {
		case "done", "undo":
			return change(id, map[string]any{"done": args[0] == "done"})
		case "pri":
			n, err := strconv.Atoi(args[2])
			if err != nil || n < 0 || n > 3 {
				return usageErr("todos pri ID 0-3")
			}
			return change(id, map[string]any{"priority": n})
		case "prompt":
			return change(id, map[string]any{"prompt": strings.Join(args[2:], " ")})
		case "link":
			row, err := findSession(args[2])
			if err != nil {
				return err
			}
			return change(id, map[string]any{"session_id": row.ID})
		case "issue":
			var td store.Todo
			if err := client.Do(http.MethodPost, "/v1/todos/"+id+"/issue", nil, &td); err != nil {
				return err
			}
			fmt.Printf("created GitHub issue #%d: %s\n", td.IssueNumber, td.IssueURL)
			return nil
		default: // run
			var row sessions.Row
			if err := client.Do(http.MethodPost, "/v1/todos/"+id+"/run", map[string]any{}, &row); err != nil {
				return err
			}
			fmt.Printf("started %s (%s)\n", row.Name, row.ID[:8])
			return nil
		}
	case "rm":
		if err := need(2, "rm ID"); err != nil {
			return err
		}
		id, err := resolveID(listPath, "todos", args[1])
		if err != nil {
			return err
		}
		return client.Do(http.MethodDelete, "/v1/todos/"+id, nil, nil)
	default:
		return usageErr("todos [--repo NAME|--all|--tag NAME] ls|tags|add TEXT|tag ID NAME|done ID|undo ID|rm ID|run ID|issue ID|pri ID 0-3|link ID SESSION|prompt ID TEXT")
	}
}

// resolveID expands an id prefix from a list endpoint.
func resolveID(path, key, prefix string) (string, error) {
	var body map[string][]struct {
		ID string `json:"id"`
	}
	if err := client.Do(http.MethodGet, path, nil, &body); err != nil {
		return "", err
	}
	for _, item := range body[key] {
		if strings.HasPrefix(item.ID, prefix) {
			return item.ID, nil
		}
	}
	return "", fmt.Errorf("no item %s", prefix)
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func hasFlag(args []string, flag string) bool {
	for _, a := range args {
		if a == flag {
			return true
		}
	}
	return false
}

func confirm(question string) bool {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return false
	}
	fmt.Print(question + " [y/N] ")
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true
	}
	return false
}

func printJSON(method, path string, body any) error {
	var out any
	if err := client.Do(method, path, body, &out); err != nil {
		return err
	}
	return dumpJSON(out)
}

func dumpJSON(v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(raw))
	return nil
}
