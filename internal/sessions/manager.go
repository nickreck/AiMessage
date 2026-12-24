// Package sessions owns live agent processes and the records behind them.
package sessions

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nickreck/guild/internal/agents"
	"github.com/nickreck/guild/internal/chat"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/engine"
	"github.com/nickreck/guild/internal/events"
	"github.com/nickreck/guild/internal/gitx"
	"github.com/nickreck/guild/internal/grokaccess"
	"github.com/nickreck/guild/internal/hooks"
	"github.com/nickreck/guild/internal/id"
	"github.com/nickreck/guild/internal/paths"
	"github.com/nickreck/guild/internal/readonly"
	"github.com/nickreck/guild/internal/status"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/work"
)

const (
	StatusWorking  = string(status.Working)
	StatusWaiting  = string(status.Waiting)
	StatusApproval = string(status.Approval)
	StatusFinished = string(status.Finished)
	StatusStopped  = string(status.Stopped)
)

// CreateRequest starts one session.
type CreateRequest struct {
	Name      string `json:"name"`
	Repo      string `json:"repo"`
	Branch    string `json:"branch"`
	Base      string `json:"base"`
	NewBranch bool   `json:"new_branch"`
	Tool      string `json:"tool"`
	Model     string `json:"model"`
	// Effort is the thinking effort: empty (the tool default) or one of agents.Efforts for the tool.
	Effort          string `json:"effort"`
	Prompt          string `json:"prompt"`
	NoRepo          bool   `json:"no_repo"`
	NoWorktree      bool   `json:"no_worktree"`
	Resume          bool   `json:"resume"`
	ProviderSession string `json:"provider_session"`
	Rules           string `json:"rules"`
	ConfirmBudget   bool   `json:"confirm_budget"`
	// SetDefault saves this request's tool and model as the defaults.
	SetDefault bool `json:"set_default"`
	// Mode is "chat" to run the agent as a conversation the app draws itself, "terminal" for the
	// agent's own terminal, or empty for the configured default (chat, where the agent has it).
	Mode string `json:"mode"`
	// Role is "", "quick", "manager" or "worker"; WorkID links it to a work item; Policy is "" or "readonly".
	Role   string `json:"role"`
	WorkID string `json:"work_id"`
	Policy string `json:"policy"`
	// Skills are ids from the skill library to give the session. A read-only session (planner,
	// reviewer, read-only policy) is refused any skill that is not read-only.
	Skills []string `json:"skills,omitempty"`
	// ID, when set, is the id the new session gets (the daemon needs it to save attachments first).
	ID string `json:"-"`
	// Attachments are images and files sent with the first prompt (chat sessions only), in the
	// same shape as a chat send. The daemon saves them and fills Files before calling Create.
	Attachments []CreateAttachment `json:"attachments,omitempty"`
	// Files are the saved attachments Create sends with the first prompt.
	Files []chat.Attachment `json:"-"`
}

// CreateAttachment is one file on a create request: its name, its type and its bytes, base64 encoded.
type CreateAttachment struct {
	Name string `json:"name"`
	// MediaType is the MIME type, such as image/png.
	MediaType string `json:"media_type,omitempty"`
	Data      string `json:"data"`
}

// Preflight is the result of checking a create request before it runs.
type Preflight struct {
	OK            bool     `json:"ok"`
	Conflicts     []string `json:"conflicts"`
	Alternatives  []string `json:"alternatives"`
	BudgetWarning string   `json:"budget_warning"`
	Branch        string   `json:"branch"`
	Worktree      string   `json:"worktree"`
	Tool          string   `json:"tool"`
	Model         string   `json:"model"`
}

// Row is a session plus the latest git summary.
type Row struct {
	store.Session
	Git     gitx.Summary `json:"git"`
	Exited  bool         `json:"exited"`
	Actions []string     `json:"actions"`
}

// Manager runs sessions for one daemon.
type Manager struct {
	store   store.API
	bus     *events.Bus
	exe     string
	mu      sync.Mutex
	live    map[string]*live
	retired map[*chat.Chat]bool // chats a relaunch ended on purpose
	chatSeq atomic.Uint64       // numbers the chats launched, for live.chatID
	// relaunching holds the sessions a launch (Create or a relaunch) is starting right now, each
	// with the token of the launch that owns the mark. Between the old process ending and the new
	// one registering a session has no live entry, and without this the work orchestrator reads it
	// as dead and starts a second, fresh copy on top.
	relaunching map[string]uint64
	launchSeq   uint64 // the last launch token handed out
	// earlyRefusals holds a message refused while its session's launch was still in progress, for
	// the launch to act on once the session is registered. endLaunch always clears it.
	earlyRefusals map[string]promptError
	terms         map[string]*term
	viewing       map[string]time.Time
	// viewingWork holds the work items whose request page a client shows, with when it last said so.
	viewingWork map[string]time.Time
	typed       map[string]time.Time
	// now is the clock every status decision reads. It is guarded by mu:
	// SetClock swaps it while the daemon's tick loop may be reading it.
	now      func() time.Time
	stopping bool
	// saveMu serialises saveCurrent, so saves of one session reach the store in the order the
	// live record changed.
	saveMu sync.Mutex
	// OnRateLimit, when set, is given every rate_limit_event line a Claude
	// chat prints. Set it before sessions start.
	OnRateLimit func(line []byte)
	// Profile, when set, returns what a session's role and policy add to its launch (tool rules,
	// system prompt, MCP servers, environment). launch asks it every time, so create, restore,
	// retry, fallback and every other relaunch carry the same settings. Nil changes nothing.
	// Set it before sessions start.
	Profile func(store.Session) agents.Profile
	// SharedSkills are the skills a synced repo's teammates shared that this Mac may use in the repo
	// (by name), which a session there may be given as well as the owner's own. Nil adds none.
	SharedSkills func(repo string) []config.Skill
	// GrokAccess remembers when Grok Build last refused the account. While it says so, new grok
	// sessions run on Cursor Agent, and a Grok Build session that is refused moves there. Nil
	// keeps every grok session on Grok Build. Set it before sessions start.
	GrokAccess *grokaccess.Tracker
}

// Session roles. A session without a role is an ordinary one.
const (
	RoleQuick   = "quick"
	RoleManager = "manager"
	RoleWorker  = "worker"
	// RoleReviewer is the independent, read-only reviewer of a work item's piece or integrated change.
	RoleReviewer = "reviewer"
)

// PolicyReadOnly marks a session that must not change files.
const PolicyReadOnly = "readonly"

// ValidRole reports whether role is empty or one a session can have.
func ValidRole(role string) bool {
	switch role {
	case "", RoleQuick, RoleManager, RoleWorker, RoleReviewer:
		return true
	}
	return false
}

// ValidPolicy reports whether policy is empty or one a session can have.
func ValidPolicy(policy string) bool { return policy == "" || policy == PolicyReadOnly }

// Restricted reports whether a session is locked to its launch profile: a manager or worker,
// or one with the read-only policy. Such a session is Claude and chat only, and cannot switch
// to a terminal, to another tool, to another permission mode or into Chrome.
func Restricted(rec store.Session) bool {
	return rec.Role == RoleManager || rec.Role == RoleWorker || rec.Role == RoleReviewer || rec.Policy == PolicyReadOnly
}

