package daemon

import (
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/nickreck/guild/cloudapi/wire"
	"github.com/nickreck/guild/internal/analytics"
	"github.com/nickreck/guild/internal/chat"
	"github.com/nickreck/guild/internal/cloudsync"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/github"
	"github.com/nickreck/guild/internal/issues"
	"github.com/nickreck/guild/internal/memory"
	"github.com/nickreck/guild/internal/recap"
	"github.com/nickreck/guild/internal/rubrics"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/ship"
	"github.com/nickreck/guild/internal/skills"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/update"
	"github.com/nickreck/guild/internal/usage"
	"github.com/nickreck/guild/internal/work"
)

// shape describes one operation beyond its method and path. req and res are
// zero values of the Go types the handler decodes and encodes; schemas are
// derived from them by reflection so the document cannot drift from the code.
type shape struct {
	summary string
	query   []string
	req     any
	res     any
	reqDoc  string // extra contract text for the request body
}

// memoryHits is the element type returned by memory search (unexported in its package).
func memoryHits() reflect.Type {
	m, _ := reflect.TypeOf((*memory.Service)(nil)).MethodByName("Search")
	return m.Type.Out(0)
}

func shapes() map[string]shape {
	hits := reflect.New(reflect.StructOf([]reflect.StructField{{
		Name: "Hits", Type: memoryHits(), Tag: `json:"hits"`,
	}})).Elem().Interface()
	return map[string]shape{
		"POST /v1/sessions": {summary: "Create a session. 409 with budget_warning when over budget; resend with confirm_budget true to proceed. 400 when the session cannot be started (the reason is in error).",
			req: sessions.CreateRequest{}, res: sessions.Row{}},
		"POST /v1/sessions/preflight": {summary: "Check a create request: branch and worktree conflicts, alternatives, budget warning. 400 when the request could not start at all.",
			req: sessions.CreateRequest{}, res: sessions.Preflight{}},
		"GET /v1/update":                              {summary: "Whether Homebrew has a newer Guild, after refreshing Homebrew; the answer is kept for an hour (five minutes when Homebrew could not be reached). refresh=1 ignores the kept answer and asks again. state, error and the rest describe a background install.", query: []string{"refresh"}, res: update.Info{}},
		"POST /v1/quit":                               {summary: "Stop the daemon. when is now (default), idle (wait until no session is working or waiting for approval; pending is true while waiting) or cancel (drop a scheduled idle quit).", req: QuitRequest{}, res: QuitReply{}},
		"GET /v1/health":                              {summary: "Liveness, version, API version, and whether an idle quit is scheduled.", res: HealthReply{}},
		"GET /v1/sessions":                            {summary: "List open sessions. closed=1 lists closed tasks instead: sessions with no work item that are not a manager, worker or reviewer, newest first, at most limit (default 200, at most 1000); pr_state on each says MERGED or CLOSED when its pull request ended. 400 when limit is not a positive number (a larger one is capped at 1000).", query: []string{"closed", "limit"}, res: SessionList{}},
		"GET /v1/sessions/stats":                      {summary: "Per session, keyed by id: the current pull request (open, else newest) with its CI state and checks passed of total, and the session cost at list price and total tokens. For the session list.", res: SessionListStats{}},
		"GET /v1/sessions/{id}":                       {summary: "One session. 404 when it does not exist.", res: sessions.Row{}},
		"GET /v1/cost":                                {summary: "One session's tokens by kind and list-price cost; query session picks it, default is the session that last had usage. Cost is unavailable, never $0.00, when nothing is priced; unpriced_models lists what was left out.", query: []string{"session"}, res: usage.SessionCost{}},
		"POST /v1/usage/ingest":                       {summary: "The tokens hook reports a finished turn: a Cursor turn is stored as one row per generation id; a Claude session total only refreshes the transcript read.", req: UsageIngestRequest{}, res: UsageIngestReply{}},
		"POST /v1/sessions/{id}/resize":               {summary: "Tell a running session's terminal its new size (attach streams can send an R frame instead). 400 unless cols and rows are positive; 404 when the session has no running terminal.", req: ResizeRequest{}},
		"GET /v1/settings":                            {summary: "Every setting. keymap holds only the user's overrides of the key_style preset (vim or classic; the presets are internal/config/keymap_vim.json and keymap_classic.json); audience is engineer or domain_expert, empty meaning engineer.", res: config.Config{}},
		"POST /v1/settings":                           {summary: "Set one setting by key; returns the new settings. 400 for an unknown key or a value the setting does not take.", req: SettingRequest{}, res: config.Config{}},
		"GET /v1/models":                              {summary: "Models from every installed tool. While Grok Build refuses the account and a distinct Cursor Agent is installed, the grok models are Cursor Agent's.", res: ModelList{}},
		"POST /v1/models/default":                     {summary: "Set the default model (and tool). 400 without a model or for one the setting does not take.", req: DefaultModelRequest{}, res: config.Config{}},
		"GET /v1/repos":                               {summary: "Known repos and the active one.", res: RepoList{}},
		"POST /v1/repos":                              {summary: "Add a repo by path, or clone one by url (into repos_dir, or ~/src). The reply is the existing entry when the path is already known; a name that is taken gets -2, -3 and so on. 400 when the path is not a git repository, the clone fails or the title is over 60 characters.", req: RepoAddRequest{}, res: RepoAddReply{}},
		"PATCH /v1/repos/{name}/deploy":               {summary: "Set the GitHub Actions workflow that deploys a repo (workflow: its file name, like cloud-deploy.yml, or its name; trimmed, at most 200 characters); an empty workflow clears it. A deployment bug's fix counts as fixed once a run of it succeeds on the fix's merge commit or a later commit of the default branch. A repo found under repos_dir is saved to the list. 400 for a workflow over 200 characters; 404 for an unknown repo.", req: RepoDeployRequest{}, res: config.Repo{}},
		"PATCH /v1/repos/{name}":                      {summary: "Set a repo's display name (title, 1 to 60 characters); an empty title clears it. The name stays the identifier. 400 for a longer title; 404 for an unknown repo.", req: RepoPatchRequest{}, res: config.Repo{}},
		"GET /v1/rubrics":                             {summary: "The rubrics by use (code-review, estimating, routing): the owner's markdown (.md) and Python scripts (.py) in $GUILD_HOME/rubrics/USE and the ones that ship with Guild (default true; a file of the same name of the owner's replaces it), sorted by name, each with disabled true when switched off. Every rubric that is on applies to every project. migration_error, when present, says why moving the old rubric settings into files failed at the daemon's start (they are unchanged and the next start tries again).", res: RubricUseList{}},
		"POST /v1/rubrics/{use}":                      {summary: "Add a rubric file to a use. file is the name with .md (or .markdown) or .py; the file is stored with .md or .py. A taken name gets \" 2\", \" 3\" and so on; a name that ships with Guild replaces the shipped one. 400 for an invalid name or content, 404 for an unknown use. New work items use the files; work in progress keeps the rubrics it started with.", req: RubricFileCreate{}, res: rubrics.File{}},
		"PUT /v1/rubrics/{use}/{file}":                {summary: "Replace a rubric file's content, and rename it when file is set and differs. A rename cannot change between markdown and Python. 404 when the file is missing, 409 when the new name is taken, 400 for a rubric that ships with Guild.", req: RubricFileSave{}, res: rubrics.File{}},
		"DELETE /v1/rubrics/{use}/{file}":             {summary: "Remove a rubric file. Work in progress keeps its copy. 404 when the file is missing; 400 for a rubric that ships with Guild (switch it off instead)."},
		"PUT /v1/rubrics/{use}/{file}/enabled":        {summary: "Switch a rubric on or off, one of your files or one that ships with Guild. A rubric that is off is left out of new work items; work in progress keeps its copy. 404 when there is no such rubric.", req: RubricEnabled{}, res: RubricEnabled{}},
		"GET /v1/skills":                              {summary: "The skill library: each skill with whether its secrets are set (never their values).", res: SkillList{}},
		"POST /v1/skills":                             {summary: "Add a skill (instructions are added by import). Settings hold secret references (keychain:NAME, env:NAME), never values; a literal credential is refused. 400 for an invalid skill; 409 when the id exists.", req: config.Skill{}, res: SkillView{}},
		"POST /v1/skills/import":                      {summary: "Add a skill from a folder or .zip on this Mac: a Claude Code skill folder (with SKILL.md), a folder of skills, or a plugin folder. The files are copied into $GUILD_HOME/skills/ID/plugin. 400 for a path that is not absolute, an id that is not a slug, path traversal in a zip, a source over the size limit, or nothing to import; 409 when the id exists.", req: SkillImportRequest{}, res: SkillImportReply{}},
		"GET /v1/skills/{id}":                         {summary: "One skill, with secrets: [{name, ref, set}]. 404 when there is none.", res: SkillView{}},
		"PATCH /v1/skills/{id}":                       {summary: "Change the fields of a skill that are sent (id and plugin cannot change). 400 for an invalid result (a literal credential, for one); 404 when there is none.", req: SkillPatch{}, res: SkillView{}},
		"DELETE /v1/skills/{id}":                      {summary: "Remove a skill, its files and its keychain items. 404 when there is none; 409 while an open session uses it."},
		"GET /v1/skills/{id}/docs":                    {summary: "The skills (SKILL.md files) in the skill's plugin, with their markdown. 404 when the skill does not exist.", res: SkillDocList{}},
		"PUT /v1/skills/{id}/docs/{name}":             {summary: "Write or replace plugin/skills/NAME/SKILL.md (name: lowercase letters, digits, dashes). Markdown without front matter gets a name and a description. Creates the plugin when the skill has none. Other files of that skill are kept. 400 for a name that is not a slug or markdown over the size limit; 404 when the skill does not exist.", req: SkillDocWrite{}, res: skills.Doc{}},
		"DELETE /v1/skills/{id}/docs/{name}":          {summary: "Remove one skill's folder from the plugin. 404 when the skill or that folder is not there."},
		"PUT /v1/skills/{id}/secrets/{name}":          {summary: "Set a keychain secret the skill refers to (keychain:NAME). Write-only: the value is stored in the macOS login Keychain and never returned. The skill is the owner's of that id, else one a synced repo shares (repo, owner/repo, says which when several do; 409 without it), whose secrets are kept apart from the owner's own. 400 when the Keychain refuses it; 404 when the skill does not exist or has no such reference.", query: []string{"repo"}, req: SecretRequest{}, res: SecretStatus{}},
		"DELETE /v1/skills/{id}/secrets/{name}":       {summary: "Remove a keychain secret of the skill (the owner's, else a shared one, as for PUT). 404 when the skill does not exist or has no such reference.", query: []string{"repo"}, res: SecretStatus{}},
		"GET /v1/repos/{name}/prs":                    {summary: "The repo's open pull requests, newest first, each with ci (failing, pending, passing or none), review (gh's reviewDecision: CHANGES_REQUESTED, APPROVED, REVIEW_REQUIRED or empty) and draft. It fetches from the remote first, when it can. When GitHub cannot be asked (no remote, gh not signed in) the reply is still 200 with prs empty and error saying why. 404 for an unknown repo.", res: RepoPRList{}},
		"POST /v1/repos/active":                       {summary: "Set the active repo; an empty name clears it. 400 for an unknown repo. The reply is {active}.", req: ActiveRepoRequest{}},
		"GET /v1/cloud":                               {summary: "Cloud sync: the cloud address in use (cloud_url, else the one shipped with Guild; empty means there is none and nothing connects) and whether cloud_url overrides the shipped one, whether this Mac is signed in and as whom, its machine id and name, a sign-in in progress, and every repo with its GitHub slug, whether it can sync (a github.com origin), whether sync is on and its feed open, and its last error. Reads nothing remote.", res: cloudsync.Status{}},
		"GET /v1/cloud/telemetry":                     {summary: "The usage report this Mac sends the cloud every 5 minutes while signed in, made now even when signed out, so you can read exactly what is sent: report holds the machine id, app and macOS versions, architecture, audience, the agent tools switched on, how many projects are imported and how many sync, the open commissions and sessions, and the month's estimated spend in micro-dollars, in all and per tool. It names no project, path, person, code or secret. signed_in says whether it is being sent; last_sent_at is when the cloud last took it since the daemon started (absent before). estimates is the cost history sent with it, one record of numbers, ids and fixed words per finished piece and per commission: how many pieces and commissions it would send now, when the cloud last took them (last_sent_at), when the cloud fitted the estimate model this Mac holds (model_fitted_at), whether that model was fitted on records (model_basis history) or is the shipped starting point (defaults), and the newest piece and commission record exactly as sent. Reads nothing remote.", res: cloudsync.TelemetryPreview{}},
		"POST /v1/cloud/signin":                       {summary: "Start signing in with GitHub's device flow: enter user_code at verification_uri, then poll. 409 without a cloud address; 502 when GitHub cannot be reached.", res: cloudsync.SignIn{}},
		"POST /v1/cloud/signin/poll":                  {summary: "Ask once whether the code was entered (no sooner than interval seconds; an early poll is answered pending without asking GitHub). status is pending, signed_in (the tokens are saved in the Keychain and syncing starts), expired or denied. 409 when no sign-in is in progress.", res: cloudsync.SignInPoll{}},
		"POST /v1/cloud/signout":                      {summary: "Remove the cloud tokens from the Keychain, close the feeds and forget the mirror. The machine id is kept. Returns the status.", res: cloudsync.Status{}},
		"POST /v1/cloud/repos":                        {summary: "Turn cloud sync on or off for a repo (by name). Only a repo with a github.com origin can sync (400 otherwise; 404 for an unknown repo). Turned off, its records are deleted from the cloud and its mirror forgotten. Returns the status.", req: CloudRepoRequest{}, res: cloudsync.Status{}},
		"GET /v1/cloud/records":                       {summary: "The mirrored records of the synced repos that are not deleted, every machine's: of repo (a slug, owner/repo) and kind (work, session, chat, todo, memory, repo_settings) when given, in each repo's seq order. mine marks this Mac's own.", query: []string{"repo", "kind"}, res: CloudRecords{}},
		"GET /v1/cloud/presence":                      {summary: "Who else is looking at the synced repos' commissions and sessions now, as each repo's open feed last said: every account's other machines, this Mac left out. repo is the slug, kind and id the item, active whether that person typed or sent in it within the last minute, since when they started looking. The bus announces a change as a cloud event with presence changed. 503 when cloud sync is not running.", res: CloudPresence{}},
		"POST /v1/viewing":                            {summary: "Say what this client shows now; repeat it every two seconds while visible, since each report expires after 4 seconds. ids are the sessions on screen and work_ids the work items whose request page is (each second one is, a viewed second counts against it). cloud are other machines' synced items on screen, {repo (owner/repo), kind (work or session), id}. The cloud is told of the sessions and commission pages this Mac pushed (never a private session) and of the cloud items, in the repos that sync. 400 for a cloud item with a bad repo, kind or id.", req: ViewingRequest{}},
		"POST /v1/cloud/commands":                     {summary: "Send a command through the cloud to the machine that owns its target (kind machine: one of your own machines, id its machine id). The cloud's refusals keep their status and code (403 repo or machine, 404 no such record, 400 bad args); 409 when this Mac does not sync the repo or there is no cloud address, 401 when not signed in. Returns the command; poll it for its result.", req: CloudCommandRequest{}, res: wire.Command{}},
		"GET /v1/cloud/commands/{owner}/{name}/{cid}": {summary: "A command sent in the synced repo owner/name, with its status (pending, done, rejected or failed) and message once the owning machine has run it.", res: wire.Command{}},
		"GET /v1/cloud/approvals":                     {summary: "Every rubric, skill and memory rule the synced repos share, with what this Mac makes of it: state ready, needs_secret (used, but a session with it needs the secrets reason names, set with PUT /v1/skills/{id}/secrets/{name}?repo=), needs_approval (a Python rubric, or a skill with MCP servers, allow_commands or env: unused until this exact content, by sha256, is approved), local_wins (the owner's own of that name is used) or invalid (a shared skill may not read the environment with env: references). content is what to read before approving.", res: CloudApprovals{}},
		"POST /v1/cloud/approvals":                    {summary: "Approve shared content that needs approval (approved true), by its sha256, or withdraw an approval. Changed content has another sha256 and needs approving again. 404 when no synced repo shares content needing approval with that sha256. Returns the items.", req: CloudApprovalRequest{}, res: CloudApprovals{}},
		"POST /v1/cloud/share":                        {summary: "Put one of the owner's rubrics (use and file), skills (id; secret references only, without projects or plugin) or the repo's memory rule from projects.toml (never a path) in the synced repo's shared settings, replacing the one of that name, or take it out (remove). Returns the shared settings the cloud keeps. 404 when there is nothing of that name, 400 for a request naming none, 409 when the repo does not sync.", req: cloudsync.ShareRequest{}, res: cloudsync.SettingsBody{}},
		"POST /v1/todos/{id}":                         {summary: "Change fields of a todo. priority is 0 (none) to 3 (high), and a value outside that is clamped; session_id links a session (a to-do with no repo takes the session's); work_id links a commission (400 when it does not exist). Setting done on a to-do with a GitHub issue closes the issue (reopening reopens it) in the background; issue_state follows once GitHub accepted it, and stays as it was when gh fails. 404 for an unknown to-do.", req: TodoChange{}},
		"POST /v1/todos/{id}/issue":                   {summary: "Create a GitHub issue from the to-do (title: its title, body: its notes) in its repo and link it: issue_number, issue_url and issue_state OPEN are set and the to-do comes back. From then on finishing the to-do closes the issue, reopening reopens it, and a pull request of a session or commission started from it says Closes #N. 400 when the to-do has no repo or is done; 404 for an unknown to-do; 409 when it already has an issue; 502 with gh's message when GitHub refuses (the to-do is left as it was).", res: store.Todo{}},
		"GET /v1/todos/tags":                          {summary: "Every to-do tag in use with its count, most used first. Pick from these or send new names in a to-do's tags.", res: TagList{}},
		"POST /v1/todos/sync":                         {summary: "Pull GitHub issues of every known repo into to-dos when asked, never in the background: open issues become to-dos, closing an issue finishes its to-do, reopening reopens it. Repos whose issues could not be read are listed in errors.", res: IssueSyncResult{}},
		"POST /v1/todos/{id}/run":                     {summary: "Start a session on the todo's prompt (or its title and notes) and link it. A to-do with a GitHub issue tells the agent to reference it in the pull request (Closes #N). 404 for an unknown to-do; 409 with budget_warning when over budget; resend with confirm_budget true.", req: TodoRunRequest{}, res: sessions.Row{}},
		"POST /v1/sessions/{id}/pin":                  {summary: "Pin or unpin a session. Pinned sessions list first. 400 for an unknown session.", req: PinRequest{}},
		"POST /v1/sessions/{id}/private":              {summary: "Mark a session private or shared. Cloud sync never sends a private session or its chat, and deletes one it sent before. 404 for an unknown session.", req: PrivateRequest{}, res: sessions.Row{}},
		"POST /v1/sessions/{id}/chrome":               {summary: "Turn Claude in Chrome on or off for a Claude session. The agent restarts on the same conversation, so a turn in progress is cut short. 400 for other agents or an unknown session.", req: ChromeRequest{}, res: sessions.Row{}},
		"POST /v1/sessions/{id}/mode":                 {summary: "Switch a session between its terminal and the chat view (mode chat or terminal). The agent restarts on the same conversation, so a turn in progress is cut short. 400 when the agent has no chat view or the session is unknown.", req: ModeRequest{}, res: sessions.Row{}},
		"GET /v1/sessions/{id}/chat":                  {summary: "A chat session's conversation as it is now: messages made of text, thinking and tool parts, working or idle, tool calls waiting for an answer. seq is the sequence number of the last change included; changes after it arrive on GET /v1/events as type chat events (session, seq and the change), and a gap in seq, or a different epoch (the agent was restarted), means a change was missed, so fetch this again. With limit (at most 500) only the last limit messages come back, has_older says earlier ones exist, and active holds earlier messages that still have a running tool call or background command. 400 when limit is not a positive number. 404 when the session is not a running chat.", query: []string{"limit"}, res: chat.Snapshot{}},
		"GET /v1/sessions/{id}/chat/messages":         {summary: "A page of a chat session's thread: up to limit (at most 500) messages immediately before or after the message named by before or after (give exactly one), in thread order, with has_older, has_newer, seq and epoch. limit is required (a larger one is capped at 500). 400 unless exactly one of before and after is given, or for a limit that is missing or not a positive number. 404 when the session is not a running chat or the message is unknown.", query: []string{"before", "after", "limit"}, res: chat.Page{}},
		"POST /v1/sessions/{id}/chat/send":            {summary: "Send a message to a chat session. A message sent while the agent is working is queued. 400 for an empty message (no text and no attachments) or an attachment that cannot be saved; 404 when the session is not a running chat; 409 when the agent has exited.", req: ChatSendRequest{}},
		"POST /v1/sessions/{id}/chat/permission-mode": {summary: "Change how a Claude chat session decides whether to ask before a tool runs. 409 for an unknown mode, an agent without permission modes, an agent that has exited, or a session whose mode its role or policy fixes; 404 when the session is not a running chat.", req: ChatPermissionModeRequest{}},
		"POST /v1/sessions/{id}/chat/interrupt":       {summary: "Stop the turn a chat session is working on; the conversation stays open. 404 when the session is not a running chat; 409 when the agent has exited."},
		"POST /v1/sessions/{id}/chat/permission":      {summary: "Allow or deny the tool call a chat session's permission request asks about; answers (question text to answer) reply to a question the agent asked instead. 404 when the session is not a running chat; 409 when no such request is pending.", req: ChatPermissionRequest{}},
		"GET /v1/tools":                               {summary: "Claude and Grok: where each was found, version, sign-in state, whether it is enabled, and how to install or sign in.", res: ToolList{}},
		"POST /v1/tools/{tool}/install":               {summary: "Run the tool's installer in a helper terminal (attach with GET /v1/terminals/{id}/attach). 400 when there is no automatic installer.", res: ToolInstallReply{}},
		"GET /v1/setup":                               {summary: "What the welcome wizard shows: agents (found, signed in), repos folder, memory wiring, whether Homebrew exists, whether Claude in Chrome is on, whether the wizard was completed, and the saved audience (empty when never chosen).", res: SetupStatus{}},
		"POST /v1/setup/jobs":                         {summary: "Start an installer or sign-in (kind install or login, tool claude or grok; method picks the Claude sign-in: claudeai, the default, console or sso) in the background with no terminal; poll the job. 400 for another kind or tool, a tool with no automatic installer, or a login for a tool that is not installed.", req: SetupJobRequest{}, res: SetupJob{}},
		"GET /v1/setup/jobs/{id}":                     {summary: "One setup job: running, done or failed, with the tail of its output. 404 for an unknown job.", res: SetupJob{}},
		"POST /v1/setup/finish":                       {summary: "Save the wizard's choices (agents, repos folder, default model, spend mode, Claude in Chrome, memory, audience: engineer or domain_expert), wire memory (or unwire it when memory is off) and mark setup complete; returns the settings. A model, spend mode or audience left empty stays as it was. 400 for an unknown agent or audience.", req: SetupFinish{}, res: config.Config{}},
		"POST /v1/tools/{tool}/set":                   {summary: "Change a tool's path, args or fallback model (field path, args or fallback; args is split on spaces). 400 for another field, an unknown tool or a value the setting does not take.", req: ToolSetRequest{}, res: config.Config{}},
		"GET /v1/sessions/{id}/activity": {summary: "The commits and pull requests recorded for the session, each PR with its CI checks and comments, a one-line roll-up, and the last summary. With refresh=1 it first re-reads git and GitHub (gh); a failure to reach them is reported in error and recorded data is still returned. 404 for an unknown session.",
			query: []string{"refresh"}, res: ActivityReply{}},
		"POST /v1/sessions/{id}/model": {summary: "Restart a session on another model. The same tool resumes the conversation; another tool starts a new one, and with handoff summaries on the reply is 409 with a summary to confirm (send confirm true and the summary). A commission's planner may switch to another Claude model on its own conversation, and the switch is written to the commission's ledger as model_changed. 409 for a Grok model or any other tool change on a planner, a builder or reviewer, a planner of a closed commission, and a planner that was closed; 400 for an unknown session.",
			req: ChangeModelRequest{}, res: sessions.Row{}},
		"POST /v1/sessions/{id}/summary": {summary: "Sum the session up as cheaply as possible: refresh the record, then reuse the last summary when nothing changed (source cache), else ask the cheapest Claude model about a short digest (source model), else fall back to the free roll-up (source local). 404 for an unknown session.",
			res: recap.Summary{}},
		"POST /v1/sessions/{id}/ship": {summary: "Commit, push and open a pull request for the session, in the project repo names (default the session's primary project). When the session works on a to-do with a GitHub issue, the primary project's pull request body gets a Closes #N line unless it already names #N. 400 when that fails (nothing to commit, push refused, gh not signed in) or the session does not work in repo; 404 for an unknown session.",
			req: ShipRequest{}, res: ship.Result{},
			reqDoc: "base is the pull request's base branch. When empty it is the session's base branch in that project, then the repository's default branch (origin/HEAD or GitHub's default). title falls back to message, then the branch name."},
		"POST /v1/sessions/{id}/ship/text": {summary: "Draft a commit message and pull request title and body from the changes in the project repo names (default the session's primary project). 400 when the session does not work in repo or the draft fails; 404 for an unknown session.",
			query: []string{"repo"}, res: ship.Text{}},
		"POST /v1/sessions/{id}/merge": {summary: "Merge a pull request of the session: number, else the session's own one in its primary project, else the open one recorded in the project repo names. A merge that ends the session's last open pull request closes it as a refresh would. 400 when gh refuses, there is no pull request to merge, or the session does not work in repo; 404 for an unknown session.",
			req: SessionMergeRequest{}},
		"POST /v1/sessions/{id}/pr": {summary: "Attach the pull request number, looked up in the project repo names (default the session's primary project), and record it; detach true clears the primary project's pull request from the session. 400 when gh cannot find it, the session does not work in repo, or detach names another project; 404 for an unknown session.",
			req: SessionPRRequest{}, res: github.PR{}},
		"POST /v1/issues": {summary: "File a GitHub issue through gh.",
			req: issues.Request{}, res: issues.Result{},
			reqDoc: "kind is bug (default) or feature and becomes the gh label. A non-empty body is required unless template is bug or feature. images are local file paths or data: URIs; image_data carries raw base64 with a name. Images are validated (PNG, JPEG, GIF or WebP, at most 10 MB, at most 5), copied under ~/.guild/issues/, and uploaded as assets of the repository's feedback-attachments prerelease; the issue body shows the uploaded images. If the upload fails the issue is still filed, lists the local paths, and the result's warning says why."},
		"GET /v1/analytics": {summary: "Time and spend report for a window: period day, week, month, quarter or year (default month; page 0 is the current one, 1 the one before), or from/to dates (YYYY-MM-DD, to inclusive); repo narrows it to one project. 400 for a from that is not a date or an idle that is not a number of minutes. csv=1 returns the Hours table as text/csv instead. no_history=1 leaves out time imported from Claude Code transcripts, grok logs and git; idle is the idle threshold in minutes; refresh=1 imports history first.",
			query: []string{"period", "page", "from", "to", "repo", "csv", "no_history", "idle", "refresh"}, res: analytics.Report{}},
		"GET /v1/analytics/schema": {summary: "The datasets the explorer can slice (activity, sessions, commits, prs, git, todos, meetings, requests, job_steps, memory, bugs), each with its dimensions and measures.", res: analytics.Schema{}},
		"GET /v1/analytics/explore": {summary: "Slice any dataset by any dimensions. dataset picks the rows (default activity); by is a comma list of dimensions to group by; measures is a comma list of numbers to sum; where (repeatable) is dim=a,b or dim!=a to filter; sort is a measure or dimension, - for descending; limit caps the groups; facets lists dimensions whose values to return for filter pickers. The window is period/page or from/to as in GET /v1/analytics. no_history=1 leaves out imported history; refresh=1 imports it first. 400 for a from that is not a date, a limit that is not a number, a where without =, or an unknown dataset, dimension or measure.",
			query: []string{"dataset", "by", "measures", "where", "sort", "limit", "facets", "period", "page", "from", "to", "no_history", "refresh"}, res: analytics.Result{}},
		"GET /v1/analytics/business": {summary: "The business report for a day, week, month, quarter or year (period, default month; page 0 is the current one, 1 the one before): requests delivered, spend, lead time, your time against the agents' time, spend by project, type and stage with rework, time by stage, weekly trend, estimate accuracy and the request list, each number with the previous window's value. format=csv returns the request list as text/csv. 400 for an unknown period or a page that is not a number from 0.",
			query: []string{"period", "page", "format"}, res: analytics.BusinessReport{}},
		"GET /v1/analytics/delivery": {summary: "The delivery report for a project manager (period day, week, month, quarter or year, default month; page 0 is the current one): what is in flight and whether it is on track (stage, tasks done, expected finish, health), what waits on the owner, the projects, and for the window requests started and finished, time to finish, work in progress by stage, where requests wait, how often plans changed and how reliable delivery was, each number with the previous window's value. format=csv returns the in-flight list as text/csv. 400 for an unknown period or a page that is not a number from 0.",
			query: []string{"period", "page", "format"}, res: analytics.DeliveryReport{}},
		"GET /v1/analytics/quality": {summary: "The quality report for a day, week, month, quarter or year (period, default month; page 0 is the current one, 1 the one before): the bugs found in the window by status (a deployment bug whose fix merged waits for a deploy and is not fixed until it deploys), fix rate, reopens, escape rate (commissions merged in the window with a bug), bugs per merged commission and per thousand changed lines; the median and 90th percentile of feature merge to found, found to fix started, found to fixed, fix merged to deployed and time waiting, being fixed or waiting for a deploy; fix cost against the feature's cost; how often triage's suggested way to fix, severity, kind of bug and impact were kept; the bugs broken down by severity, kind of bug, who it hits, area, source, project, request type, planner and builder model, autonomy, plan grade, number of tasks, whether the feature needed Mend and how it was fixed; the kinds of bug side by side (found, fixed, still open, found to fixed and the severity split); bugs found and fixed per week; the commissions with the most bugs; and the pull request flow (done to draft ready, CI failures, automatic and owner Mend runs and their success, draft ready to ready, ready to merged, merge wait, not merged). A rate, median or percentile with nothing to measure is null. 400 for an unknown period or a page that is not a number from 0.",
			query: []string{"period", "page"}, res: analytics.QualityReport{}},
		"GET /v1/work/{id}/bugs": {summary: "The bugs filed in a commission, newest first, each with its audit trail (events, oldest first).", res: BugList{}},
		"POST /v1/work/{id}/bugs": {summary: "File a bug in a commission (open or closed): described by the owner, or the repository's GitHub issue issue_number. It is recorded with what the feature was (merge time, pull request, changed lines, cost), the commission's ledger points at it, and the reply comes at once with triage_state pending. The cheap model then triages it in the background: a suggested way to fix it (triage_kind errand or commission), a severity, a category (user_facing, deployment, data, security, performance or developer), an impact (one, some or everyone: how far it reaches), an area (where in the product it is, at most 60 characters) and a title (an issue, or a title the owner set, is kept). Each suggestion is kept in its suggested_ field and becomes the value (source haiku) unless the owner already set it (source owner); all of them are recorded with a triaged event and announced by the bugs event; triage_state becomes done, or failed (triage_failed, no suggestion) when triage gives nothing usable. A triage the daemon's quit cuts short leaves the bug pending, and it is triaged once when the daemon starts again. A fix can start while triage is pending. 400 for both or neither field; 404 for an issue the repository does not have; 409 when the issue is already a bug; 500 when the commission's ledger cannot be read (nothing is written); 502 when GitHub cannot be read.",
			req: BugFileRequest{}, res: BugView{}},
		"GET /v1/links":       {summary: "The links of one commission or errand (item, its id), newest first, each with both ends (kind commission or errand, title, project, status, closed, pull request). A link whose other end no longer exists is left out. 400 without item, or for a session that is a commission's manager, worker or reviewer; 404 for an unknown item.", query: []string{"item"}, res: LinkList{}},
		"GET /v1/links/graph": {summary: "The work map of a project (repo, a known repository's name or path): every link with at least one end in the project (a link made by hand may cross projects), and the distinct items at the ends of those links, sorted by kind then title. 400 without repo or for an unknown one.", query: []string{"repo"}, res: LinkGraph{}},
		"POST /v1/links": {summary: "Link two items, as the owner: from and to are each a commission or an errand's id, and kind is builds_on (from builds on to, extends or continues it) or related_to (no direction). The link is confirmed at once (source owner). A link event announces it, and a commission's page reloads. 400 for another kind, a missing id, a link to itself, or a session that is a commission's manager, worker or reviewer; 404 for an unknown item; 409 when the two are already linked, whatever the kind or direction (these two are already linked), or when a builds_on link would make a loop (that would make a loop of builds-on links).",
			req: LinkCreateRequest{}, res: LinkView{}},
		"POST /v1/links/{id}/confirm": {summary: "Keep a suggested link: it becomes confirmed. Confirming a confirmed link changes nothing and is not an error. A link event announces a change. 404 for an unknown link.", res: LinkView{}},
		"DELETE /v1/links/{id}":       {summary: "Remove a link: declines a suggestion (Not related) or removes a confirmed one. A link event announces it. 204; 404 for an unknown link."},
		"GET /v1/bugs":                {summary: "Every bug, newest first, with its audit trail; repo, status (open, fixing, awaiting_deploy, fixed, wont_fix, duplicate) and category (user_facing, deployment, data, security, performance, developer) narrow the list, and an unknown status or category is 400. It includes bugs filed on their own (POST /v1/bugs): work_id names the commission a bug was found in and session_id the errand, both empty for a bug linked to nothing; link_state is empty for a bug filed in a commission, else pending, linked, none or failed, with link_reason and link_model.", query: []string{"repo", "status", "category"}, res: BugList{}},
		"POST /v1/bugs": {summary: "File a bug the owner describes in a project (repo, a known repository's name or path), without saying where it came from. The reply comes at once with link_state pending; the bugs event announces each change. In the background the cheap model reads it against the project's recent commissions and errands (sessions of no commission that are not a commission's agents), at most 25 of each, newest first, and links it to the one it is a result of: link_state linked with work_id (and what the feature was, and the commission's ledger points at it) or session_id (and the errand's pull request). When nothing clearly fits it links it to nothing (link_state none) and the bug stays on its own, fully usable; when the model cannot tell, link_state failed. A linked event records the answer. Then the bug is triaged as in POST /v1/work/{id}/bugs, against the commission's objective, the errand's prompt or nothing. A quit during either leaves the bug pending, finished when the daemon starts again. 400 for an empty or too long description, or a missing or unknown repo.",
			req: BugReportRequest{}, res: BugView{}},
		"PATCH /v1/bugs/{id}": {summary: "Change a bug, all fields in one change: title; severity, category, impact and area (each becomes the owner's: its _source is owner, and a category_changed, impact_changed or area_changed event like severity_changed records from and to; an area is trimmed with its spaces collapsed); status wont_fix, or duplicate with duplicate_of another bug's id that is not itself a duplicate. Each change but the title is an event. 400 for an empty patch, an unknown severity, category, impact or status, an empty area or one over 60 characters, or a duplicate_of that is missing, the bug itself, a duplicate (the message names its original) or without status duplicate; 409, with nothing changed, when the bug is no longer open, being fixed or waiting for a deploy. A category change leaves a bug waiting for a deploy waiting (mark it deployed).",
			req: BugPatchRequest{}, res: BugView{}},
		"POST /v1/bugs/{id}/start": {summary: "Start an open bug's fix as the owner chose (as errand or commission): an errand is a quick session in the bug's repository (with the commission's work_id for a bug of a commission), whose prompt is the fix; a commission is a new work item whose objective carries the bug, the feature's objective, its pull request and branch, linked to the original in both ledgers. A bug of an errand starts from the errand's base branch and its fix is told what the errand was asked and its pull request or branch; a bug linked to nothing starts from the default branch. An issue's fix is asked to write Fixes #N in its pull request. The bug becomes fixing, and fixed when the fix's pull request is merged; a deployment bug (category deployment) becomes awaiting_deploy instead (deploy_sha the merge commit, deploy_waiting_at, a merged_awaiting_deploy event) and fixed (fixed_at, closed_at and deployed_at the deploy's time, a deployed event) once a run of the repo's deploy workflow on the default branch that contains the merge commit has succeeded, or the owner marks it deployed; when none has and the newest run with the commit failed, was cancelled or timed out, that is a deploy_failed event, once per run attempt (deploy_failures counts them), and the bug keeps waiting. A fix that ends any other way returns it to open. 400 for another as; 409 unless the bug is open, or with budget_warning when over budget (resend with confirm_budget true).",
			req: BugStartRequest{}, res: BugView{}},
		"POST /v1/bugs/{id}/deployed": {summary: "The owner says a deployment bug's fix deployed: the fallback when the repo has no deploy workflow or the merge commit is unknown. The bug becomes fixed (fixed_at, closed_at and deployed_at now) with a deployed event whose data is by owner. 404 for an unknown bug; 409 unless it is awaiting_deploy.", res: BugView{}},
		"POST /v1/bugs/{id}/reopen":   {summary: "Reopen a bug that was fixed, won't be fixed, was a duplicate or waits for its fix to deploy: it is open again, its reopen_count goes up, and its fix and deploy wait (deploy_sha, deploy_waiting_at, deployed_at, deploy_run_url, deploy_failures) are cleared. 409 when it is open or being fixed.", res: BugView{}},
		"POST /v1/analytics/import": {summary: "Import history that predates guild (Claude Code transcripts, grok prompt logs, git commits of known repos). Idempotent and incremental; also runs in the background.",
			res: analytics.ImportResult{}},
		"POST /v1/memory/search": {summary: "Search memory.", req: MemorySearchRequest{}, res: hits},
		"GET /v1/work":           {summary: "Open work items (all=1 adds closed ones), newest first, at most limit (default 200, 1 to 1000; 400 otherwise), each with the count of items waiting on the owner, unread planner chat, its manager's status, planner model and effort, piece counts, cost and pull requests.", query: []string{"all", "limit"}, res: WorkList{}},
		"POST /v1/work": {summary: "Create a work item: its row, a read-only manager session (role manager, policy readonly, work_id set) in a scratch checkout of repo at base, with one more scratch checkout for each of extra_repos (more projects the item changes, each at its own base, with its own rubrics recorded), and the kickoff message the orchestrator delivers. 409 with budget_warning when over budget; resend with confirm_budget true. A request repeating an Idempotency-Key header (or client_key) that already created an item gets that item back with 200. 400 for a missing objective or repo, an extra project that is unknown, named twice or the repo again, an invalid autonomy, dial, cost cap, review round or consult limit, or a planner that is not a Claude chat model; 500 when the item cannot be created.",
			req: WorkCreateRequest{}, res: WorkDetail{},
			reqDoc: "objective and repo are required. autonomy is 1 to 9 (0 uses the work_autonomy setting). dials fine-tune the preset; code review and test level are always at the strictest, so values for them are ignored. The master decides the kind of objective itself. planner_model and planner_effort choose the planner (a Claude chat model; 400 otherwise) and override work_planner_model and work_planner_effort, which fall back to work_manager_model and work_manager_effort; manager_model and manager_effort are the older names of the same fields. cost_cap_usd is the item's own cost cap (0 uses work_cost_cap_usd); review_rounds (1 to 10) and consult_limit (1 to 100) override work_review_rounds and work_consult_limit. Attachments are saved and their paths sent to the manager."},
		"GET /v1/work/policy":                        {summary: "The nine autonomy presets and the job dials the owner can fine-tune: each preset's resolved policy (its dial vector, decision class by disposition matrix and the planner texts) and its three display groups (decides alone, decides and tells you, asks first), then every dial the owner can fine-tune with the label and description of its five levels. Code review and test level are left out of the dial list: they are always at the strictest. The app does not duplicate the matrix or the dial texts.", res: WorkPolicyReply{}},
		"POST /v1/work/tools":                        {summary: "The tool list of a work session, with the schemas of submit_plan_graph and answer_worker generated from the rubrics recorded on its work item. Authenticated by session and per-launch token, like /v1/work/call (403 when they do not match an open work session). Not for the app.", req: WorkToolsRequest{}, res: WorkToolsReply{}},
		"POST /v1/work/call":                         {summary: "A tool call forwarded by `guild work-mcp` for a work session. Authenticated by session and per-launch token; tools are filtered by the session's role. 403 when the session and token do not match an open work session; 404 for an unknown item; 409 when the item is closed or the call conflicts with its state; 400 when the tool refuses the call. Not for the app.", req: WorkCallRequest{}, res: WorkCallReply{}},
		"GET /v1/work/routing":                       {summary: "The routing configuration in force (table of tier to candidates, category weights, token estimates, sensitive paths, and the grading, review and question rubrics) with the shipped defaults, what is customized, the default planner, the values kinds, risks, contexts, efforts and decision classes take, and the models a table can name with their price and whether they can run now.", res: RoutingReply{}},
		"POST /v1/work/routing":                      {summary: "Save routing settings: table, weights, estimates, sensitive_paths, grading_rubric, review_rubric and question_rubric each replace that part when present; reset lists parts to return to the defaults (table, weights, estimates, sensitive_paths, grading_rubric, review_rubric, question_rubric or all). 400 with every problem for an unknown model, tier, effort or kind, a weight for an unknown grading category, or a part reset that does not exist. Replies as GET does.", req: RoutingSaveRequest{}, res: RoutingReply{}},
		"POST /v1/work/routing/simulate":             {summary: "Route a hypothetical piece with the configuration and availability in force: the tier and how it was derived, the chosen model and effort, every candidate considered with why it was rejected, and the cost range. Give a grade of 1 to 5, or facts (the ids of the rubric facts that are true, all others no; the grade, risk and context are then derived); kind (default backend), risk (default low) and context (default medium) otherwise; budget_usd limits the spend to route within. 400 for neither grade nor facts, an unknown kind, risk, context or fact, or a negative budget.", req: RoutingSimulateRequest{}, res: RoutingSimulateReply{}},
		"GET /v1/work/{id}/graph":                    {summary: "The newest plan graph of the item: each piece with its sub-scores, grade, tier, assignment (model, effort, reason, candidates considered) and estimated cost range, the plan grade and the total estimate. graph is null until the planner submits one. 404 for an unknown item.", res: WorkGraphReply{}},
		"POST /v1/work/{id}/pieces/{piece}/route":    {summary: "Override the route of a piece: the model and effort the owner chooses. It is recorded as a routing entry and routing respects it whenever the graph is routed again. 400 for an unknown model, effort or piece; 409 when the item has no plan graph yet or the piece has already started (escalation moves it up by itself).", req: WorkPieceRouteRequest{}, res: WorkDetail{}},
		"GET /v1/work/{id}/pieces/{piece}/reviews":   {summary: "Every independent review a piece got, oldest first: the round, the verdict (computed in code from the item results and findings: changes_requested when a required item or the planner's requirement failed or a finding is a blocker or major, else approved), the pass, fail or na result with evidence of every item, the findings with severity, file, line and fix, and the reviewer's summary. 404 for an unknown piece.", res: WorkPieceReviewsReply{}},
		"POST /v1/work/{id}/pieces/{piece}/retry":    {summary: "Run a failed or blocked piece again: its counters are cleared, its route is decided afresh when it starts and its branch is kept. Withdraws the decisions about the piece. 400 for an unknown piece; 409 when the piece is not failed or blocked.", res: WorkDetail{}},
		"POST /v1/work/{id}/pieces/{piece}/skip":     {summary: "Drop a piece: it counts as done for the pieces that depend on it, which go ahead without it. confirm must be true (409 otherwise, listing the dependents). 400 for an unknown piece; 409 when the piece is already done.", req: WorkPieceSkipRequest{}, res: WorkDetail{}},
		"POST /v1/work/{id}/pr/retry":                {summary: "Try again to push the work's branches (the integration branch of each project with merged pieces, or the single builder's branch) and open the draft pull requests not opened yet after it failed (the pr_failed decision is withdrawn). 409 unless the work is done (phase done) and a pull request is still to be opened.", res: WorkDetail{}},
		"GET /v1/work/{id}/pr":                       {summary: "One pull request of the commission as last read from GitHub (refresh=1 reads it now; the first call always does): the one of project repo, else the primary project's, else (the primary project got none) the first opened. It has number, url, title, body, draft, state, ci with checks, labels, comments (conversation, reviews and inline), review decision, merge_state, head_sha, its project, the commission's phase and the pull request's own pr_phase, the owner's waiting merge with GitHub's state and the reason in plain words, the Mend runs on it and polled_at. The watcher reads every open pull request every 30 seconds while the phase is pr_open, a merge waits or the commission is on screen, else every 2 minutes. When GitHub cannot be read the reply is still 200 with error set and the fields of the last read (or the ledger). 400 for a project the commission does not change; 404 when it has no pull request yet.", query: []string{"repo", "refresh"}, res: WorkPRReply{}},
		"GET /v1/work/{id}/prs":                      {summary: "Every pull request of the commission, one per project with merged pieces, the primary project's first, each as GET /v1/work/{id}/pr returns it (refresh=1 reads them all now; one never read is read now). The commission's phase is the least advanced phase of the open ones (pr_open, then draft_ready, then in_review); once every one ended it is merged when all merged, else not_merged. An empty list before any is opened.", query: []string{"refresh"}, res: WorkPRsReply{}},
		"POST /v1/work/{id}/pr/ready":                {summary: "Mark a draft pull request of the commission (of project repo, picked as for GET /v1/work/{id}/pr) ready for review on GitHub (gh pr ready), record it and read the pull request again; its phase follows GitHub (in_review). 400 for a project the commission does not change; 409 unless that pull request is in pr_open or draft_ready; 502 when GitHub refuses.", query: []string{"repo"}, res: WorkPRReply{}},
		"POST /v1/work/{id}/pr/merge":                {summary: "Record the owner's merge of a pull request of the commission (of project repo, picked as for GET /v1/work/{id}/pr) that is ready for review and read it at once. It merges (squash if the repository allows it, else merge, else rebase) as soon as GitHub's merge state is CLEAN or HAS_HOOKS; while it is BLOCKED, BEHIND, UNSTABLE or UNKNOWN the merge waits with the reason in merge; DIRTY withdraws it and asks the owner. A refused merge is withdrawn and the owner asked. Asking again while one waits changes nothing. 400 for a project the commission does not change; 409 unless that pull request is in in_review.", query: []string{"repo"}, res: WorkPRReply{}},
		"POST /v1/work/{id}/pr/merge/cancel":         {summary: "Withdraw the owner's waiting merge of a pull request of the commission (of project repo, picked as for GET /v1/work/{id}/pr). 400 for a project the commission does not change; 409 when none waits.", query: []string{"repo"}, res: WorkPRReply{}},
		"POST /v1/work/{id}/mend":                    {summary: "Start the owner's Mend run on an open pull request of the commission (of project repo, picked as for GET /v1/work/{id}/pr): a quick session (work_id set) in that project on its head branch, from the commit GitHub reports now, recorded in the ledger as a mend_started entry. fix is both (default), ci or comments; model defaults to the work_worker_model setting. 400 for a project the commission does not change; 409 unless the pull request is open in a pull request phase, or while another Mend run is open on it; 409 with budget_warning when over budget (resend with confirm_budget true); 502 when GitHub cannot be read.", query: []string{"repo"}, req: WorkMendRequest{}, res: sessions.Row{}},
		"POST /v1/mend":                              {summary: "Start a Mend run on an open pull request of a known repo (the Mend a PR panel): a quick session on its head branch whose prompt fixes the failing checks, the review comments or both (fix, default both), with the owner's note. 400 for an unknown repo, an unknown fix or a pr that is not a pull request number, 409 when the pull request is not open, 409 with budget_warning when over budget (resend with confirm_budget true), 502 when GitHub cannot be read.", req: MendRequest{}, res: sessions.Row{}},
		"GET /v1/work/events":                        {summary: "The job event stream across every job: one versioned event (schema_version 1) per thing that happened, oldest first, a page at a time. limit is 1 to 5000 (default 1000); since is RFC3339 or a duration such as 30d; text=1 adds the text of messages. next_cursor is empty on the last page; send it back as cursor for the next. Fields and kinds are in docs/analytics.md.", query: []string{"since", "limit", "cursor", "text"}, res: JobEventsReply{}},
		"GET /v1/work/{id}/events":                   {summary: "One job's whole event stream, oldest first, with no paging (next_cursor is empty). text=1 adds the text of messages.", query: []string{"text"}, res: JobEventsReply{}},
		"GET /v1/work/summaries":                     {summary: "One summary row per job: lead time, stage times, spend, models, review rounds and counts. since is RFC3339 or a duration such as 30d. Fields are in docs/analytics.md.", query: []string{"since"}, res: JobSummariesReply{}},
		"GET /v1/work/{id}":                          {summary: "One work item with its resolved policy, current plan, proposed plan, open owner items, unanswered consults, unread planner chat, sessions, summed cost and cap, health, the plan graph with piece counts, the planner's model and effort, and repos: each project it changes, the primary one first, with its integration branch and pull request. 404 for an unknown item.", res: WorkDetail{}},
		"GET /v1/work/{id}/entries":                  {summary: "The ledger, oldest first: entries with an id above after (default 0), at most limit. last is the cursor for the next call. Kinds and their data are in docs/work.md.", query: []string{"after", "limit"}, res: WorkEntries{}},
		"GET /v1/work/questions":                     {summary: "Questions builders and workers asked their planner, across every work item, newest first (limit 1 to 1000, default 200), each with who asked, the planner's answer, the class and facts the planner stated, what the daemon decided (answered, told you, held for you), whether it went to the owner and how the answer was delivered. The summary counts them: asked, answered alone, answered and told, sent to the owner, still waiting, and the median wait in seconds.", query: []string{"limit"}, res: QuestionsReply{}},
		"GET /v1/work/{id}/questions":                {summary: "The same for one work item, oldest first.", res: QuestionsReply{}},
		"GET /v1/work/{id}/plans":                    {summary: "Every plan version, oldest first, each with its state (current, proposed, superseded, rejected).", res: WorkPlans{}},
		"GET /v1/work/{id}/plans/{version}":          {summary: "One plan version.", res: store.WorkPlan{}},
		"POST /v1/work/{id}/autonomy":                {summary: "Move the autonomy slider or fine-tune the job's dials: re-resolves and stores the policy, writes an autonomy_changed entry and delivers the new policy to the manager as a message. Code review and test level are always at the strictest: values sent for them are ignored. A level alone resets to that preset; other dials out of 1 to 5 are refused with 400. The policy already in force again changes nothing. 409 when the item is closed.", req: WorkAutonomyRequest{}, res: WorkDetail{}},
		"POST /v1/work/{id}/answer":                  {summary: "Answer an open owner_question with answers (keyed by question text), text, or you_decide (delegates that one decision). The answer reaches the manager as a message, once. 400 when none of answers, text or you_decide is given; 409 when it is already answered or the item is closed.", req: WorkAnswerRequest{}, res: WorkDetail{}},
		"GET /v1/work/{id}/chat":                     {summary: "The owner's conversation with the planner, oldest first: your messages and answers, and the planner's replies, questions and updates. unread counts the planner's items after last_read.", res: work.ChatView{}},
		"POST /v1/work/{id}/chat/read":               {summary: "Mark the chat read up to a ledger entry id (up_to). The marker only moves forward. 400 for a negative up_to; 404 for an unknown item.", req: WorkChatReadRequest{}, res: work.ChatView{}},
		"POST /v1/work/{id}/message":                 {summary: "Send the manager a message from the owner. 400 for an empty message; 409 when the item is closed.", req: WorkMessageRequest{}, res: WorkDetail{}},
		"POST /v1/work/{id}/approve":                 {summary: "Approve a plan version that an approval_request entry asks about: the handoff (phase ready), a proposed revision (it becomes current), or a held start (budget warning). For a cost cap request, raise_to is the new cap in dollars (absent raises it by half). Approving what is already approved changes nothing; 409 for a version that is not waiting or when the item is closed.", req: WorkApproveRequest{}, res: WorkDetail{}},
		"POST /v1/work/{id}/reject":                  {summary: "Decline a plan version with a reason; the manager is told and revises. Declining a held start pauses the item; declining a cost cap request keeps the cap and the item paused. 409 for a version that is not waiting or when the item is closed.", req: WorkApproveRequest{}, res: WorkDetail{}},
		"POST /v1/work/{id}/errand-requests/{entry}": {summary: "Answer the master's request to start an errand (an approval_request entry whose data.kind is errand; entry is its id). Approve starts a quick errand in the commission's repo on its base branch, linked to the commission as related work, and tells the master its session; decline tells the master why (reason is optional). 409 for a request that is not open or when the item is closed.", req: WorkErrandDecision{}, res: WorkDetail{}},
		"POST /v1/work/{id}/pause":                   {summary: "Pause: the orchestrator delivers nothing and the manager's turn is interrupted. The phase is kept. 409 when the item is closed.", res: WorkDetail{}},
		"POST /v1/work/{id}/resume":                  {summary: "Resume a paused work item; a session closed by hand is reopened first. 409 when the item is closed.", res: WorkDetail{}},
		"POST /v1/work/{id}/cancel":                  {summary: "Cancel: phase cancelled, the item closes, its sessions close and the manager's scratch worktree is force-removed.", res: WorkDetail{}},
		"POST /v1/work/{id}/close":                   {summary: "Close the item: its sessions close and the manager's scratch worktree is force-removed.", res: WorkDetail{}},
		"POST /v1/work/{id}/handoff-session":         {summary: "Interim handoff: start an ordinary chat session in the item's repository (role quick, work_id set) whose first message is the current plan. 409 with budget_warning when over budget; 409 when there is no plan; 400 for an effort the model does not take or a session that cannot start.", req: WorkHandoffRequest{}, res: sessions.Row{}},
	}
}

