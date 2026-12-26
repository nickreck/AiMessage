# Command line

Every command talks to the daemon, which starts on demand. This block is the exact output of `guild --help`.

```text
Guild runs Claude Code and Grok sessions from one Mac app. Its command is guild.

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

Budgets are monthly spend (dollars) and monthly tokens. Unpriced usage stays unavailable.
```

`WORK` is a work item's id, an id prefix or its title (exact, then a unique fragment). See [Structured work](work.md).

`SESSION` is an id, an id prefix, or a name (exact, then a unique substring), among open and closed sessions. Exit status is 0 on success, 1 on an error and 2 for a usage error.

## Sessions

See [Sessions](sessions.md) for `new` flags (`--new-branch NAME` also exists), statuses and `switch`.

| Command | What it does |
| --- | --- |
| `new` | Start a session and attach (stays detached with `-d` or without a terminal) |
| `ls` | `--watch` or `-w` redraws on change, `--json` prints rows, `--history` or `-a` lists closed sessions. A session in several projects shows them all, the main one first (`app + mobile`) |
| `attach`, `open` | Attach. Ctrl-\ detaches, or the first `ctrl+` key bound to `back` in the keymap |
| `kill` | Stop the process, keep the session |
| `close` | Stop and move to history |
| `rm` | Stop and delete |
| `retry` | Restart, using the fallback model if set (a usage-limit failure switches to it automatically, see [Sessions](sessions.md)) |
| `reopen` | Resume a closed session |
| `switch SESSION MODEL [tool]` | Change model; a tool change shows a summary to confirm |
| `diff` | Print the worktree diff |
| `ship` | See [Shipping](shipping.md) |
| `history [query]` | Closed sessions matching name, any of their repos, or prompt |

## One shots and the shell

A first word that is not a command runs the prompt once in this terminal, in the current git repo (else `-r`, else the `repo use` repo). No daemon session is created.

| Option | What it does |
| --- | --- |
| `-r REPO` | Repo for this run |
| `-m MODEL` | Model for this run |
| `-t claude\|grok\|auto` | Force a tool |
| `-c` | Continue the tool's latest conversation in this repo |
| `-n` | Start a new conversation |
| `-p TEXT` | The prompt, as an option |

`-c` and `-n` cannot be combined. If a run fails and you are at a terminal and the other tool is enabled, you are asked whether to try it.

`guild shell` keeps asking; prompts in the same repo with the same tool share one conversation.

| Shell command | What it does |
| --- | --- |
| `/repo`, `/repo NAME-or-PATH` | List repos, or switch to one |
| `/repo add PATH [NAME]`, `/repo clone URL [NAME]`, `/repo rm NAME` | Add, clone or remove |
| `guild repo rename NAME TITLE`, `guild repo rename NAME --clear` | Set or clear a repo's display name (up to 60 characters). The name itself does not change |
| `guild repo deploy NAME WORKFLOW`, `guild repo deploy NAME --clear` | Set or clear the GitHub Actions workflow that deploys the repo: its file name (`cloud-deploy.yml`) or its name (`Deploy to production`), up to 200 characters. A deployment bug's fix counts as fixed only once a run of it succeeds. See [Bugs](bugs.md#deployment-bugs-wait-for-a-deploy) |
| `/model [NAME]`, `/model --clear`, `/model --default NAME` | Show, set for this shell, clear, or set the global default |
| `/models [words]` | List models |
| `/tool claude\|grok\|auto` | Force a tool, or route by model |
| `/new`, `/resume`, `/open` | Fresh conversation, reopen the latest, or open the tool with no prompt |
| `/session [prompt]` | Start a daemon session (same as `new`) |
| `/status`, `/doctor`, `/exit` | Show repo and model, check the install, leave |
| `/ls`, `/attach`, `/usage`, `/analytics`, `/memory`, `/todos`, `/prompts` | The Guild commands of the same name |

## Repos, tools, settings