// ReadOnlySession reports whether a session works read-only: the planner (manager), the reviewer
// and any session with the read-only policy. Only read-only skills may be given to these.
func ReadOnlySession(rec store.Session) bool {
	return rec.Role == RoleManager || rec.Role == RoleReviewer || rec.Policy == PolicyReadOnly
}

// MCPConfigPath is the per-session --mcp-config file; it may hold resolved secrets, so it is
// mode 0600 and removed when the session closes.
func MCPConfigPath(id string) string { return filepath.Join(paths.StateDir(), "mcp-"+id+".json") }

// QuietRole reports whether a session's role leaves notifying the owner and the memory hooks
// to something else (the work item): a manager, worker or reviewer.
func QuietRole(rec store.Session) bool {
	return rec.Role == RoleManager || rec.Role == RoleWorker || rec.Role == RoleReviewer
}

// errRestricted is the refusal for a change a restricted session does not allow.
func errRestricted(what string) error {
	return fmt.Errorf("%w: %s is not available for this session: its role or policy fixes how it runs", ErrRestricted, what)
}

// ErrRestricted is wrapped by every refusal of a change a restricted session does not allow; the
// API answers 409.
var ErrRestricted = errors.New("restricted session")

// runner is what a session needs from the thing it runs: a terminal
// (*engine.Proc) or a conversation (*chat.Chat).
type runner interface {
	Kill() error
	Done() <-chan struct{}
	Exited() (bool, int)
	LastData() time.Time
	Tail(n int) string
}

type live struct {
	rec  store.Session
	proc runner
	chat *chat.Chat // set when proc is a conversation
	// chatID names that conversation for the work orchestrator: it differs for every chat this
	// manager launches, which a pointer's address does not promise once the old chat is freed.
	chatID string
	git    gitx.Summary
	gitAt  time.Time
	// sm is the session's status machine. It is the only source of rec's status
	// fields; transition.go copies it onto rec after every event.
	sm status.Session
}

const gitEvery = 3 * time.Second

type term struct {
	id   string
	kind string
	proc *engine.Proc
}

// New builds a manager. exe is the guild binary agents should call back.
func New(st store.API, bus *events.Bus, exe string) *Manager {
	if exe == "" {
		exe, _ = os.Executable()
	}
	return &Manager{
		store: st, bus: bus, exe: exe,
		live: map[string]*live{}, terms: map[string]*term{},
		viewing: map[string]time.Time{}, viewingWork: map[string]time.Time{}, typed: map[string]time.Time{},
		relaunching: map[string]uint64{}, earlyRefusals: map[string]promptError{},
		now: time.Now,
	}
}

// Exe is the guild binary sessions call back (hooks, MCP servers).
func (m *Manager) Exe() string { return m.exe }

// SetClock replaces the clock the status logic reads. Tests use it to move
// time forward instead of sleeping through the settle delay.
func (m *Manager) SetClock(now func() time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.now = now
}

// Preflight checks branch conflicts. Budget warnings are filled in by the daemon.
func (m *Manager) Preflight(req CreateRequest) (Preflight, error) {
	cfg, err := m.store.LoadConfig()
	if err != nil {
		return Preflight{}, err
	}
	tool, model := m.resolveTool(cfg, req)
	if err := agents.ValidEffort(tool, req.Effort); err != nil {
		return Preflight{}, err
	}
	out := Preflight{OK: true, Tool: tool, Model: model, Conflicts: []string{}, Alternatives: []string{}}
	if req.NoRepo {
		out.Branch = req.Branch
		return out, nil
	}
	repo, err := m.lookupRepo(cfg, req.Repo)
	if err != nil {
		return Preflight{}, err
	}
	base := req.Base
	if base == "" {
		base = gitx.DefaultBranch(repo.Path)
	}
	branch := req.Branch
	if scratchRequest(req) {
		return out, nil // no branch and no named worktree: Create makes a scratch worktree
	}
	if req.Policy == PolicyReadOnly && req.NewBranch {
		return Preflight{}, errors.New("a read-only session does not create branches; leave the branch out, or name an existing one")
	}
	if branch == "" || req.NewBranch {
		if branch == "" {
			name := req.Name
			if name == "" {
				name = req.Prompt
			}
			branch = "agent/" + gitx.Slug(name) + "-" + gitx.ShortID()
		}
		out.Alternatives = append(out.Alternatives, "new branch "+branch+" from "+base)
	}
	out.Branch = branch
	out.Worktree = filepath.Join(paths.Worktrees(), gitx.Slug(repo.Name), gitx.Slug(branch))
	if !req.NoWorktree && !req.NewBranch && branch != "" {
		if existing, err := gitx.WorktreePath(repo.Path, branch); err == nil && existing != "" {
			out.OK = false
			out.Conflicts = append(out.Conflicts, fmt.Sprintf("%s is already checked out at %s", branch, existing))
			out.Alternatives = append(out.Alternatives, "pick a new branch name", "close the session that uses "+existing)
		}
	}
	return out, nil
}

func (m *Manager) resolveTool(cfg config.Config, req CreateRequest) (string, string) {
	model := req.Model
	if model == "" {
		model = cfg.Model
	}
	paths := grokaccess.Paths(m.GrokAccess, cfg)
	tool := req.Tool
	if tool == "" || tool == "auto" {
		tool = agents.Pick(paths, model, cfg.DefaultTool())
	}
	if req.Model == "" {
		// The configured default model belongs to one agent; another agent gets its own.
		if owner := agents.OwnerOf(paths, model); owner != "" && owner != tool {
			model = ""
		}
	}
	return tool, model
}

// Repos is the saved repo list plus git repos found directly under repos_dir.
func Repos(cfg config.Config) []config.Repo {
	out := append([]config.Repo(nil), cfg.Repos...)
	if cfg.ReposDir == "" {
		return out
	}
	entries, err := os.ReadDir(cfg.ReposDir)
	if err != nil {
		return out
	}
	seenPath, seenName := map[string]bool{}, map[string]bool{}
	for _, r := range out {
		seenPath[r.Path] = true
		seenName[r.Name] = true
	}
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		p := filepath.Join(cfg.ReposDir, e.Name())
		if seenPath[p] || seenName[e.Name()] {
			continue
		}
		if _, err := os.Stat(filepath.Join(p, ".git")); err != nil {
			continue
		}
		out = append(out, config.Repo{Name: e.Name(), Path: p})
	}
	return out
}

func (m *Manager) lookupRepo(cfg config.Config, name string) (config.Repo, error) {
	all := Repos(cfg)
	if name == "" {
		name = cfg.ActiveRepo
	}
	if name == "" && len(all) == 1 {
		return all[0], nil
	}
	if name == "" {
		return config.Repo{}, fmt.Errorf("choose a repo (guild repo use NAME) or start without one")
	}
	for _, r := range all {
		if r.Name == name || r.Path == name {
			return r, nil
		}
	}
	if name != "" && gitx.IsRepo(name) {
		return config.Repo{Name: filepath.Base(name), Path: name}, nil
	}
	return config.Repo{}, fmt.Errorf("unknown repo %q", name)
}