var timeType = reflect.TypeOf(time.Time{})

type schemaGen struct {
	defs map[string]any
}

func (g *schemaGen) schema(t reflect.Type) map[string]any {
	for t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	if t == timeType {
		return map[string]any{"type": "string", "format": "date-time"}
	}
	switch t.Kind() {
	case reflect.String:
		return map[string]any{"type": "string"}
	case reflect.Bool:
		return map[string]any{"type": "boolean"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return map[string]any{"type": "integer"}
	case reflect.Float32, reflect.Float64:
		return map[string]any{"type": "number"}
	case reflect.Slice, reflect.Array:
		if t.Elem().Kind() == reflect.Uint8 {
			return map[string]any{"type": "string", "format": "byte"}
		}
		return map[string]any{"type": "array", "items": g.schema(t.Elem())}
	case reflect.Map:
		return map[string]any{"type": "object", "additionalProperties": g.schema(t.Elem())}
	case reflect.Struct:
		if t.Name() == "" {
			return g.object(t)
		}
		name := t.Name()
		switch name {
		case "Request", "Result", "Row", "Summary", "Report", "File":
			// Too generic alone: qualify with the package.
			pkg := t.PkgPath()
			pkg = pkg[strings.LastIndex(pkg, "/")+1:]
			name = strings.ToUpper(pkg[:1]) + pkg[1:] + name
		}
		if t == reflect.TypeFor[wire.Command]() {
			name = "CloudCommand" // chat.Command, a slash command, is "Command"
		}
		if _, done := g.defs[name]; !done {
			g.defs[name] = nil // placeholder against recursion
			g.defs[name] = g.object(t)
		}
		return map[string]any{"$ref": "#/components/schemas/" + name}
	}
	return map[string]any{} // interface{}, RawMessage: any JSON
}

func (g *schemaGen) object(t reflect.Type) map[string]any {
	props := map[string]any{}
	var required []string
	var walk func(reflect.Type)
	walk = func(t reflect.Type) {
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			tag := f.Tag.Get("json")
			if tag == "-" || (!f.IsExported() && !f.Anonymous) {
				continue
			}
			name, opts, _ := strings.Cut(tag, ",")
			if f.Anonymous && name == "" {
				ft := f.Type
				for ft.Kind() == reflect.Ptr {
					ft = ft.Elem()
				}
				if ft.Kind() == reflect.Struct {
					walk(ft)
					continue
				}
			}
			if name == "" {
				name = f.Name
			}
			props[name] = g.schema(f.Type)
			if !strings.Contains(opts, "omitempty") && f.Type.Kind() != reflect.Ptr {
				required = append(required, name)
			}
		}
	}
	walk(t)
	out := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		sort.Strings(required)
		out["required"] = required
	}
	return out
}

