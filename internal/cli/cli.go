// Package cli is the guild command line.
package cli

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/nickreck/guild/internal/agents"
	"github.com/nickreck/guild/internal/client"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/daemon"
	"github.com/nickreck/guild/internal/events"
	"github.com/nickreck/guild/internal/gitx"
	"github.com/nickreck/guild/internal/hooks"
	"github.com/nickreck/guild/internal/ipc"
	"github.com/nickreck/guild/internal/memory"
	"github.com/nickreck/guild/internal/paths"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/setup"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/update"
	"github.com/nickreck/guild/internal/version"

	"golang.org/x/term"
)

// Run executes one invocation.
func Run(args []string) int {
	if len(args) == 0 {
		return openApp()
	}
	firstRun(args)
	switch args[0] {
	case "version", "--version", "-V":
		fmt.Println("guild " + version.Version)
		return 0
	case "help", "--help", "-h":
		fmt.Println(helpText)
		return 0
	case "daemon":
		if err := daemon.Run(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	case "mcp":
		return mcp()
	case "work-mcp":
		return workMCP()
	case "hook":
		return hook(args[1:])
	case "statusline":
		hooks.Statusline(os.Stdin, os.Stdout)
		return 0
	case "api-schema":
		os.Stdout.Write(daemon.OpenAPI())
		fmt.Println()
		return 0
	case "setup":
		return setupCmd(args[1:])
	case "doctor":
		return withDaemon(func() error {
			var body struct {
				Report string `json:"report"`
			}
			if err := client.Do(http.MethodGet, "/v1/doctor", nil, &body); err != nil {
				return err
			}
			fmt.Print(body.Report)
			return nil
		})
	case "app":
		return openApp()
	case "quit":
		return quitCmd(args[1:])
	case "ls":
		return ls(args[1:])
	case "new":
		return newSession(args[1:])
	case "update":
		return updateCmd(args[1:])
	case "shell":
		return shell()
	default:
		if code := dispatch(args[0], args[1:]); code != 2 || isCommand(args[0]) {
			return code
		}
		return oneShot(args)
	}
}

func isCommand(name string) bool {
	switch name {
	case "usage", "budget", "analytics", "timesheet", "config", "models", "model", "status",
		"repo", "worktrees", "tools", "meetings", "memory", "issue", "feedback", "bug", "prompts",
		"todos", "todo", "attach", "open", "kill", "close", "rm", "retry", "reopen", "rename", "pin", "unpin",
		"switch", "diff", "ship", "history", "cost", "session", "work", "link", "skill", "skills":
		return true
	}
	return false
}

func updateCmd(args []string) int {
	if hasFlag(args, "--check") {
		fmt.Println(update.CheckNow().Message) // asked for, so not from the cache
		return 0
	}
	argv := update.Argv()
	fmt.Println(strings.Join(argv, " "))
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdout, cmd.Stderr, cmd.Stdin = os.Stdout, os.Stderr, os.Stdin
	if err := cmd.Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if exe, err := memory.StableExe(); err != nil {
		fmt.Fprintln(os.Stderr, "memory wire:", err)
	} else if wired, err := wireGlobal(exe); err != nil {
		fmt.Fprintln(os.Stderr, "memory wire:", err)
	} else if !wired {
		fmt.Println(previewWireNote)
	}
	if client.Healthy() {
		_ = client.Do(http.MethodPost, "/v1/quit", map[string]any{}, nil)
		fmt.Println("Restarted the daemon. Reopen the app to load the new version.")
	}
	return 0
}

// quitCmd stops the daemon now, when no session is busy, or cancels a
// scheduled quit. It never starts a daemon just to stop it.
func quitCmd(args []string) int {
	when := "now"
	for _, a := range args {
		switch a {
		case "--when-idle":
			when = "idle"
		case "--cancel":
			when = "cancel"
		default:
			fmt.Fprintln(os.Stderr, "usage: guild quit [--when-idle|--cancel]")
			return 2
		}
	}
	if !client.Healthy() {
		fmt.Println("The daemon is not running.")
		return 0
	}
	var reply struct {
		Pending bool `json:"pending"`
		Busy    int  `json:"busy"`
	}
	if err := client.Do(http.MethodPost, "/v1/quit", map[string]any{"when": when}, &reply); err != nil {
		fmt.Fprintln(os.Stderr, client.FormatError(err))
		return 1
	}
	switch {
	case when == "cancel":
		fmt.Println("The daemon will keep running.")
	case reply.Pending:
		what := fmt.Sprintf("%d sessions finish", reply.Busy)
		if reply.Busy == 1 {
			what = "1 session finishes"
		}
		fmt.Printf("The daemon will quit when %s. Cancel with guild quit --cancel.\n", what)
	}
	return 0
}

func withDaemon(fn func() error) int {
	if err := ensureDaemon(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if err := fn(); err != nil {
		fmt.Fprintln(os.Stderr, client.FormatError(err))
		return 1
	}
	return 0
}

func ensureDaemon() error {
	if err := ipc.CheckPath(paths.Socket()); err != nil {
		return err
	}
	if client.Healthy() {
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "daemon")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	for i := 0; i < 50; i++ {
		if client.Healthy() {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("daemon did not start")
}

func openApp() int {
	candidates := []string{"/Applications/Guild.app"}
	if exe, err := os.Executable(); err == nil {
		if app := bundleContaining(exe); app != "" {
			candidates = append([]string{app}, candidates...)
		}
	}
	for _, app := range candidates {
		if st, err := os.Stat(app); err == nil && st.IsDir() {
			cmd := exec.Command("open", app)
			cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
			if err := cmd.Run(); err == nil {
				return 0
			}
		}
	}
	fmt.Fprintln(os.Stderr, "Guild is not installed. Run brew install --cask nickreck/guild/guild, then guild setup.")
	return 1
}

const previewWireNote = "This is a preview build: it leaves the hooks and MCP entries in ~/.claude and ~/.grok to the installed Guild, so nothing is left behind when the preview is removed."

// wireGlobal installs the global hooks and MCP entries for exe. A preview
// build installs nothing: its sessions get per-session hook settings, and the
// installed app's global hooks already reach the preview's daemon through the
// GUILD_HOME its sessions inherit. wired is false when it skipped.
func wireGlobal(exe string) (wired bool, err error) {
	if memory.IsPreview(exe) {
		return false, nil
	}
	return true, memory.Wire(exe)
}

func bundleContaining(exe string) string {
	lower := strings.ToLower(exe)
	for _, suffix := range []string{"/contents/macos/guild-cli", "/contents/macos/guild"} {
		if strings.HasSuffix(lower, suffix) {
			// The prefix already ends in the bundle's ".app" directory.
			return exe[:len(exe)-len(suffix)]
		}
	}
	return ""
}

func ls(args []string) int {
	watch, asJSON := hasFlag(args, "--watch") || hasFlag(args, "-w"), hasFlag(args, "--json")
	if hasFlag(args, "--history") || hasFlag(args, "-a") {
		return withDaemon(func() error {
			if asJSON {
				return printJSON("GET", "/v1/history", nil)
			}
			return historyCmd(nil)
		})
	}
	printList := func() error {
		var body struct {
			Sessions []sessions.Row `json:"sessions"`
		}
		if err := client.Do(http.MethodGet, "/v1/sessions", nil, &body); err != nil {
			return err
		}
		if asJSON {
			return dumpJSON(body.Sessions)
		}
		if watch {
			fmt.Print("\x1b[H\x1b[2J")
		}
		if len(body.Sessions) == 0 {
			fmt.Println("No sessions yet. guild new starts one.")
			return nil
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
		for _, row := range body.Sessions {
			fmt.Fprintf(w, "%s %s\t%s\t%s\t%s\t%s\t%s\n", mark(row.Status), row.ID[:8], pinMark(row.Pinned)+row.Name, store.JoinProjects(row.RepoNames()), row.Tool+" "+row.Model, row.Status, row.Git.Summary)
		}
		return w.Flush()
	}
	if !watch || asJSON {
		return withDaemon(printList)
	}
	return withDaemon(func() error {
		if err := printList(); err != nil {
			return err
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		return client.Events(ctx, func(ev events.Event) {
			if ev.Type == "session" {
				_ = printList()
			}
		})
	})
}

func mark(status string) string {
	switch status {
	case sessions.StatusWorking:
		return "●"
	case sessions.StatusWaiting, sessions.StatusApproval:
		return "○"
	case sessions.StatusFinished:
		return "✓"
	default:
		return "·"
	}
}

// newArgs is what `guild new` was asked for.
type newArgs struct {
	req             sessions.CreateRequest
	detach, compare bool
	quick, readOnly bool
	attach          []string
}

const newUsage = "new [-r repo] [-b branch] [--base ref] [-m model] [-t claude|grok|auto] [-n name] [--no-repo] [--no-worktree] [--read-only] [--compare] [--default] [-d] [--quick [--attach file ...]] [prompt]"

// parseNewArgs reads the arguments of `guild new`. A quick session is a background chat session
// with the quick role; its attachments are files named with --attach.
func parseNewArgs(args []string) (newArgs, error) {
	// The command line attaches the agent's own terminal, so it never gets the chat view.
	out := newArgs{req: sessions.CreateRequest{NewBranch: true, Mode: sessions.ModeTerminal}}
	req := &out.req
	for i := 0; i < len(args); i++ {
		flag := args[i]
		take := func() (string, bool) {
			if i+1 >= len(args) {
				return "", false
			}
			i++
			return args[i], true
		}
		var ok = true
		switch flag {
		case "-r", "--repo":
			req.Repo, ok = take()
		case "--no-repo":
			req.NoRepo = true
		case "-b", "--branch":
			req.Branch, ok = take()
			req.NewBranch = false
		case "--new-branch":
			req.Branch, ok = take()
			req.NewBranch = true
		case "--base":
			req.Base, ok = take()
		case "--no-worktree":
			req.NoWorktree = true
		case "-m", "--model":
			req.Model, ok = take()
		case "-n", "--name":
			req.Name, ok = take()
		case "-t", "--tool":
			req.Tool, ok = take()
		case "--default":
			req.SetDefault = true
		case "-d", "--detach":
			out.detach = true
		case "--compare":
			out.compare = true
		case "--read-only":
			out.readOnly = true
		case "--quick":
			out.quick = true
		case "--attach":
			var p string
			if p, ok = take(); ok {
				out.attach = append(out.attach, p)
			}
		case "--":
			req.Prompt = strings.TrimSpace(req.Prompt + " " + strings.Join(args[i+1:], " "))
			i = len(args)
		default:
			if strings.HasPrefix(flag, "-") {
				return out, usageErr(newUsage)
			}
			req.Prompt = strings.TrimSpace(req.Prompt + " " + flag)
		}
		if !ok {
			return out, usageErr(newUsage)
		}
	}
	if len(out.attach) > 0 && !out.quick {
		return out, newErr("--attach needs --quick")
	}
	if out.quick {
		if out.compare {
			return out, newErr("--quick cannot be combined with --compare")
		}
		if strings.TrimSpace(req.Prompt) == "" {
			return out, newErr("--quick needs a description of the problem")
		}
		req.Role, req.Mode, out.detach = sessions.RoleQuick, sessions.ModeChat, true
	}
	return out, nil
}

// quickAttachments reads the files named with --attach as create attachments.
func quickAttachments(files []string) ([]sessions.CreateAttachment, error) {
	var out []sessions.CreateAttachment
	for _, p := range files {
		b, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		mt := mime.TypeByExtension(strings.ToLower(filepath.Ext(p)))
		out = append(out, sessions.CreateAttachment{Name: filepath.Base(p), MediaType: mt, Data: base64.StdEncoding.EncodeToString(b)})
	}
	return out, nil
}

func newSession(args []string) int {
	na, err := parseNewArgs(args)
	if err != nil {
		return exitFor(err)
	}
	req, detach, compare, readOnly := na.req, na.detach, na.compare, na.readOnly
	if req.Role == sessions.RoleQuick {
		if req.Attachments, err = quickAttachments(na.attach); err != nil {
			return exitFor(err)
		}
	}
	if readOnly {
		// A read-only session is Claude in the chat view, works in a scratch checkout with no
		// branch, and cannot be attached to like a terminal.
		if compare {
			return exitFor(usageErr("--read-only cannot be combined with --compare"))
		}
		req.Policy = sessions.PolicyReadOnly
		req.Mode = sessions.ModeChat
		if req.Tool == "" {
			req.Tool = agents.Claude
		}
		if req.Branch == "" {
			req.NewBranch = false
		}
		detach = true
	}
	if req.Repo == "" && !req.NoRepo {
		if wd, err := os.Getwd(); err == nil {
			if top, err := gitx.Run(wd, "rev-parse", "--show-toplevel"); err == nil {
				req.Repo = top
			}
		}
	}
	return withDaemon(func() error {
		if compare {
			cfg, _ := loadConfig()
			owner := func(model string) string { return agents.OwnerOf(cfg.AgentPaths(), model) }
			return startCompare(req, owner, postSession)
		}
		row, err := postSession(req)
		if err != nil {
			return err
		}
		fmt.Printf("started %s (%s)\n", row.Name, row.ID[:8])
		if detach || !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
			return nil
		}
		return attach("/v1/sessions/" + row.ID + "/attach")
	})
}

// startCompare starts req once for each side of a Compare with post, stopping at the first that
// fails.
func startCompare(req sessions.CreateRequest, owner func(model string) string, post func(sessions.CreateRequest) (sessions.Row, error)) error {
	for _, r := range sessions.CompareRequests(req, owner) {
		row, err := post(r)
		if err != nil {
			return fmt.Errorf("%s: %w", r.Tool, err)
		}
		fmt.Printf("started %s on %s (%s)\n", row.Name, r.Tool, row.ID[:8])
	}
	return nil
}

// postSession creates a session, asking before going over a budget.
func postSession(req sessions.CreateRequest) (sessions.Row, error) {
	var row sessions.Row
	err := client.Do(http.MethodPost, "/v1/sessions", req, &row)
	var se *client.StatusError
	if errors.As(err, &se) && se.Code == http.StatusConflict {
		var body struct {
			BudgetWarning string `json:"budget_warning"`
		}
		_ = json.Unmarshal([]byte(se.Body), &body)
		if body.BudgetWarning == "" {
			return row, err
		}
		fmt.Println(body.BudgetWarning)
		if !confirm("Start anyway?") {
			return row, fmt.Errorf("not started")
		}
		req.ConfirmBudget = true
		err = client.Do(http.MethodPost, "/v1/sessions", req, &row)
	}
	return row, err
}

func mcp() int {
	if err := paths.Ensure(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	forward := func(name string, args map[string]any) (any, error) {
		if client.Healthy() {
			var out any
			err := client.Do(http.MethodPost, "/v1/memory/call", map[string]any{"name": name, "arguments": args}, &out)
			return out, err
		}
		svc, err := memory.Open(paths.MemoryDB())
		if err != nil {
			return nil, err
		}
		defer svc.Close()
		write := strings.HasPrefix(name, "record_") || name == "supersede" || name == "flag_incorrect" || name == "memory_ingest"
		return svc.Call(name, args, write)
	}
	if err := memory.ServeMCP(forward); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

func hook(args []string) int {
	if len(args) > 0 && args[0] == hooks.GuardCommand {
		// The read-only guard has its own fail-closed entry point; it never goes through Run.
		hooks.GuardReadOnly(os.Stdin, os.Stdout)
		return 0
	}
	if len(args) > 0 && args[0] == hooks.GuardVerifyCommand {
		hooks.GuardVerify(os.Stdin, os.Stdout)
		return 0
	}
	if err := hooks.Run(args, os.Stdin); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

func setupCmd(args []string) int {
	opt := setup.Options{}
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-y", "--yes":
			opt.Yes = true
		case "-n", "--dry-run":
			opt.DryRun = true
		case "--no-memory":
			opt.NoMemory = true
		case "--model":
			i++
			if i < len(args) {
				opt.Model = args[i]
			}
		case "--tools":
			i++
			if i < len(args) {
				opt.Tools = strings.Split(args[i], ",")
			}
		}
	}
	if err := paths.Ensure(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	st, err := store.Open(paths.DB())
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer st.Close()
	paths.WidenPath() // a fresh install lands in ~/.local/bin or Homebrew, which a bare PATH misses
	if err := setup.Run(st, opt); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if !opt.NoMemory && !opt.DryRun {
		var wired bool
		exe, err := memory.StableExe()
		if err == nil {
			wired, err = wireGlobal(exe)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "memory wire:", err)
			return 1
		}
		if wired {
			fmt.Println("Memory hooks and the MCP server are installed.")
		} else {
			fmt.Println(previewWireNote)
		}
	}
	return 0
}

func shell() int {
	if err := ensureDaemon(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Println("Type a prompt to ask the agent in this repo, or /help for commands.")
	conv := newConversation()
	in := bufio.NewReader(os.Stdin)
	for {
		fmt.Print("guild> ")
		line, err := in.ReadString('\n')
		if err == io.EOF {
			fmt.Println()
			return 0
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		_ = client.Do(http.MethodPost, "/v1/shell/history", map[string]string{"line": line}, nil)
		fields := strings.Fields(line)
		if !strings.HasPrefix(line, "/") {
			_ = runShot(fields, conv)
			continue
		}
		name := strings.TrimPrefix(fields[0], "/")
		switch {
		case name == "exit" || name == "quit":
			return 0
		case name == "help" || name == "?":
			fmt.Println(shellHelp)
		case name == "new" || name == "reset":
			// A fresh conversation. /session starts a daemon session instead.
			model := conv.model
			conv = newConversation()
			conv.model = model
			fmt.Println("Started a new conversation.")
		case name == "session":
			Run(append([]string{"new"}, fields[1:]...))
		case name == "resume":
			// Reopen the tool's latest conversation in this repo.
			_ = runShot(append([]string{"-c"}, fields[1:]...), conv)
		case name == "open":
			// Open the tool with no prompt, as a new conversation.
			_ = runShot(append([]string{"-n"}, fields[1:]...), conv)
		case name == "model":
			if err := shellModel(fields[1:], conv); err != nil {
				fmt.Fprintln(os.Stderr, client.FormatError(err))
			}
		case name == "repo" && len(fields) == 2 && !isRepoVerb(fields[1]):
			if err := shellRepo(fields[1], conv); err != nil {
				fmt.Fprintln(os.Stderr, client.FormatError(err))
			}
		case name == "ls" || name == "doctor" || name == "update" || isCommand(name):
			Run(append([]string{name}, fields[1:]...))
		default:
			fmt.Printf("unknown command /%s\n%s\n", name, shellHelp)
		}
	}
}

const shellHelp = `  /repo              list repos            /repo NAME|PATH   switch to one
  /repo add PATH [NAME]   /repo clone URL [NAME]   /repo rm NAME
  /model [NAME]      show or set this shell's model   /model --default NAME   set the global default
  /models [words]    list models
  /tool claude|grok|auto   force a tool, or route by model
  /new               start a fresh conversation
  /resume            reopen the tool's latest conversation in this repo
  /open              open the tool with no prompt
  /status  /doctor   show the repo and model, or check the install
  /session [prompt]  start a daemon session (attaches; Ctrl-\ detaches, or your "back" key)
  /ls /attach SESSION /usage /analytics /memory /todos /prompts
  /exit
Prompts accept -c (continue latest conversation) and -n (new conversation).`

const helpText = `Guild runs Claude Code and Grok sessions from one Mac app. Its command is guild.

  guild                         open the app
  guild PROMPT                  ask the agent once in this terminal
                                   (-t tool  -m model  -r repo  -c continue latest  -n new conversation)
  guild shell                   keep asking, with conversation continuity per repo
                                   (/repo /model /models /tool /new /resume /open /status /doctor /exit)
  guild setup                   sign in, pick a default model, wire memory (-y --tools --model --no-memory --dry-run)

Sessions
  guild new [prompt]            start a session and attach (-r repo -b branch --base ref -m model
                                   --new-branch -t claude|grok|auto -n name --no-repo --no-worktree --compare
                                   --read-only --default -d to stay detached)
                                   --quick starts a background quick session (--attach FILE, repeatable)
  guild ls [--watch|--history|--json]
  guild attach SESSION          Ctrl-\ detaches (or the ctrl+ key bound to "back")
  guild rename SESSION NAME
  guild pin|unpin SESSION
  guild switch SESSION MODEL [tool]
  guild kill|retry|close|rm|reopen SESSION
  guild diff SESSION
  guild ship SESSION [-m title] [--base branch] [--yes] [--merge merge|squash|rebase]
  guild history [query]

Work (a read-only manager plans, you steer with an autonomy slider)
  guild work new OBJECTIVE -r REPO [--base REF] [--title T] [--autonomy 1-9]
                     [--dial NAME=1-5]... [-m|--planner MODEL] [--effort|--planner-effort E]
                     [--attach FILE]... [--cap USD] [--review-rounds 1-10] [--consult-limit 1-100] [--json]
  guild work ls [--all] [--json]
  guild work show WORK [--json]   projects, phase, autonomy, what needs you, sessions, worker status, consults, cost
  guild work plan WORK [VERSION]
  guild work answer WORK ENTRY TEXT|--you-decide
  guild work message WORK TEXT
  guild work chat WORK [--json]   the conversation with the planner (your messages, its replies, questions and updates)
  guild work autonomy WORK [1-9] [--dial NAME=1-5]...   a level alone resets to its preset; dials fine-tune it
  guild work approve|reject WORK [VERSION] [--reason TEXT] [--raise-to USD]
  guild work pause|resume WORK
  guild work cancel|close WORK
  guild work cap WORK USD        this item's cost cap in dollars (0 removes it; --cap USD at "work new")
  guild work restart WORK manager|worker [PIECE]   relaunch a session fresh from the plan and ledger (PIECE: that builder)
  guild work pieces WORK [--json]   every piece: status, builder model, cost, branch
  guild work questions [WORK] [--limit N] [--json]   what builders asked the planner and what became of it (all work items without WORK)
  guild work events [--work ID] [--since 30d|RFC3339] [--text] [--format jsonl|csv]   the job event stream (every job without --work), jsonl by default
  guild work summaries [--since 30d|RFC3339] [--format csv|jsonl]   one row per job, csv by default
  guild work piece retry WORK PIECE   run a failed or blocked piece again
  guild work piece skip WORK PIECE --confirm   drop a piece; its dependents go ahead without it
  guild work pr retry WORK        try again to open the pull request of a finished request
  guild work graph WORK [--json]   the plan graph: each piece's grade, tier, builder model and estimated cost
  guild work route WORK PIECE MODEL [EFFORT]   choose the model for a piece yourself (routing keeps it)
  guild work route show [--json]   the grading weights, sensitive paths and default planner
  guild work route simulate [--kind K] (--grade 1-5 | --facts FACT,FACT,...) [--scope PATH,PATH,...]
                     [--risk low|medium|high] [--context small|medium|large] [--budget USD] [--json]
                                      route a hypothetical piece with your routing rubrics: who builds and reviews it, and the cost range
  guild work rubric show [grading|review|question]   the rubrics new requests are created with (JSON)
  guild work rubric set FILE    replace rubrics from a JSON file (grading_rubric, review_rubric, question_rubric; - reads stdin)
  guild work rubric reset [grading|review|question|all]   back to the shipped rubric
  guild link ls ITEM [--json]   the work ITEM (a commission or an errand id) builds on, is built on by, or relates to
  guild link add ITEM builds-on|related-to OTHER   link two items (builds-on has a direction, related-to does not)
  guild link keep LINK          keep a suggested link
  guild link rm LINK            remove a link, or decline a suggestion

Setup
  guild repo ls|add PATH [NAME]|clone URL [NAME]|rm NAME
  guild repo rename NAME TITLE  give a repo a display name (--clear removes it)
  guild repo deploy NAME WORKFLOW   the GitHub Actions workflow that deploys it (--clear removes it)
  guild repo use NAME           set the current repo (checked against repo ls)
  guild repo use --none         clear it; "repo use" alone prints it
  guild worktrees ls|prune|rm PATH [--force]
  guild skill list|add ID NAME|import PATH|rm ID    the skill library (docs/skills.md)
                                   add and import take [--description TEXT] [--project REPO]... [--read-only]
                                   [--env VAR=keychain:NAME|env:NAME]... [--mcp FILE] [--allow-command CMD]...
                                   import also takes [--id ID] [--name NAME]
  guild skill secret set ID NAME|rm ID NAME         a skill's credential; "set" reads the value from stdin
  guild models [--refresh] [filter]   guild model ID [tool]
  guild tool claude|grok|auto         guild tools [check|add|remove claude|grok]
  guild config show|get KEY|set KEY VALUE|edit|path
  guild status

Insight
  guild usage [--json]          monthly spend and token budgets
  guild cost [--session ID] [--json]   last request and session total (default: the session that last had usage)
  guild session ID [--json]     one session: tool, model, time, events, tokens by kind, cost
  guild analytics [--day|--week|--month|--quarter|--year] [--period PERIOD] [-p|--previous N]
                     [--from DATE --to DATE]
                     [--view time|activity|sessions|trends|all] [--repo NAME] [--idle MINUTES]
                     [--no-history] [--refresh] [--detail] [--csv|--json]
  guild analytics import        read Claude Code, grok and git history now
  guild analytics explore [DATASET] --by DIM[,DIM] --measure M[,M] [--where DIM=A,B | --where DIM!=A]
                     [--sort [-]KEY] [--limit N] [--day|--week|--month|--quarter|--year] [-p N]
                     [--from DATE --to DATE] [--no-history] [--refresh] [--csv|--json]
  guild analytics schema [DATASET]   list datasets, dimensions and measures
  guild analytics report [--day|--week|--month|--quarter|--year] [-p N] [--csv|--json]
                                business report: requests, dollars and hours
  guild analytics delivery [--day|--week|--month|--quarter|--year] [-p N] [--csv|--json]
                                what is in flight, stuck and on whom, when it lands
  guild timesheet               alias of analytics (Hours view)
  guild meetings ls|import FILE|clear
  guild memory status|search QUERY|ingest PATH|sources|explore NAME|review|tidy [--apply]|projects [--json]|wire|unwire
  guild prompts ls|add NAME TEXT|rm ID
  guild todos [--repo NAME|--all|--tag NAME] ls|tags|add TEXT|tag ID NAME|done ID|undo ID|rm ID|run ID|issue ID|pri ID 0-3|link ID SESSION|prompt ID TEXT

Other
  guild doctor | update [--check] | quit [--when-idle|--cancel] | version
  guild issue [--bug|--feature] TITLE [-m BODY | --template] [--image FILE]...
                                   files a GitHub issue labelled bug or enhancement;
                                   feedback and bug are aliases

Budgets are monthly spend (dollars) and monthly tokens. Unpriced usage stays unavailable.`

func isRepoVerb(v string) bool {
	switch v {
	case "ls", "add", "clone", "rename", "deploy", "rm", "use":
		return true
	}
	return false
}

// shellRepo switches the shell to a repo by name or path.
func shellRepo(ref string, conv *conversation) error {
	var body struct {
		Repos []config.Repo `json:"repos"`
	}
	if err := client.Do(http.MethodGet, "/v1/repos", nil, &body); err != nil {
		return err
	}
	abs, _ := filepath.Abs(ref)
	for _, r := range body.Repos {
		if r.Name == ref || r.Path == ref || r.Path == abs {
			conv.repo = r.Name
			return repoUse([]string{r.Name})
		}
	}
	return fmt.Errorf("unknown repo %q (/repo lists them, /repo add PATH adds one)", ref)
}