// Create starts a session.
func (m *Manager) Create(req CreateRequest) (Row, error) {
	cfg, err := m.store.LoadConfig()
	if err != nil {
		return Row{}, err
	}
	pre, err := m.Preflight(req)
	if err != nil {
		return Row{}, err
	}
	if !pre.OK {
		return Row{}, fmt.Errorf("%s", strings.Join(pre.Conflicts, "; "))
	}
	if !ValidRole(req.Role) {
		return Row{}, fmt.Errorf("unknown role %q (use quick, manager, worker or reviewer)", req.Role)
	}
	if !ValidPolicy(req.Policy) {
		return Row{}, fmt.Errorf("unknown policy %q (use readonly)", req.Policy)
	}
	restricted := Restricted(store.Session{Role: req.Role, Policy: req.Policy})
	wantMode := req.Mode
	if restricted && wantMode == "" {
		wantMode = ModeChat // these sessions never run in a terminal
	}
	mode, err := resolveMode(cfg, wantMode, pre.Tool)
	if err != nil {
		return Row{}, err
	}
	if restricted && (pre.Tool != agents.Claude || mode != ModeChat) {
		return Row{}, fmt.Errorf("a %s session needs Claude in the chat view", firstNonEmpty(req.Role, req.Policy))
	}
	if len(req.Files)+len(req.Attachments) > 0 && mode != ModeChat {
		return Row{}, errors.New("attachments need the chat view")
	}
	now := time.Now()
	sess := store.Session{Mode: mode, Role: req.Role, WorkID: req.WorkID, Policy: req.Policy, Chrome: cfg.ChromeDefault && pre.Tool == agents.Claude,
		ID: firstNonEmpty(req.ID, id.New()), Name: req.Name, Tool: pre.Tool, Model: pre.Model, Effort: req.Effort, Prompt: req.Prompt,
		StartedAt: now,
		Branch:    pre.Branch, BaseBranch: req.Base, ProviderSession: req.ProviderSession,
		LastPromptAt: now,
	}
	sm := status.New(now, "launch")
	writeRecord(&sess, sm)
	if len(req.Skills) > 0 {
		if pre.Tool != agents.Claude {
			return Row{}, errors.New("skills need Claude")
		}
		sess.Skills = append([]string(nil), req.Skills...)
		if req.NoRepo {
			if err := cfg.CheckSessionSkills(req.Skills, "", ReadOnlySession(sess)); err != nil {
				return Row{}, err
			}
		}
	}
	if sess.Name == "" {
		sess.Name = firstWords(req.Prompt, 6)
	}
	if sess.Name == "" {
		sess.Name = "session"
	}
	dir := paths.ChatDir()
	createdBranch := false // this call made the branch, so a failed launch removes it again
	if !req.NoRepo {
		repo, err := m.lookupRepo(cfg, req.Repo)
		if err != nil {
			return Row{}, err
		}
		sess.Repo, sess.RepoPath = repo.Name, repo.Path
		dir = repo.Path
		if m.SharedSkills != nil && len(req.Skills) > 0 {
			cfg = cfg.WithSkills(m.SharedSkills(repo.Name))
		}
		if err := cfg.CheckSessionSkills(req.Skills, repo.Name, ReadOnlySession(sess)); err != nil {
			return Row{}, err
		}
		if scratchRequest(req) {
			base := req.Base
			if base == "" {
				base = gitx.DefaultBranch(repo.Path)
			}
			sess.BaseBranch = base
			if gitx.FetchOrigin(repo.Path) == nil {
				base = gitx.FreshBase(repo.Path, base)
			}
			dest := readonly.ScratchPath(repo.Name, sess.ID)
			if err := readonly.CreateScratch(repo.Path, dest, base); err != nil {
				return Row{}, err
			}
			sess.Worktree = dest
			dir = dest
		} else if !req.NoWorktree {
			create := req.NewBranch || req.Branch == ""
			base := req.Base
			if base == "" {
				base = gitx.DefaultBranch(repo.Path)
			}
			sess.BaseBranch = base
			from := base
			if create {
				// Bring origin up to date so the new branch starts from current code.
				if gitx.FetchOrigin(repo.Path) == nil {
					_ = gitx.UpdateLocalBase(repo.Path, base)
				}
				// Also covers a base that exists only on origin.
				from = gitx.FreshBase(repo.Path, base)
			}
			if err := gitx.AddWorktree(repo.Path, pre.Worktree, pre.Branch, from, create); err != nil {
				return Row{}, err
			}
			createdBranch = create
			_ = gitx.CopyIgnored(repo.Path, pre.Worktree, cfg.WorktreeCopy)
			sess.Worktree = pre.Worktree
			dir = pre.Worktree
		}
	}
	if sess.ProviderSession == "" {
		sess.ProviderSession = id.UUID()
	}
	cleanup := func() {
		if sess.Worktree != "" {
			_ = gitx.RemoveWorktree(sess.RepoPath, sess.Worktree, true)
		}
		if createdBranch && sess.Branch != "" {
			_ = gitx.DeleteBranch(sess.RepoPath, sess.Branch)
		}
		if sess.Policy == PolicyReadOnly {
			readonly.RemoveBaseline(sess.ID)
		}
	}
	if sess.Policy == PolicyReadOnly {
		m.recordBaseline(sess.ID, dir)
	}
	token, err := m.beginLaunch(sess.ID)
	if err != nil {
		cleanup()
		return Row{}, err
	}
	defer m.endLaunch(sess.ID, token)
	proc, err := m.launchWith(cfg, &sess, dir, req.Rules, modeFor(req.Resume), req.Files)
	if err != nil {
		cleanup()
		return Row{}, err
	}
	if err := m.store.SaveSession(sess); err != nil {
		_ = proc.Kill()
		cleanup()
		return Row{}, err
	}
	m.mu.Lock()
	m.live[sess.ID] = m.liveFor(sess, proc, sm)
	m.mu.Unlock()
	m.noteAgentSession(sess.ID)
	m.actOnEarlyRefusal(sess.ID, token)
	m.event(sess.ID, "created", "", sess.Status, sess.Tool+" "+sess.Model)
	go m.watchExit(sess.ID, proc)
	row := Row{Session: sess, Actions: actionsFor(sess)}
	m.bus.Publish(events.Event{Type: "session", Data: row})
	return row, nil
}

// Session modes. A stored session has ModeChat or "" (its terminal); ModeTerminal is only ever asked for.
const (
	ModeChat     = "chat"
	ModeTerminal = "terminal"
)

// resolveMode turns a requested mode into the stored one. Asking for the chat view
// of an agent that has none is an error; leaving the mode out just falls back to
// the terminal for such an agent.
func resolveMode(cfg config.Config, want, tool string) (string, error) {
	switch want {
	case ModeChat:
		if !agents.HasChat(tool) {
			return "", fmt.Errorf("the chat view is not available for %s", tool)
		}
		return ModeChat, nil
	case ModeTerminal:
		return "", nil
	case "":
		if cfg.SessionView != ModeTerminal && agents.HasChat(tool) {
			return ModeChat, nil
		}
		return "", nil
	}
	return "", fmt.Errorf("unknown mode %q", want)
}