func jsonContent(schema map[string]any) map[string]any {
	return map[string]any{"application/json": map[string]any{"schema": schema}}
}

// OpenAPI is the HTTP contract the Mac app and the CLI share, generated from
// the daemon's route table and the Go types behind the main routes.
func OpenAPI() []byte {
	gen := &schemaGen{defs: map[string]any{}}
	gen.defs["ErrorBody"] = gen.object(reflect.TypeOf(ErrorBody{}))
	known := shapes()
	pm := map[string]map[string]any{}
	for _, rt := range (&Server{}).routeTable() {
		method, path, _ := strings.Cut(rt.pattern, " ")
		if pm[path] == nil {
			pm[path] = map[string]any{}
		}
		op := map[string]any{"summary": method + " " + path}
		var params []map[string]any
		for _, seg := range strings.Split(path, "/") {
			if strings.HasPrefix(seg, "{") {
				params = append(params, map[string]any{
					"name": strings.Trim(seg, "{}"), "in": "path", "required": true,
					"schema": map[string]string{"type": "string"},
				})
			}
		}
		sh, typed := known[rt.pattern]
		if typed {
			if sh.summary != "" {
				op["summary"] = sh.summary
			}
			for _, q := range sh.query {
				params = append(params, map[string]any{"name": q, "in": "query", "required": false, "schema": map[string]string{"type": "string"}})
			}
			if sh.req != nil {
				body := map[string]any{"required": true, "content": jsonContent(gen.schema(reflect.TypeOf(sh.req)))}
				if sh.reqDoc != "" {
					body["description"] = sh.reqDoc
				}
				op["requestBody"] = body
			}
			ok := map[string]any{"description": "Success"}
			if sh.res != nil {
				ok["content"] = jsonContent(gen.schema(reflect.TypeOf(sh.res)))
			}
			op["responses"] = map[string]any{
				"200":     ok,
				"default": map[string]any{"description": "A failure, with the reason in words", "content": jsonContent(map[string]any{"$ref": "#/components/schemas/ErrorBody"})},
			}
		}
		if params != nil {
			op["parameters"] = params
		}
		pm[path][strings.ToLower(method)] = op
	}
	spec := map[string]any{
		"openapi": "3.1.0",
		"info": map[string]string{
			"title":       "guild",
			"version":     "1",
			"description": "Local daemon API over ~/.guild/daemon/daemon.sock. Spend is a monthly dollar budget and a monthly token budget. Missing costs stay unavailable. Routes without request or response schemas are intentionally thin: see docs/api.md.",
		},
		"paths":      pm,
		"components": map[string]any{"schemas": gen.defs},
	}
	raw, _ := json.MarshalIndent(spec, "", "  ")
	return raw
}