`repo use NAME` checks NAME against `repo ls` and suggests a near match. `repo use` alone prints the current repo; `--none` clears it. `config edit` opens the settings as JSON in `$VISUAL` or `$EDITOR` and saves the keys you changed. See [Settings](settings.md) and [Models and budget](models-and-budget.md).

## Insight

`usage` and its alias `budget` print the month. `analytics` and `timesheet` are in [Analytics](analytics.md). Every analytics command (`analytics`, `explore`, `report`, `delivery`) takes the window `--day`, `--week`, `--month` (the default), `--quarter` or `--year`, and `-p N` goes N windows back; `--csv` prints the raw Hours CSV. `memory` is in [Memory](memory.md); `memory unwire` removes only Guild's hooks. `prompts` keeps saved prompts (`add NAME TEXT`), and `todos` (alias `todo`) keeps to-dos for the current repo (`--repo NAME` picks another, `--all` lists every repo's, and linking a session to a to-do with no repo adopts the session's): open ones sort by priority (`pri ID 0-3`), finished ones sink to the bottom. `todos issue ID` creates a GitHub issue for the to-do and links it; finishing the to-do closes the issue. `todos run ID` starts a session on the to-do's prompt (or its title and notes) and links it; `ls` then shows that session's status, last commit and pull request, and the to-do finishes itself when the pull request merges. `link` attaches an existing session. Tags categorize to-dos like PR labels: `add --tag NAME TEXT`, `tag ID NAME` (or `-NAME` to remove), `tags` lists the ones in use, and `--tag NAME ls` filters. `ls` lists pinned sessions first (`pin`/`unpin`), then sessions needing you (approval, waiting, working), each newest prompt first.

`link` charts how work relates (see [Linked work](links.md)). `ITEM` and `OTHER` are a commission's or an errand's id, and `LINK` is a link's id (`link ls` prints it last on each line). `link ls ITEM` lists the links of `ITEM`, one line each: whether it is suggested or confirmed, how `ITEM` stands to the other item (builds on, built on by, related to), that item's kind, title and id, then the link's id. `link add ITEM builds-on OTHER` says `ITEM` extends or continues `OTHER`; `related-to` has no direction. `link keep` keeps a suggested link, and `link rm` removes a link or declines a suggestion. A pair of items has at most one link, and a loop of builds-on links is refused.

`skill` keeps the [skill library](skills.md): `list`, `add ID NAME`, `import PATH` (a skill folder, a folder of skills, a plugin folder or a .zip), `rm ID`, `secret set ID NAME` (the value is read from standard input, never from an argument) and `secret rm ID NAME`.

## Issues

See [Shipping](shipping.md). `issue`, `feedback` and `bug` are the same command; `feedback` defaults to a feature, the others to a bug.

## Other

`update` runs `brew upgrade --cask nickreck/guild/guild`, re-wires memory and restarts the daemon; `update --check` only reports. `quit` stops the daemon (open sessions are resumed on the next start). `quit --when-idle` waits until no session is working or waiting for approval; `quit --cancel` drops that scheduled quit. `app` also opens the app.

Plumbing commands, not for daily use: `daemon` (run the daemon in the foreground), `mcp` (MCP server on stdio), `hook EVENT` (called by agent hooks), `api-schema` (print the OpenAPI document).

## Environment

| Variable | Effect |
| --- | --- |
| `GUILD_HOME` | Data folder, default `~/.guild` |
| `GUILD_CLAUDE_BIN`, `GUILD_GROK_BIN` | Agent binary to use |
| `GUILD_PROJECTS_FILE` | Location of `projects.toml` |
| `GUILD_EMBEDDER`, `GUILD_ONNXRUNTIME`, `GUILD_ONNX_MODEL_DIR`, `GUILD_MODEL_BASE_URL`, `GUILD_NO_MODEL_DOWNLOAD` | Memory embeddings, see [Memory](memory.md) |