// liveFor wraps a freshly launched runner.
func (m *Manager) liveFor(rec store.Session, proc runner, sm status.Session) *live {
	lv := &live{rec: rec, proc: proc, sm: sm}
	lv.chat, _ = proc.(*chat.Chat)
	if lv.chat != nil {
		lv.chatID = fmt.Sprintf("chat-%d", m.chatSeq.Add(1))
	}
	return lv
}

// launchMode is what a launch picks up from before.
type launchMode int

const (
	// startFresh is a new conversation and a new thread, opened with the session's prompt.
	startFresh launchMode = iota
	// resumeConversation picks the agent's own conversation and the thread up again.
	resumeConversation
	// keepThread gives the agent a new conversation but keeps the thread the user sees, for an
	// agent that takes over a conversation another one started.
	keepThread
)

func modeFor(resume bool) launchMode {
	if resume {
		return resumeConversation
	}
	return startFresh
}

func (m *Manager) launch(cfg config.Config, sess *store.Session, dir, rules string, mode launchMode) (runner, error) {
	return m.launchWith(cfg, sess, dir, rules, mode, nil)
}

// launchWith is launch with files to send along with the first prompt (chat sessions only). It
// records on sess the program a grok session runs on, and a model that program does not have.
func (m *Manager) launchWith(cfg config.Config, sess *store.Session, dir, rules string, mode launchMode, atts []chat.Attachment) (runner, error) {
	configured := cfg.ClaudePath
	extra := cfg.ClaudeArgs
	if sess.Tool == agents.Grok {
		configured = cfg.GrokPath
		extra = cfg.GrokArgs
	}
	resume := mode == resumeConversation && agents.CanResume(sess.Tool, sess.ProviderSession)
	info, err := agents.FindCached(sess.Tool, configured)
	if sess.Tool == agents.Grok {
		info, err = m.grokProgram(cfg, sess, resume)
	}
	if err != nil {
		return nil, err
	}
	prompt := sess.Prompt
	if resume {
		prompt = ""
	}
	var prof agents.Profile
	if m.Profile != nil && sess.Tool == agents.Claude {
		prof = m.Profile(*sess)
		if prof.Err != nil {
			return nil, prof.Err // e.g. no sandbox could be set up: a restricted session must not start without it
		}
	}
	hooksPath := filepath.Join(paths.StateDir(), "hooks-"+sess.ID+".json")
	raw, _ := json.MarshalIndent(hooks.MergeSettings(hooks.ClaudeSettings(m.exe), prof.SettingsExtra), "", "  ")
	if err := os.WriteFile(hooksPath, raw, 0o600); err != nil {
		return nil, err
	}
	rulesPath := ""
	if rules != "" && sess.Tool == agents.Grok {
		rulesPath = filepath.Join(paths.StateDir(), "rules-"+sess.ID+".txt")
		if err := os.WriteFile(rulesPath, []byte(rules), 0o600); err != nil {
			return nil, err
		}
	}
	if Restricted(*sess) && sess.Tool == agents.Claude {
		// Nothing the user configured may widen what a restricted session can do.
		extra = agents.FilterClaudeArgs(extra)
	}
	launch := agents.Launch{
		Bin: info.Path, Model: sess.Model, Effort: sess.Effort, Chrome: sess.Chrome && sess.Tool == agents.Claude, WorkDir: dir, Prompt: prompt,
		SessionID: sess.ProviderSession, Resume: resume, Extra: extra,
		HooksFile: hooksPath, RulesFile: rulesPath, CLI: info.CLI,
		NoMemory: sess.Tool == agents.Grok && cfg.GrokNoBuiltinMemory,
	}
	launch = prof.Apply(launch)
	env := childEnv()
	env = append(env,
		"GUILD_SESSION="+sess.ID,
		"GUILD_SOCK="+paths.Socket(),
		"GUILD_HOME="+paths.Home(),
	)
	env = append(env, launch.Env...)
	if sess.Mode == ModeChat {
		return m.launchChat(*sess, launch, dir, env, mode, resume, atts)
	}
	argv, err := agents.Command(sess.Tool, launch)
	if err != nil {
		return nil, err
	}
	return engine.Start(argv, dir, env, 120, 32)
}

// launchChat starts the agent as a conversation. Its first prompt goes in as a
// message, not a command-line argument, and the thread is kept on disk so it
// is still there after a restart. resume says whether the agent's conversation is picked up again;
// the thread is kept then, and in keepThread mode.
func (m *Manager) launchChat(sess store.Session, l agents.Launch, dir string, env []string, mode launchMode, resume bool, atts []chat.Attachment) (runner, error) {
	keep := resume || mode == keepThread
	prompt := l.Prompt
	argv, err := agents.ChatCommand(sess.Tool, l)
	if err != nil {
		return nil, err
	}
	history := chatHistoryPath(sess.ID)
	if !keep {
		_ = os.Remove(history) // a fresh start is a fresh thread
	} else if _, err := os.Stat(history); err != nil {
		seedHistory(sess, history) // a conversation that began in the terminal is already a thread
	}
	// launched is the chat its refusal callback belongs to, known once Start returns: a refusal
	// always answers a message sent after that.
	var launched atomic.Pointer[chat.Chat]
	opts := chat.Options{HistoryPath: history, Protocol: agents.ChatProtocol(sess.Tool)}
	opts.OnRateLimit = m.OnRateLimit
	if sess.Role == RoleQuick && sess.Tool == agents.Claude {
		opts.QuestionCap, opts.QuestionDenied = work.QuestionCap, work.DeniedQuestionReason
	}
	if opts.Protocol == "acp" {
		// The agent names its own conversations. Pick the saved one up again, and keep whichever
		// it ends up with, so the next run finds it.
		if resume {
			opts.Session = sess.ProviderSession
		}
		opts.OnSession = func(pid string) { m.setProviderSession(sess.ID, pid) }
		opts.OnPromptError = func(errText, prompt string) { m.onPromptError(sess.ID, launched.Load(), errText, prompt) }
		if l.CLI == agents.CursorBin {
			opts.Model = l.Model // Cursor Agent takes its model over the protocol, not on the command line
		}
	}
	ch, err := chat.Start(argv, dir, env, opts)
	if err != nil {
		return nil, err
	}
	launched.Store(ch)
	// Follow the conversation before the first prompt goes in, so its message and the
	// agent's first reply reach the bus instead of falling into an unread snapshot.
	_, stream, unsub := ch.Attach()
	if (prompt != "" || len(atts) > 0) && !keep {
		if err := ch.SendAttached(prompt, atts); err != nil {
			unsub()
			_ = ch.Kill()
			return nil, err
		}
	}
	go m.pumpChat(sess.ID, ch, stream, unsub)
	return ch, nil
}

// noteAgentSession records the id a chat's agent gave its conversation if the agent got there before the
// session was registered, when the callback that normally records it had nothing to update.
func (m *Manager) noteAgentSession(id string) {
	m.mu.Lock()
	lv := m.live[id]
	m.mu.Unlock()
	if lv == nil || lv.chat == nil {
		return
	}
	if s := lv.chat.AgentSession(); s != "" {
		m.setProviderSession(id, s)
	}
}

