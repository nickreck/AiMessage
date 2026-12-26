# Sessions

A session is one agent (Claude Code or Grok) running in a terminal that the daemon owns. It is what an errand is made of, and a [commission](work.md) starts sessions too: one for the master, one per builder and one per reviewer. This page is about sessions you start yourself. Closing the Mac app window quits Guild (see [Quitting](#quitting)); open sessions resume the next time it starts. Sessions survive closing your terminal and quitting the command line. Each session normally gets its own git branch and worktree.

## Starting a session

```bash
guild new [-r repo] [-b branch] [--base ref] [-m model] [-t claude|grok|auto]
             [-n name] [--no-repo] [--no-worktree] [--compare] [--default] [-d]
             [--quick [--attach file ...]] [prompt]
```

| Option | What it does |
| --- | --- |
| `-r`, `--repo` | Repo name or path. Default: the git repo you are in, else the `repo use` repo |
| `-b`, `--branch` | Check out this existing branch in the worktree instead of making a new one |
| `--new-branch NAME` | Create this branch (the default behavior, with a name you choose) |
| `--base REF` | Branch the new branch from this ref. Default: the repo's default branch |
| `-m`, `--model` | Model for the session |
| `-t`, `--tool` | `claude`, `grok` or `auto` (pick from the model, else the first enabled agent) |
| `-n`, `--name` | Display name. Default: the first six words of the prompt, replaced moments later by a short name the cheapest Claude model (haiku) writes from the prompt, unless you rename it first |
| `--no-repo` | Run in `~/.guild/chat`, with no repo, branch or worktree |
| `--no-worktree` | Run in the repo checkout itself |
| `--compare` | Start the same prompt on Claude and on Grok, see below |
| `--default` | Save this tool and model as your defaults |
| `-d`, `--detach` | Do not attach. Also the behavior when stdin or stdout is not a terminal |
| `--quick` | Start a [quick session](#quick-mode): a background chat session with the quick role. Needs a prompt, implies `-d`, and cannot be combined with `--compare` |
| `--attach FILE` | With `--quick`: send this file (a screenshot, a log, any file; repeat the flag for more) with the prompt |

Without `-b`, the branch is `agent/<slug of the name or prompt>` and the worktree is under `~/.guild/worktrees/<repo>/<branch>`. Files that match a `worktree_copy` pattern (default `.env`, `.env.*`, `*.local`) and are ignored by git are copied from the repo into the new worktree, so local config follows the session. Files over 2 MB and the folders `.git`, `node_modules`, `vendor`, `dist` and `target` are skipped.

Before anything is created, a preflight runs. If the branch you asked for is already checked out in another worktree, the start is refused and the message names where. The daemon also checks the monthly budget: at 80 percent or more of any limit it answers with a warning, and the command line asks `Start anyway?`. See [Models and budget](models-and-budget.md).

### The new-session wizard (Mac app)

`o` (new errand), `shift+cmd+n` (in the background) and `alt+cmd+n` (compare) open a wizard that asks one question at a time. A progress bar and a breadcrumb on top show the step and what you chose so far:

1. **Repo**: pick a repo or "No repo". You can add a repo from this Mac or clone one from a URL here.
2. **Branch**: the branch the new session starts from. Every session gets its own new branch and worktree created from it, named `agent/<name>-<6 hex>`.
3. **Model**: pick a model (Claude models first, then Grok; "Other..." takes a typed id), then **Effort** for that model: Default, low, medium, high, and for Claude also xhigh and max. In compare mode this is asked twice, **Claude** and then **Grok**, each limited to its own tool.
4. **Run** (not in compare mode): "Open it now" opens the session; "Run in the background" works on a prompt without opening it. `shift+cmd+n` preselects the background row. Choosing "Open it now" drops any prompt typed earlier.
5. **Prompt**: only asked when running in the background (and in compare mode). Required in both cases.
6. **Name**: optional. Leave it empty and the daemon names the session from the prompt. Enter on this step starts the session.

Lists use the keyboard: `j`/`k` or the arrows move, `gg`/`G` jump to the ends, Ctrl-d/Ctrl-u move half a page, `/` searches, Enter picks. Enter goes on, Esc goes back one question (and closes the wizard from the first one). If the budget check warns, a "Budget" dialog asks before it starts.

Change model (`shift+cmd+m`) uses the same searchable model list.

The effort is sent as `effort` on `POST /v1/sessions`. It is empty (the tool's default) or one of `low`, `medium`, `high`, `xhigh`, `max` for Claude (`--effort`), and `low`, `medium`, `high` for Grok (`--reasoning-effort`). Anything else is refused with a 400. The session stores it, so a resume keeps it. The command line has no effort flag yet.

### Quick mode

For "here is a problem, go solve it". In the Mac app it is **Quick errand** in the New menu (`shift+cmd+k`): describe the problem, attach screenshots, logs or a screen recording (paste them, drop them on the panel, or use the attach button), choose the project and the model, and start it. It runs in the background and shows on the work page like any other errand. The same thing from a terminal is `guild new --quick [--attach FILE ...] "text"`.

A quick session is an ordinary chat session in its own branch and worktree, marked with a bolt. The agent is told to own the problem: investigate before acting, make ordinary engineering decisions alone, make the smallest change that works, run the relevant tests until they pass, then stop and report what changed and how it checked. It may ask you at most two questions, and only about something important that the code cannot answer. A third question is denied automatically with "Decide yourself and state the assumption in your final report", so it states the assumption in its report instead. Restarting Guild does not give it a new allowance. Running a [to-do](todos.md) starts a quick session too.

A screen recording (`.mov`, `.mp4`, `.m4v`) is sent as the file plus up to eight evenly spaced still frames as PNG pictures, because the agent cannot watch video. A single file can be at most 25 MB. The question limit and the quick contract apply to Claude; other agents get the session and its attachments without them. A quick session is `role: "quick"` on `POST /v1/sessions`, with `attachments` as `{name, media_type, data}` (base64), as in a chat send.

### Errands across projects

In the Mac app, the project picker in the Quick errand panel (and in the Home start box in Errand mode) is a multi-select; with a model that is not Claude only one project can be ticked, and a second choice replaces the first. Everywhere the app names the project of an errand it names all of them, joined with " + " (the work list, palette and history rows, the header, the Settings, Cloud sync list of private errands, and the session overview, where the row reads "Projects"). The project filter and the search match any of its projects, the filter's counts count it under each, and grouping by project puts it in one group titled "A + B". And the errand's Pull requests & commits page lists each project with its branch and names the repository of each pull request. One errand can change several projects at once, for example a change that touches both the Mac app and the iPhone app. The first project picked is the primary one; the others are its extra projects. `POST /v1/sessions` and `POST /v1/sessions/preflight` take them as `extra_repos`, a list of `{repo, base}` (`base` empty for that project's default branch), and the session reports each folder in `extra_worktrees` (`repo`, `repo_path`, `branch`, `base_branch`, `worktree`).

- **Folders.** Every project gets its own worktree on the same branch name, at `~/.guild/worktrees/<repo>/<branch>`, with the ignored files copied as for the primary. The agent runs in the primary's worktree and is given the others as extra folders, so one agent edits them all. The preflight reports a branch conflict in any of them, and a start that fails in one project removes what it made in the others.
- **Limits.** Several projects need Claude, because other agents cannot work in more than one folder. An errand without a project (`no_repo`) or without a worktree (`no_worktree`) cannot have extra projects. A project named twice, or the primary named again, is refused.
- **Instructions.** A quick errand in several projects is told each project's folder and branch. It commits in each project it changes, opens one draft pull request per project from that project's folder, and links the other pull requests in each body. When one must merge before another, the body says which merges first.
- **Pull requests.** The [GitHub sync](#github-sync) reads the commits of every folder and looks for pull requests on each folder's branch. Pull requests are kept by repository and number, so two projects' #5 are both listed.
- **Shipping.** Ship, ship text, merge and attach (`POST /v1/sessions/{id}/ship`, `ship/text`, `merge` and `pr`) take `repo` to work in an extra project; without it they use the primary. A merge in an extra project without a number merges that project's open pull request. The session row's own pull request is always the primary's; detaching works only for the primary. A project the errand does not work in is a 400.
- **Closing.** The errand closes only when every project with commits beyond its base has a pull request and all its pull requests have ended. A project left unchanged does not hold it open. An errand in one project closes as before, when its pull request ends.
- **Cleanup.** Closing the errand removes every project's worktree. A project's branch is deleted only when its own pull requests all ended and one merged.

### Compare

`--compare` (or `v` in the app) starts two sessions with the same prompt, one on Claude and one on Grok, each with its own branch and worktree. Names get a ` (claude)` or ` (grok)` suffix. A model that belongs to the other tool is dropped for that side, so the tool's default model is used.

### Memory context

When memory is on and you give a prompt, the daemon looks up what memory knows about the project and the errand. Grok receives that as a rules file (`--rules`) because its prompt hook cannot add context. Claude receives it through the memory hooks. See [Memory](memory.md).

## Chat view

In the Mac app a session opens as a chat: your messages in blue on the right, the agent's replies on the left, with the tool calls between replies folded into one closed Tools dropdown (moving dots while calls are still coming in; open it to see each call and expand it), an Allow or Deny card when a tool call needs approval, and a card with buttons when the agent asks you something. A strip across the top shows the model, the agent's permission mode, cost, tokens, how much of the context window is left, and the branch, git state and pull request. Claude and Grok have it. A grok session on the Cursor Agent fallback (see "Grok Build first" below) also opens as a chat.

![A Quick errand started from the work page, then its chat while the agent works](https://raw.githubusercontent.com/nickreck/Guild/master/assets/errand.gif)

The daemon can switch a session between the chat and the agent's own terminal (`POST /v1/sessions/{id}/mode`); the Mac app has no button for it. The agent restarts on the same conversation, so nothing it knows is lost; a turn in progress is cut short. Set `session_view` to `terminal` to open new sessions in the terminal instead. The command line and compare always use the terminal.

Claude runs as `claude -p` with stream-json, Grok Build as `agent stdio` (the Agent Client Protocol), and the Cursor Agent fallback as `cursor-agent acp`, which gets its model over the protocol. Grok Build follows its own permission mode from `~/.grok/config.toml`; with `always-approve` there is nothing to approve.

## Read-only sessions

A read-only session investigates, explains, reviews and runs checks, and changes nothing. Start one with `guild new --read-only "why is the build slow"` or `POST /v1/sessions` with `policy: "readonly"` ([API](api.md#session-roles)). It is Claude in the chat view only, never a terminal, and it cannot be switched to another agent, another permission mode or Claude in Chrome.

Without `-b` it works in its own scratch checkout: a detached worktree at the base branch, at `~/.guild/worktrees/<repo>/.ro-<id>`, with no branch and without your ignored files. Closing the session removes the whole folder, build output included, and reopening or retrying makes a fresh one. Such a session is never closed by a pull request, never polled for one, and never gets a branch to clean up. With `-b branch` it looks at that branch's worktree as usual; the branch is kept.

Several layers keep it read-only, each covering what the one before cannot:

1. **Tools.** Edit, Write, MultiEdit, NotebookEdit and AskUserQuestion are disallowed and denied. Subagents inherit the denial.
2. **Guard hook.** `guild hook guard-readonly` runs before every tool call, in subagents too. It allows reads, searches, tests, builds and diagnostics, and answers Claude Code with an explicit allow for such a shell command, so a compound command (`for`, `&&`, `$(…)`) is not refused by the no-prompts mode. It also allows:
   - `go run` of code in the checkout (not `pkg@version`), the repository's own scripts (`bash scripts/x.sh`, `./scripts/x`), and local test servers;
   - `$(…)`, backticks, `for` loops and here-docs, with every inner command checked the same way;
   - `export DEVELOPER_DIR=…` and the other safe variables, plus `readonly_allow_env`; `xcode-select -p` and `xcrun --find`;
   - redirects into `$TMPDIR` (`git log > $TMPDIR/log.txt`). Temp is for output only: code is never run from it, and absolute paths given to a test, build or script must be inside Guild's worktrees;
   - `cd` into sub-folders of the checkout only; elsewhere use `git -C DIR`, `go test -C DIR` or `swift build --package-path DIR`;
   - read-only `gh`, `git archive` to stdout, `sqlite3 -readonly -safe` and `tar -t`.

   It refuses the write tools and everything else: redirects into other files, `tee`, `sed -i`, `rm`, `mv`, `cp`, editors, package installs, `git add|commit|push|checkout|switch|reset|restore|stash|merge|rebase|apply|clean`, branch and tag creation, `curl --unix-socket`, the `guild` command and the daemon socket, bare shell variables as commands or values, and `sh -c`, `eval` or `python -c` unless the inner command is allowed. It fails closed: anything it cannot parse is refused, and it needs no daemon. Add commands with `readonly_allow_commands` and variables with `readonly_allow_env`.
3. **Sandbox.** The session's shell runs in Claude Code's sandbox with `failIfUnavailable`, so it can write only its working folder, temporary files and `readonly_write_paths` (the Go, Swift, npm and Cargo caches). The repository's git directories are listed as unwritable by absolute path, so even a command the guard misjudged cannot commit or move a branch. The network is closed except `localhost`, where servers may listen, and `readonly_allowed_hosts` (by default the Go module proxy and GitHub); unix sockets stay closed. `swift build` and `swift test` need `--disable-sandbox`, because SwiftPM's own sandbox cannot start inside this one.
4. **No prompts.** The session runs with `--permission-mode dontAsk` and `--permission-prompts none`: Read, Grep, Glob, Agent, web fetch and search and the memory tools are allowed, everything else is refused, and nothing waits for you.
5. **Tripwire.** Once the session settles, the daemon compares the scratch checkout's tracked files and HEAD with how they were at launch, and again every few seconds while it waits, which catches a background subagent that finishes late. On a difference it resets the scratch checkout, writes a `violation` event to the session's log and posts a notification. A session on a named branch is reported but never reset.

A user `claude_args` cannot loosen any of this: `--permission-mode`, `--dangerously-*`, `--allowedTools`, `--disallowedTools`, `--tools` and `--settings` are dropped for read-only sessions.

The worker of a [structured work item](work.md) is an ordinary Claude chat session with `role: "worker"` and `work_id`, in its own worktree and branch, started by the work item (not by hand). It is locked like the manager (no terminal, no other agent, no permission-mode change) and has no question tool. A pull request that merges does not auto-close it, and closing it by hand pauses the work item (see [Structured work](work.md#restarts-exits-and-closed-sessions)).

A reviewer of a [structured work item](work.md) (role `reviewer`) is a read-only session with a looser guard, `guild hook guard-verify`, because it has to check the work end to end: it may run scripts, `go run`, set environment variables and start preview environments, and its temp, `cd` and `xargs` are not restricted, while the tools, the sandbox (with the same hosts), git and `gh` stay as above. See [What a reviewer may run](factory.md#review).

The manager of a [structured work item](work.md) is a read-only session with the `manager` role and a `work_id`. It also gets the work MCP server and the manager prompt, and its messages from you, the plan and the daemon go through the work item rather than through this chat.

In the Mac app a work item is a card on the work page and its sessions are listed under it, not again in the flat list. Opening the manager shows its chat with a Manager chip, a fixed "Read-only" label in place of the permission-mode menu, and a button carrying the work's title that goes back to the work page. The planner can change its model (menu, palette or `shift+cmd+m`) and keeps its conversation, but only between Claude models; a builder or reviewer has no Change Model entry. Retry stays for all of them. The worker's composer says that messages you send there are also passed to the manager.

**Side by side.** Any two sessions the app pairs can be shown next to each other, as chat or terminal lanes: the two lanes of a compare run, and a work item's manager and worker. **Open Manager and Worker Side by Side** (the Session menu, the work menu on the work page, or a work row's context menu) opens the manager with the worker next to it; it is disabled until the worker has started. The toolbar's split button and the View menu switch the pair between side by side and one at a time. In a pair of chats, a pasted attachment goes to the chat whose composer has the focus. The pair is forgotten when you open a session outside it. A message in that chat that the owner did not type (from the manager, the worker or the system) is drawn as a labelled row ("From manager", "From worker", "System") rather than as one of your bubbles. A manager or worker never raises its own "needs you" badge or notification: the work item does.

## Attaching

```bash
guild attach SESSION     # alias: open
```

`SESSION` is an id, an id prefix, or a name (exact, then a unique substring). Your terminal goes raw and shows the agent exactly as it is. Press Ctrl-\ to detach; the session keeps running. The detach key comes from the `back` action of the keymap in [Settings](settings.md): the first `ctrl+KEY` binding is used (Ctrl-\ by default), and the attach banner and the detach message name the key in effect. Bindings without `ctrl+` cannot be typed through a raw terminal and are ignored. The terminal size follows your window. Attach needs a real terminal. In the Mac app, a click on a session opens the same terminal in a pane.

## Statuses

| Status | Meaning |
| --- | --- |
| `working` | The agent is running a turn |
| `waiting` | The agent stopped and wants your input |
| `approval` | The agent asked for permission to do something |
| `finished` | The process exited with code 0 |
| `stopped` | The process exited with a non-zero code, or you killed it |

Guild passes every session its own hook settings, so the agent reports its state directly: a prompt submit or a tool call means `working`, a stop means `waiting`, and a permission request means `approval`. A Claude notification that is not about permission (for example an idle reminder) counts as `waiting`. These changes carry the source `hook`.

If hooks are not firing, Guild falls back to watching output: a session that printed within the last five seconds is `working`, otherwise `waiting`. A `working` session that has gone quiet for 30 seconds becomes `waiting`. These carry the source `fallback`, so you can tell the two apart in `guild ls --json` (`status_source`). Exit always wins and sets `finished` or `stopped`.

`guild ls` shows a marker, the id prefix, name, repo, tool and model, the status and a short git summary. `ls --watch` redraws on every change; `ls --json` prints the raw rows; `ls --history` lists closed sessions.

### GitHub sync

The daemon syncs a session's commits, pull requests, checks and comments with GitHub every time its status moves to `waiting` (once per move, not on every update), and every 2 minutes for sessions with an open pull request. A pull request opened with plain `gh pr create` inside a session is picked up at the next sync, and a session whose pull request was closed or merged is closed (an errand in several projects waits for all of them, see [Errands across projects](#errands-across-projects)).

## Notifications

When a session you are not looking at changes to `waiting`, `approval` or `finished`, the daemon publishes a `notify` event and the Mac app posts a macOS notification. The app reports which sessions are on screen, so the session you are watching does not notify. Turn this off with `notify` in [Settings](settings.md). When no Mac app is connected to the events stream, the daemon posts the same notification itself with `osascript` (title and text are passed as arguments, never spliced into a script), under the same rules: `notify` on, and sessions you are viewing left out.

In the Mac app, each notice carries one of four icons, so you can tell at a glance what it wants from you. An errand maps like this:

| State of the errand | What it means | Notice | A click |
| --- | --- | --- | --- |
| Working | The agent is busy. | None | Not applicable |
| Waiting | The agent finished its turn and is idle; your move. | Done (check mark) | Opens the errand |
| Needs approval | Blocked on a permission or a question. | Needs you (exclamation mark) | Opens the errand |
| Finished | The agent ended cleanly. | Done (check mark) | Opens the errand |
| Stopped | The agent ended with an error or was killed. | Needs you (exclamation mark) | Opens the errand |
| Closed | You, or a merged or closed pull request, closed it. | Closed (archive box) | Only dismisses the notice; a closed errand is not opened |

A notice already on screen turns into a Closed one when its errand closes, and loses its answer buttons. Clicking a macOS notification for a closed errand brings the window forward without opening it.

## Renaming, killing, closing, removing

```bash
guild rename SESSION NEW NAME
guild kill SESSION       # stop the process, keep the session in the list
guild close SESSION      # stop it and move it to history
guild rm SESSION         # stop it and delete the record
guild diff SESSION       # git diff of the session's worktree against HEAD
```

Closing or removing a session does not delete its worktree or branch. List and clean leftover worktrees with `guild worktrees ls`, `worktrees prune` and `worktrees rm PATH [--force]`; a worktree that an open session still uses is refused.

## Retry and fallback model

```bash
guild retry SESSION
```

`retry` restarts a session and resumes its conversation. If the tool has a fallback model (`claude_fallback` or `grok_fallback`, set with `guild config set claude_fallback sonnet`), the restart uses it. The app offers Retry on a session that exited with an error.

A session that fails on a usage or rate limit switches by itself. When the process exits with a non-zero code and its last output mentions a usage limit, rate limit, quota or HTTP 429, and the tool has a fallback model different from the one running, the daemon relaunches the session once on that model with the conversation resumed. The session shows a note (`Hit a usage limit; retried on MODEL (was MODEL)`), a toast appears in the app, and the event is in the daemon log. It never switches twice for one session. Turn it off with `guild config set auto_fallback false`; manual Retry still uses the fallback model. A session that stays open while it prints a limit message, without exiting, is not switched. On a one shot, a failure at a terminal offers to try the other tool.

## Changing the model

```bash
guild switch SESSION MODEL [claude|grok]
```

The session is restarted on the new model.

- Same tool: the conversation is resumed with the new model.
- Different tool: the new agent cannot resume the other one's conversation. With `switch_summary` on (the default) the daemon first drafts a handoff summary from the end of the terminal, shows it for review, and only after you confirm starts the new agent with that summary as its first message. Edit the summary in the app before confirming. With `switch_summary` off, the new agent starts fresh with no summary.

## History, reopen, restore

Closed sessions are kept.

```bash
guild history [QUERY]    # name, repo, tool, start time; QUERY filters name, repo and prompt
guild reopen SESSION     # resume a closed session
```

`reopen` relaunches the agent in the same worktree and resumes its conversation when the agent saved one. If it did not, the original prompt is sent again. The app's History sheet also has Forget, which deletes the record.

**Restore.** When the daemon stops, open sessions stay open in the database. The next daemon start relaunches each one that had not finished or stopped, resuming its conversation. A session whose agent cannot be launched is marked `stopped`.

## Quitting

Closing the Mac app window, pressing Cmd-W on the last window, and Cmd-Q (or `q` in the session list) all quit Guild. If no session is working, it quits at once. If any session is working or waiting for approval, the app asks:

- **Quit When Finished** closes the window now and stops Guild once every session is done or waiting for you.
- **Quit Now** stops the sessions. Guild reopens them next time, but the step in progress is interrupted.
- **Cancel** keeps everything running.

Only live sessions that are working or need approval count as busy; sessions waiting for you, finished or stopped do not. A session waiting for approval keeps Guild running until you answer it. A scheduled quit is cancelled by opening the app again, starting or reopening a session, or `guild quit --cancel`. `guild quit --when-idle` schedules the same quit from the command line.

Guild only keeps running in the background after the window closes if you chose Quit When Finished.

## Helper terminals

The app can open an editor, `lazygit` or a login shell in a session's worktree. These are helper terminals, not sessions: they do not appear in the list, are not restored and do not count as agent time.

## Related

[Shipping](shipping.md) covers commit, push and pull requests. [Command line](command-line.md) lists every flag.

**Grok Build first, Cursor Agent when it refuses the account.** Guild runs grok sessions on the Grok Build CLI (`grok`). At daemon start and in `guild setup` it looks for Grok Build first. If it is missing and Cursor Agent is installed, it runs `cursor-agent upgrade` to port it to Grok Build. If neither is installed, setup asks before running `brew install --cask grok-build`, and the Tools pane's Install button does the same.

Some organizations do not have Grok Build access yet, and Grok Build then refuses every prompt with "Permission Denied: Grok Build isn't available for this account yet." When Guild sees that refusal, it remembers the time and runs grok work on Cursor Agent (`cursor-agent`) for the next 24 hours: chats and terminal sessions, builders and reviewers on grok models, and the one-shot helpers (the handoff summary, the memory summarizer, pull request text and theme colors). There is no background check. The first grok launch after the 24 hours tries Grok Build again; if it is refused again, that session moves to Cursor Agent by itself and the 24 hours start over.

- **What you see.** A chat that is refused keeps its thread: the thread shows Grok Build's refusal, and your message goes to Cursor Agent, together with the conversation so far, without being shown twice. The session's Activity line and a notification say "Grok Build isn't available for this account yet; continuing on Cursor Agent. Guild tries Grok Build again after" a local time. If the refusal could not be saved, it ends "again on the next launch." instead. If Cursor Agent cannot be started, they say "Grok Build isn't available for this account yet, and Cursor Agent could not be started." A refused terminal session starts again on Cursor Agent with its first prompt.
- **One CLI per session.** A session stays on the program it started on, so it reopens on the same conversation: one started on Cursor Agent reopens on Cursor Agent even after Grok Build works again, and one started on Grok Build stays there until Grok Build refuses it.
- **Models.** While on the fallback, the grok models in the picker are Cursor Agent's (`cursor-agent models`). A session whose model Cursor Agent does not have runs on Cursor Agent's default model, and its Activity line says so.
- **Off when it cannot help.** The fallback needs a Cursor Agent that is a different program from Grok Build. When `cursor-agent` is the same file as Grok Build (for example both are links to `~/.grok/bin/agent-host`), or is not installed, nothing changes: the refusal is shown and remembered, and the session stays on Grok Build. The `guild` one-shot command on the command line always uses Grok Build.