// setProviderSession records the id an agent gave its conversation.
func (m *Manager) setProviderSession(id, provider string) {
	m.mu.Lock()
	lv := m.live[id]
	same := lv != nil && lv.rec.ProviderSession == provider
	m.mu.Unlock()
	if same {
		return
	}
	if err := m.update(id, func(rec *store.Session) { rec.ProviderSession = provider }); err != nil {
		slog.Warn("could not record the agent's session id", "session", id, "err", err)
	}
}

func chatHistoryPath(id string) string {
	return filepath.Join(paths.StateDir(), "chat-"+id+".json")
}

// pumpChat publishes a conversation's changes on the event bus, where every
// connected app picks them up.
func (m *Manager) pumpChat(id string, ch *chat.Chat, stream <-chan chat.Event, unsub func()) {
	defer unsub()
	defer func() {
		m.mu.Lock()
		delete(m.retired, ch)
		m.mu.Unlock()
	}()
	for e := range stream {
		if e.Type == chat.EventExit && m.isRetired(ch) {
			// A relaunch (model change, retry) ended this agent on purpose; its
			// exit code is not news. The new agent's thread replaces it.
			continue
		}
		switch e.Type {
		case chat.EventStatus, chat.EventPermission, chat.EventResolved:
			// Show an approval or a finished turn as it happens, not at the next tick.
			if !m.isRetired(ch) {
				m.observeChat(id, ch)
			}
		}
		m.bus.Publish(events.Event{Type: "chat", Data: ChatEvent{Session: id, Event: e}})
	}
}

// observeChat reports a conversation's current state to its session's machine.
func (m *Manager) observeChat(id string, ch *chat.Chat) {
	m.mu.Lock()
	lv := m.live[id]
	current := lv != nil && lv.chat == ch
	m.mu.Unlock()
	if !current {
		return
	}
	_ = m.Report(id, chatEvents(ch)...)
}

func (m *Manager) isRetired(ch *chat.Chat) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.retired[ch]
}

// resetChat tells every app to fetch the session's thread again, because a
// new agent process has replaced the one they were following.
func (m *Manager) resetChat(id string) {
	m.bus.Publish(events.Event{Type: "chat", Data: ChatEvent{Session: id, Event: chat.Event{Type: "reset"}}})
}

// ChatEvent is one change to a session's conversation, as sent on the bus.
type ChatEvent struct {
	// Session is the session the change belongs to. It is not called "id": a
	// resolved permission carries its own id in the embedded event.
	Session string `json:"session"`
	chat.Event
}

// childEnv is the daemon's environment minus variables that would make an
// agent think it is nested inside another Claude Code, plus a sane terminal.
// The daemon is often started by the app with a bare launchd environment.
func childEnv() []string {
	var out []string
	for _, e := range os.Environ() {
		if strings.HasPrefix(e, "CLAUDECODE=") || strings.HasPrefix(e, "CLAUDE_CODE_") ||
			strings.HasPrefix(e, "TERM=") || strings.HasPrefix(e, "COLORTERM=") || strings.HasPrefix(e, "GUILD_SESSION=") {
			continue
		}
		out = append(out, e)
	}
	out = append(out, "TERM=xterm-256color", "COLORTERM=truecolor")
	if os.Getenv("LANG") == "" {
		out = append(out, "LANG=en_US.UTF-8")
	}
	return out
}

func (m *Manager) watchExit(id string, proc runner) {
	<-proc.Done()
	exited, code := proc.Exited()
	if !exited {
		return
	}
	m.mu.Lock()
	lv := m.live[id]
	if lv == nil || lv.proc != proc || m.stopping {
		// Replaced by a relaunch, or killed by daemon shutdown: the record
		// must stay open so the next daemon resumes it.
		m.mu.Unlock()
		return
	}
	tail := proc.Tail(limitTailBytes)
	if code != 0 {
		failed := lv.rec
		m.mu.Unlock()
		if m.tryGrokFallback(failed, code, tail) || m.tryFallback(failed, code, tail) {
			return
		}
		m.mu.Lock()
		if lv = m.live[id]; lv == nil || lv.proc != proc || m.stopping {
			m.mu.Unlock()
			return
		}
	}
	now := m.now()
	tr := m.applyLocked(lv, now, status.Event{Kind: status.ProcessExited, Code: code, Source: "exit"})
	rec := lv.rec
	viewed := m.isViewed(id, now)
	m.mu.Unlock()
	m.commit(rec, tr, viewed)
}

// event appends to the session's event log, which analytics reads for how long
// a session spent in each state. A failed write is not worth failing the
// session over.
func (m *Manager) event(id, kind, from, to, detail string) {
	_ = m.store.AddSessionEvent(store.SessionEvent{SessionID: id, Kind: kind, From: from, To: to, Detail: detail})
}

// List returns open sessions, including ones that are not running.
func (m *Manager) List() ([]Row, error) {
	rows, err := m.store.ListSessions(false)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Row, 0, len(rows))
	for _, rec := range rows {
		row := Row{Session: rec, Actions: actionsFor(rec)}
		if lv := m.live[rec.ID]; lv != nil {
			row.Session = lv.rec
			row.Git = lv.git
			ex, _ := lv.proc.Exited()
			row.Exited = ex
		}
		out = append(out, row)
	}
	SortRows(out)
	return out, nil
}

// attentionRank orders statuses by how much they need the user: approval
// (the "!" sessions) first, then waiting, then working, then everything else.
func attentionRank(status string) int {
	switch status {
	case StatusApproval:
		return 0
	case StatusWaiting:
		return 1
	case StatusWorking:
		return 2
	}
	return 3
}

// SortRows puts pinned sessions first, then sessions waiting on the user
// (approval, waiting, working), then the rest, each group newest prompt first.
func SortRows(rows []Row) {
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.Pinned != b.Pinned {
			return a.Pinned
		}
		if ra, rb := attentionRank(a.Status), attentionRank(b.Status); ra != rb {
			return ra < rb
		}
		return a.LastPromptAt.After(b.LastPromptAt)
	})
}

// SetPinned pins or unpins a session.
func (m *Manager) SetPinned(id string, pinned bool) error {
	return m.update(id, func(r *store.Session) { r.Pinned = pinned })
}

// SetPrivate marks a session private or shared. Cloud sync never sends a private session or its
// chat; one that was sent before is deleted from the cloud on the next pass.
func (m *Manager) SetPrivate(id string, private bool) (Row, error) {
	if err := m.update(id, func(r *store.Session) { r.Private = private }); err != nil {
		return Row{}, err
	}
	return m.Get(id)
}

// NotePrompt records that a prompt was just sent to a session.
func (m *Manager) NotePrompt(id string) error {
	m.mu.Lock()
	lv := m.live[id]
	if lv != nil && lv.chat != nil {
		// A new prompt starts a new turn; nothing from the last one is running. The agent may
		// already have answered with a permission request (the message was sent before this
		// runs), so read the chat's own state right after, in the same step: a bare turn start
		// would hide an approval that the pump has already reported.
		now := m.now()
		tr := m.applyLocked(lv, now, append([]status.Event{{Kind: status.TurnStarted, Source: chatSource}}, chatEvents(lv.chat)...)...)
		rec := lv.rec
		viewed := m.isViewed(id, now)
		m.mu.Unlock()
		m.commit(rec, tr, viewed)
	} else {
		m.mu.Unlock()
	}
	return m.notePrompt(id, true)
}

// NoteHookPrompt is NotePrompt for the UserPromptSubmit hook. For a manager or worker session the
// hook also fires for messages the daemon injects, which must not reorder the sidebar, so the
// prompt time is left alone there.
func (m *Manager) NoteHookPrompt(id string) error {
	rec, err := m.store.GetSession(id)
	bump := err != nil || !QuietRole(rec)
	return m.notePrompt(id, bump)
}

func (m *Manager) notePrompt(id string, bump bool) error {
	m.event(id, "prompt", "", "", "")
	m.mu.Lock()
	now := m.now()
	m.mu.Unlock()
	if !bump {
		return nil
	}
	return m.update(id, func(r *store.Session) { r.LastPromptAt = now })
}

// Busy counts live sessions whose agent is mid-turn (working) or waiting on a
// tool approval. Finished, stopped and idle-waiting sessions are not busy.
func (m *Manager) Busy() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, lv := range m.live {
		if lv.proc == nil {
			continue
		}
		if ex, _ := lv.proc.Exited(); ex {
			continue
		}
		if lv.sm.Busy() {
			n++
		}
	}
	return n
}

// Get returns one session.
func (m *Manager) Get(id string) (Row, error) {
	if row, ok := m.liveRow(id); ok {
		return row, nil
	}
	rec, err := m.store.GetSession(id)
	if err != nil {
		return Row{}, err
	}
	return storedRow(rec), nil
}

// RowOf is what Get returns for a session whose record the caller has just read: the live session
// when it runs, else that record, which is not read again.
func (m *Manager) RowOf(rec store.Session) Row {
	if row, ok := m.liveRow(rec.ID); ok {
		return row
	}
	return storedRow(rec)
}

// liveRow is the row of a running session; ok is false when it does not run.
func (m *Manager) liveRow(id string) (Row, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	lv := m.live[id]
	if lv == nil {
		return Row{}, false
	}
	row := Row{Session: lv.rec, Git: lv.git, Actions: actionsFor(lv.rec)}
	row.Exited, _ = lv.proc.Exited()
	return row, true
}

// storedRow is the row of a session that does not run, from its record.
func storedRow(rec store.Session) Row {
	return Row{Session: rec, Actions: actionsFor(rec)}
}

// Rename changes the display name.
func (m *Manager) Rename(id, name string) error {
	return m.update(id, func(rec *store.Session) { rec.Name = name })
}

// RenameFrom changes the display name only while it is still from, so a name the owner typed in
// the meantime is kept. It reports whether the name changed.
func (m *Manager) RenameFrom(id, from, to string) (bool, error) {
	changed := false
	err := m.update(id, func(rec *store.Session) {
		if rec.Name == from {
			rec.Name, changed = to, true
		}
	})
	return changed, err
}

// Kill stops the process and leaves the session in the list.
func (m *Manager) Kill(id string) error {
	m.mu.Lock()
	lv := m.live[id]
	m.mu.Unlock()
	if lv != nil && lv.proc != nil {
		_ = lv.proc.Kill()
	}
	return m.Report(id, status.Event{Kind: status.Killed, Source: "kill"})
}

// Close stops the session and moves it to history.
func (m *Manager) Close(id string) error {
	_ = m.Kill(id)
	if err := m.update(id, func(rec *store.Session) { rec.Closed = true }); err != nil {
		return err
	}
	m.event(id, "closed", "", "", "")
	_ = os.Remove(MCPConfigPath(id)) // may hold resolved skill secrets
	m.mu.Lock()
	delete(m.live, id)
	delete(m.typed, id)
	delete(m.viewing, id)
	m.mu.Unlock()
	return nil
}

// Remove deletes the session record and stops it.
func (m *Manager) Remove(id string) error {
	// Drop the live entry first so the exit watcher cannot save the record
	// again after it is deleted.
	m.mu.Lock()
	lv := m.live[id]
	delete(m.live, id)
	delete(m.typed, id)
	delete(m.viewing, id)
	m.mu.Unlock()
	if lv != nil && lv.proc != nil {
		_ = lv.proc.Kill()
	}
	_ = os.Remove(MCPConfigPath(id))
	_ = os.Remove(chatHistoryPath(id))
	if rec, err := m.store.GetSession(id); err == nil && rec.Policy == PolicyReadOnly {
		if readonly.IsScratch(rec.Worktree) && rec.RepoPath != "" {
			_ = readonly.RemoveScratch(rec.RepoPath, rec.Worktree)
		}
		readonly.RemoveBaseline(id)
	}
	return m.store.DeleteSession(id)
}

// Attach returns the live terminal of a session.
func (m *Manager) Attach(id string) (*engine.Proc, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	lv := m.live[id]
	if lv == nil || lv.proc == nil {
		return nil, fmt.Errorf("session %s is not running", id)
	}
	proc, ok := lv.proc.(*engine.Proc)
	if !ok {
		return nil, fmt.Errorf("session %s is a chat, not a terminal", id)
	}
	return proc, nil
}

// Chat returns the live conversation of a chat session.
func (m *Manager) Chat(id string) (*chat.Chat, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	lv := m.live[id]
	if lv == nil || lv.chat == nil {
		return nil, fmt.Errorf("session %s is not a running chat", id)
	}
	return lv.chat, nil
}

// Thread is a session's conversation as it is now: the running chat's, with a message still being
// written, or else the one saved when its last turn ended. A terminal session has none.
func (m *Manager) Thread(id string) []chat.Message {
	if ch, err := m.Chat(id); err == nil {
		return ch.Snapshot().Messages
	}
	return chat.LoadThread(chatHistoryPath(id))
}

// NoteInput records that the user typed in a session, for the timesheet.
func (m *Manager) NoteInput(id string) {
	m.mu.Lock()
	m.typed[id] = m.now()
	m.mu.Unlock()
}

// SetViewing replaces the set of sessions the user can see; an empty list
// means nothing is on screen. Clients repeat the call while visible, and an
// entry still expires after a few seconds so a crashed client does not keep
// suppressing notifications.
func (m *Manager) SetViewing(ids []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	m.viewing = make(map[string]time.Time, len(ids))
	for _, id := range ids {
		m.viewing[id] = now
	}
}

// SetViewingWork replaces the set of work items whose request page is on screen. Each tick one
// of them is on screen, a viewed second is recorded against the work (activity session id
// WorkViewSession(id)), so the time the owner spends on a request page counts as theirs.
func (m *Manager) SetViewingWork(ids []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	m.viewingWork = make(map[string]time.Time, len(ids))
	for _, id := range ids {
		if id != "" {
			m.viewingWork[id] = now
		}
	}
}

// WorkViewSession is the activity session id under which viewed time of a work item's request
// page is recorded.
func WorkViewSession(workID string) string { return "work:" + workID }

// recordWorkViewing adds a viewed second for every work item still on screen.
func (m *Manager) recordWorkViewing(now time.Time, bucket int64) {
	m.mu.Lock()
	ids := shownSince(m.viewingWork, now)
	m.mu.Unlock()
	for _, id := range ids {
		repo := ""
		if w, err := m.store.GetWork(id); err == nil {
			repo = w.Repo
		}
		_ = m.store.AddActivity(store.Activity{Bucket: bucket, SessionID: WorkViewSession(id), Repo: repo, ViewedSec: 1})
	}
}

// isViewed reports whether a client showed the session recently. Callers hold mu.
func (m *Manager) isViewed(id string, now time.Time) bool {
	t, ok := m.viewing[id]
	return ok && now.Sub(t) < ShownFor
}

// ShownFor is how long a client's report of what is on screen holds. Clients repeat it every
// two seconds while visible, so a crashed one stops counting soon.
const ShownFor = 4 * time.Second

// OnScreen is what a client showed within the last few seconds: the sessions on screen and the
// work items whose request page is, each sorted.
func (m *Manager) OnScreen() (ids, workIDs []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	return shownSince(m.viewing, now), shownSince(m.viewingWork, now)
}

// shownSince is the sorted ids of shown that a client reported within ShownFor of now.
func shownSince(shown map[string]time.Time, now time.Time) []string {
	var ids []string
	for id, t := range shown {
		if now.Sub(t) < ShownFor {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

// TypedWithin reports whether the user typed in the session (NoteInput) within d.
func (m *Manager) TypedWithin(id string, d time.Duration) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.typed[id]
	return ok && m.now().Sub(t) < d
}

// Now reads the manager's clock: SetClock's, else time.Now.
func (m *Manager) Now() time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.now()
}

// Tick refreshes status fallbacks, git summaries, and activity.
func (m *Manager) Tick() {
	cfg, err := m.store.LoadConfig()
	if err != nil {
		return
	}
	m.mu.Lock()
	now := m.now()
	ids := make([]string, 0, len(m.live))
	for id := range m.live {
		ids = append(ids, id)
	}
	m.mu.Unlock()
	bucket := now.Unix() / 60
	if cfg.ActivityLog {
		m.recordWorkViewing(now, bucket)
	}
	for _, id := range ids {
		m.mu.Lock()
		lv := m.live[id]
		if lv == nil || lv.proc == nil {
			m.mu.Unlock()
			continue
		}
		// Process exit is not read here: watchExit is the one place that reports it.
		exited, _ := lv.proc.Exited()
		var evs []status.Event
		if !exited {
			if lv.chat != nil {
				evs = chatEvents(lv.chat)
			} else if ev, ok := outputEvent(lv.proc, now); ok {
				evs = append(evs, ev)
			}
		}
		tr := m.applyLocked(lv, now, evs...)
		tr = status.Combine(tr, m.settleLocked(lv, now))
		rec := lv.rec
		dir := rec.Worktree
		if dir == "" {
			dir = rec.RepoPath
		}
		typed := now.Sub(m.typed[id]) < time.Second
		viewed := m.isViewed(id, now)
		gitDue := !exited && now.Sub(lv.gitAt) >= gitEvery
		if gitDue {
			lv.gitAt = now
		}
		prevGit := lv.git
		m.mu.Unlock()
		if gitDue && dir != "" {
			if sum, err := gitx.Status(dir); err == nil && !sum.Equal(prevGit) {
				sum.Files = nil
				m.mu.Lock()
				if cur := m.live[id]; cur != nil {
					cur.git = sum
				}
				m.mu.Unlock()
				m.bus.Publish(events.Event{Type: "git", Data: map[string]any{"id": id, "git": sum}})
			}
		}
		m.commit(rec, tr, viewed)
		if cfg.ActivityLog {
			a := store.Activity{Bucket: bucket, SessionID: id, Repo: rec.Repo, Tool: rec.Tool}
			if typed {
				a.TypedSec = 1
			}
			if viewed {
				a.ViewedSec = 1
			}
			if rec.Status == StatusWorking {
				a.AgentSec = 1
			}
			if a.TypedSec+a.ViewedSec+a.AgentSec > 0 {
				_ = m.store.AddActivity(a)
			}
		}
	}
}

func (m *Manager) publish(rec store.Session, notify bool) {
	if QuietRole(rec) {
		notify = false // the work item owns notifications for its sessions
	}
	m.bus.Publish(events.Event{Type: "session", Data: Row{Session: rec, Actions: actionsFor(rec)}})
	if notify && !configOrEmpty(m.store).Notify {
		notify = false
	}
	if notify && (rec.Status == StatusWaiting || rec.Status == StatusApproval || rec.Status == StatusFinished) {
		m.bus.Publish(events.Event{Type: "notify", Data: map[string]string{
			"id": rec.ID, "name": rec.Name, "status": rec.Status,
		}})
	}
}

func (m *Manager) update(id string, fn func(*store.Session)) error {
	m.mu.Lock()
	lv := m.live[id]
	var rec store.Session
	if lv != nil {
		fn(&lv.rec)
		rec = lv.rec
		m.mu.Unlock()
	} else {
		m.mu.Unlock()
		var err error
		rec, err = m.store.GetSession(id)
		if err != nil {
			return err
		}
		fn(&rec)
	}
	if err := m.saveCurrent(rec); err != nil {
		return err
	}
	m.publish(rec, false)
	return nil
}

// saveCurrent stores a session record. Callers copy the live record under mu and save after
// releasing it, so two of them (a status change, a rename, Close) can reach the store out of order
// and an older copy would overwrite a newer one. This saves what the live record holds at the
// moment of the save, and never lets a copy taken before Close reopen the closed row.
func (m *Manager) saveCurrent(rec store.Session) error {
	m.saveMu.Lock()
	defer m.saveMu.Unlock()
	m.mu.Lock()
	lv := m.live[rec.ID]
	if lv != nil {
		rec = lv.rec
	}
	m.mu.Unlock()
	if lv == nil && !rec.Closed {
		if cur, err := m.store.GetSession(rec.ID); err == nil && cur.Closed {
			return nil
		}
	}
	return m.store.SaveSession(rec)
}

// Restore relaunches sessions that were still open when the daemon last quit.
func (m *Manager) Restore() error {
	rows, err := m.store.ListSessions(false)
	if err != nil {
		return err
	}
	for _, rec := range rows {
		if rec.Status == StatusFinished || rec.Status == StatusStopped {
			continue
		}
		dir := rec.Worktree
		if dir == "" {
			dir = rec.RepoPath
		}
		if dir == "" {
			dir = paths.ChatDir()
		}
		if err := m.ensureScratch(rec); err != nil {
			slog.Warn("restoring read-only session", "session", rec.ID, "err", err)
		}
		proc, err := m.launch(configOrEmpty(m.store), &rec, dir, "", resumeConversation)
		if err != nil {
			rec, _ = applyStored(rec, m.timeNow(), status.Event{Kind: status.LaunchFailed, Source: "restore"})
			_ = m.store.SaveSession(rec)
			continue
		}
		sm := status.FromRecord(rec.Status, rec.HookState, rec.StatusSource, rec.StateAt, rec.ExitCode)
		m.mu.Lock()
		m.live[rec.ID] = m.liveFor(rec, proc, sm)
		m.mu.Unlock()
		m.noteAgentSession(rec.ID)
		go m.watchExit(rec.ID, proc)
	}
	return nil
}

func configOrEmpty(st store.API) config.Config {
	cfg, err := st.LoadConfig()
	if err != nil {
		return config.Default()
	}
	return cfg
}

// StartTerminal runs an auxiliary command (editor, lazygit, setup) on a PTY
// that is not a session.
func (m *Manager) StartTerminal(kind, dir string, argv []string) (string, error) {
	if dir == "" {
		dir = paths.Home()
	}
	if len(argv) == 0 {
		return "", fmt.Errorf("terminal needs a command")
	}
	if _, err := exec.LookPath(argv[0]); err != nil && !strings.Contains(argv[0], "/") {
		return "", fmt.Errorf("%s is not installed", argv[0])
	}
	proc, err := engine.Start(argv, dir, childEnv(), 120, 32)
	if err != nil {
		return "", err
	}
	tid := id.New()
	m.mu.Lock()
	m.terms[tid] = &term{id: tid, kind: kind, proc: proc}
	m.mu.Unlock()
	go func() {
		<-proc.Done()
		// Keep the exited terminal briefly so a viewer that attaches late
		// still gets the final output and exit code.
		time.Sleep(time.Minute)
		m.mu.Lock()
		delete(m.terms, tid)
		m.mu.Unlock()
	}()
	return tid, nil
}

// Terminal returns an auxiliary PTY.
func (m *Manager) Terminal(id string) (*engine.Proc, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.terms[id]
	if t == nil {
		return nil, fmt.Errorf("terminal %s not found", id)
	}
	return t.proc, nil
}

// Shutdown stops every child. Records stay open so the next daemon can resume them.
func (m *Manager) Shutdown() {
	m.mu.Lock()
	m.stopping = true
	var procs []runner
	for _, lv := range m.live {
		if lv.proc != nil {
			_ = lv.proc.Kill()
			procs = append(procs, lv.proc)
		}
		_ = m.store.SaveSession(lv.rec)
	}
	for _, t := range m.terms {
		if t.proc != nil {
			_ = t.proc.Kill()
			procs = append(procs, t.proc)
		}
	}
	m.mu.Unlock()
	deadline := time.After(3 * time.Second)
	for _, p := range procs {
		select {
		case <-p.Done():
		case <-deadline:
			return
		}
	}
}

func actionsFor(rec store.Session) []string {
	acts := []string{"open", "rename", "ship", "model", "close", "remove"}
	if agents.HasChat(rec.Tool) && !Restricted(rec) {
		acts = append(acts, "view") // switch between the terminal and the chat view
	}
	if rec.ExitCode != nil && *rec.ExitCode != 0 {
		acts = append(acts, "retry")
	}
	return acts
}

func firstWords(s string, n int) string {
	fields := strings.Fields(s)
	if len(fields) > n {
		fields = fields[:n]
	}
	return strings.Join(fields, " ")
}

// Workdir is the directory a session's git commands should use.
func Workdir(rec store.Session) string {
	if rec.Worktree != "" {
		return rec.Worktree
	}
	return rec.RepoPath
}

// seedHistory writes the thread of a conversation the agent already has, read
// from the agent's own transcript, so a session switched to the chat view does
// not open empty.
func seedHistory(sess store.Session, history string) {
	if sess.Tool != agents.Claude {
		return // Grok replays its conversation itself when it is loaded
	}
	path := agents.ClaudeTranscript(sess.ProviderSession)
	if path == "" {
		return
	}
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	if msgs := chat.FromClaudeTranscript(f); len(msgs) > 0 {
		chat.SaveHistory(history, msgs, chat.Totals{})
	}
}

// SetChrome turns Claude in Chrome on or off for a Claude session. The agent is restarted on
// the same conversation (--resume), since the flag only applies at launch; a turn in progress
// is cut short.
func (m *Manager) SetChrome(id string, on bool) (Row, error) {
	row, err := m.Get(id)
	if err != nil {
		return Row{}, err
	}
	if row.Tool != agents.Claude {
		return Row{}, fmt.Errorf("Claude in Chrome needs a Claude session, not %s", row.Tool)
	}
	if Restricted(row.Session) {
		return Row{}, errRestricted("Claude in Chrome")
	}
	if row.Chrome == on {
		return row, nil
	}
	rec := row.Session
	rec.Chrome = on
	state := "off"
	if on {
		state = "on"
	}
	m.event(id, "chrome", "", state, "")
	return m.relaunch(rec, "", true)
}

// SetMode switches a session between its terminal and the chat view. The agent
// is restarted on the same conversation (--resume), so nothing it knows is lost;
// a turn in progress is cut short.
func (m *Manager) SetMode(id, want string) (Row, error) {
	row, err := m.Get(id)
	if err != nil {
		return Row{}, err
	}
	cfg, err := m.store.LoadConfig()
	if err != nil {
		return Row{}, err
	}
	if want == "" {
		return Row{}, fmt.Errorf("mode must be %s or %s", ModeChat, ModeTerminal)
	}
	mode, err := resolveMode(cfg, want, row.Tool)
	if err != nil {
		return Row{}, err
	}
	if mode != ModeChat && Restricted(row.Session) {
		return Row{}, errRestricted("The terminal view")
	}
	if mode == row.Mode {
		return row, nil
	}
	rec := row.Session
	rec.Mode = mode
	m.event(id, "mode", row.Mode, mode, "")
	return m.relaunch(rec, "", true)
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// scratchRequest reports whether a create request is for a read-only session that works in a
// scratch worktree: read-only, in a repo, and without a branch of its own to look at. It never
// gets a branch, a named worktree or copied ignored files.
func scratchRequest(req CreateRequest) bool {
	return req.Policy == PolicyReadOnly && !req.NoRepo && req.Branch == ""
}

// IsScratch reports whether a session works in a scratch worktree: read-only, no branch, and a
// folder guild made for it. Such a session has no branch to merge or clean up.
func IsScratch(rec store.Session) bool {
	return rec.Policy == PolicyReadOnly && rec.Branch == "" && readonly.IsScratch(rec.Worktree)
}

// ensureScratch brings back the scratch worktree of a read-only session when it is gone (closed
// and cleaned up, or deleted by hand), at a fresh copy of its base, and takes a new baseline.
func (m *Manager) ensureScratch(rec store.Session) error {
	if !IsScratch(rec) || rec.RepoPath == "" {
		return nil
	}
	if _, err := os.Stat(rec.Worktree); err == nil {
		return nil
	}
	base := rec.BaseBranch
	if base == "" {
		base = gitx.DefaultBranch(rec.RepoPath)
	}
	_ = gitx.FetchOrigin(rec.RepoPath)
	base = gitx.FreshBase(rec.RepoPath, base)
	if err := readonly.CreateScratch(rec.RepoPath, rec.Worktree, base); err != nil {
		return err
	}
	m.recordBaseline(rec.ID, rec.Worktree)
	return nil
}

// recordBaseline saves what a read-only session's tree looks like before it runs, for the
// tripwire. A folder that is not a git work tree has nothing to compare.
func (m *Manager) recordBaseline(id, dir string) {
	if !gitx.IsRepo(dir) {
		return
	}
	if b, err := readonly.TakeBaseline(dir); err == nil {
		_ = readonly.SaveBaseline(id, b)
	}
}
