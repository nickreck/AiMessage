# Command line

Every command talks to the daemon, which starts on demand. This block is the exact output of `aimessage --help`.

```text
aimessage runs Claude Code and Grok sessions from one Mac app.

  aimessage                         open the app
  aimessage PROMPT                  ask the agent once in this terminal
                                   (-t tool  -m model  -r repo  -c continue latest  -n new conversation)
  aimessage shell                   keep asking, with conversation continuity per repo
                                   (/repo /model /models /tool /new /resume /open /status /doctor /exit)
  aimessage setup                   sign in and wire memory (-y --tools --no-memory --dry-run)

Sessions
  aimessage new [prompt]            start a session and attach (-r repo -b branch --base ref -m model
                                   -t claude|grok|auto -n name --no-repo --no-worktree --compare
                                   --read-only --default -d to stay detached)
                                   --quick starts a background quick session (--attach FILE, repeatable)
  aimessage ls [--watch|--history|--json]
  aimessage attach SESSION          Ctrl-\ detaches (or the ctrl+ key bound to "back")
  aimessage rename SESSION NAME
  aimessage pin|unpin SESSION
  aimessage switch SESSION MODEL [tool]
  aimessage kill|retry|close|rm|reopen SESSION
  aimessage diff SESSION
  aimessage ship SESSION [-m title] [--base branch] [--yes] [--merge merge|squash|rebase]
  aimessage history [query]

Work (a read-only manager plans, you steer with an autonomy slider)
  aimessage work new OBJECTIVE -r REPO [--base REF] [--title T] [--autonomy 1-9] [--dial NAME=1-5]...
                     [--shape solution|outcome|experiment|exploratory] [-m|--planner MODEL] [--effort|--planner-effort E]
                     [--attach FILE]... [--cap USD] [--json]
  aimessage work ls [--all] [--json]
  aimessage work show WORK [--json]   phase, autonomy, what needs you, sessions, worker status, consults, cost
  aimessage work plan WORK [VERSION]
  aimessage work answer WORK ENTRY TEXT|--you-decide
  aimessage work message WORK TEXT
  aimessage work chat WORK [--json]   the conversation with the planner: your messages, its replies, questions and updates
  aimessage work autonomy WORK [1-9] [--dial NAME=1-5]...   a level alone resets to that preset; --dial fine-tunes it
                     (dials: discovery, requirements, planner_freedom, plan_detail, supervision, consult_rights, code_review, test_level)
  aimessage work approve|reject WORK [VERSION] [--reason TEXT] [--raise-to USD]
  aimessage work pause|resume WORK
  aimessage work cancel|close WORK
  aimessage work cap WORK USD        this item's cost cap in dollars (0 removes it; --cap USD at "work new")
  aimessage work restart WORK manager|worker [PIECE]   relaunch a session fresh from the plan and ledger (PIECE: that builder)
  aimessage work questions [WORK] [--limit N] [--json]   what builders and reviewers asked the planner and what became of each (all requests without WORK)
  aimessage work events [--work ID] [--since 30d|RFC3339] [--text] [--format jsonl|csv]   the job event stream, one event per line (jsonl, the default) or csv with attrs as one JSON column; every job without --work (it follows the daemon's pages to the end), --text adds message text
  aimessage work summaries [--since 30d|RFC3339] [--format csv|jsonl]   one row per job: lead time, stages, spend, models, review rounds (csv by default)
  aimessage work pieces WORK [--json]   every piece: status, builder model, cost, branch
  aimessage work piece retry WORK PIECE   run a failed or blocked piece again
  aimessage work piece skip WORK PIECE --confirm   drop a piece; its dependents go ahead without it
  aimessage work pr retry WORK        try again to open the pull request of a finished request
  aimessage work graph WORK [--json]   the plan graph: each piece's grade, tier, builder model and estimated cost
  aimessage work route WORK PIECE MODEL [EFFORT]   choose the model for a piece yourself (routing keeps it)
  aimessage work route show [--json]   the routing table, weights and default planner
  aimessage work route simulate [--kind K] (--grade 1-5 | --facts FACT,FACT,...)
                     [--risk low|medium|high] [--context small|medium|large] [--budget USD] [--json]
                                      route a hypothetical piece: tier, candidates and why, cost range
  aimessage work rubric show [grading|review|question]   the rubrics new requests are created with (JSON)
  aimessage work rubric set FILE    replace rubrics from a JSON file (grading_rubric, review_rubric, question_rubric; - reads stdin)
  aimessage work rubric reset [grading|review|question|all]   back to the shipped rubric

Setup
  aimessage repo ls|add PATH [NAME]|clone URL [NAME]|rm NAME
  aimessage repo use NAME           set the current repo (checked against repo ls)
  aimessage repo use --none         clear it; "repo use" alone prints it
  aimessage worktrees ls|prune|rm PATH [--force]
  aimessage models [--refresh] [filter]   aimessage model ID
  aimessage tools [check|add|remove claude|grok]
  aimessage config show|get KEY|set KEY VALUE|edit|path
  aimessage status

Insight
  aimessage usage [--json]          monthly spend and token budgets
  aimessage cost [--session ID] [--json]   last request and session total (default: the session that last had usage)
  aimessage session ID [--json]     one session: tool, model, time, events, tokens by kind, cost
  aimessage analytics [--day|--week|--month|--quarter|--year] [-p|--previous N] [--from DATE --to DATE]
                     [--view time|activity|sessions|trends|all] [--repo NAME] [--idle MINUTES]
                     [--no-history] [--refresh] [--detail] [--csv|--json]
  aimessage analytics import        read Claude Code, grok and git history now
  aimessage analytics explore [DATASET] --by DIM,DIM --measure M,M [--where DIM=A,B] [--sort -KEY] [--limit N] [window] [--csv|--json]
  aimessage analytics schema [DATASET]   datasets, dimensions and measures explore accepts
  aimessage analytics report [--day|--week|--month|--quarter|--year] [-p N] [--csv|--json]
                                   business report: requests, dollars and hours
  aimessage analytics delivery [--day|--week|--month|--quarter|--year] [-p N] [--csv|--json]
                                   delivery report: what is in flight, stuck and on whom
  aimessage timesheet               alias of analytics (Hours view)
  aimessage meetings ls|import FILE|clear
  aimessage memory status|search|ingest|sources|explore|review|tidy|projects|wire|unwire
  aimessage prompts ls|add NAME TEXT|rm ID
  aimessage todos [--repo NAME|--all|--tag NAME] ls|tags|add TEXT|tag ID NAME|done ID|undo ID|rm ID|run ID|pri ID 0-3|link ID SESSION|prompt ID TEXT

Other
  aimessage doctor | update [--check] | quit [--when-idle|--cancel] | version
  aimessage issue [--bug|--feature] TITLE [-m BODY | --template] [--image FILE]...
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
| `ls` | `--watch` or `-w` redraws on change, `--json` prints rows, `--history` or `-a` lists closed sessions |
| `attach`, `open` | Attach. Ctrl-\ detaches, or the first `ctrl+` key bound to `back` in the keymap |
| `kill` | Stop the process, keep the session |
| `close` | Stop and move to history |
| `rm` | Stop and delete |
| `retry` | Restart, using the fallback model if set (a usage-limit failure switches to it automatically, see [Sessions](sessions.md)) |
| `reopen` | Resume a closed session |
| `switch SESSION MODEL [tool]` | Change model; a tool change shows a summary to confirm |
| `diff` | Print the worktree diff |
| `ship` | See [Shipping](shipping.md) |
| `history [query]` | Closed sessions matching name, repo or prompt |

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

`aimessage shell` keeps asking; prompts in the same repo with the same tool share one conversation.

| Shell command | What it does |
| --- | --- |
| `/repo`, `/repo NAME-or-PATH` | List repos, or switch to one |
| `/repo add PATH [NAME]`, `/repo clone URL [NAME]`, `/repo rm NAME` | Add, clone or remove |
| `aimessage repo rename NAME TITLE`, `aimessage repo rename NAME --clear` | Set or clear a repo's display name (up to 60 characters). The name itself does not change |
| `/model [NAME]`, `/model --clear`, `/model --default NAME` | Show, set for this shell, clear, or set the global default |
| `/models [words]` | List models |
| `/tool claude\|grok\|auto` | Force a tool, or route by model |
| `/new`, `/resume`, `/open` | Fresh conversation, reopen the latest, or open the tool with no prompt |
| `/session [prompt]` | Start a daemon session (same as `new`) |
| `/status`, `/doctor`, `/exit` | Show repo and model, check the install, leave |
| `/ls`, `/attach`, `/usage`, `/analytics`, `/memory`, `/todos`, `/prompts` | The AiMessage commands of the same name |

## Repos, tools, settings

`repo use NAME` checks NAME against `repo ls` and suggests a near match. `repo use` alone prints the current repo; `--none` clears it. `config edit` opens the settings as JSON in `$VISUAL` or `$EDITOR` and saves the keys you changed. See [Settings](settings.md) and [Models and budget](models-and-budget.md).

## Insight

`usage` and its alias `budget` print the month. `analytics` and `timesheet` are in [Analytics](analytics.md). Every analytics command (`analytics`, `explore`, `report`, `delivery`) takes the window `--day`, `--week`, `--month` (the default), `--quarter` or `--year`, and `-p N` goes N windows back; `--csv` prints the raw Hours CSV. `memory` is in [Memory](memory.md); `memory unwire` removes only AiMessage's hooks. `prompts` keeps saved prompts (`add NAME TEXT`), and `todos` (alias `todo`) keeps to-dos for the current repo (`--repo NAME` picks another, `--all` lists every repo's, and linking a session to a to-do with no repo adopts the session's): open ones sort by priority (`pri ID 0-3`), finished ones sink to the bottom. `todos run ID` starts a session on the to-do's prompt (or its title and notes) and links it; `ls` then shows that session's status, last commit and pull request, and the to-do finishes itself when the pull request merges. `link` attaches an existing session. Tags categorize to-dos like PR labels: `add --tag NAME TEXT`, `tag ID NAME` (or `-NAME` to remove), `tags` lists the ones in use, and `--tag NAME ls` filters. `ls` lists pinned sessions first (`pin`/`unpin`), then sessions needing you (approval, waiting, working), each newest prompt first.

`skill` keeps the [skill library](skills.md): `list`, `add ID NAME`, `import PATH` (a skill folder, a folder of skills, a plugin folder or a .zip), `rm ID`, `secret set ID NAME` (the value is read from standard input, never from an argument) and `secret rm ID NAME`.

## Issues

See [Shipping](shipping.md). `issue`, `feedback` and `bug` are the same command; `feedback` defaults to a feature, the others to a bug.

## Other

`update` runs `brew upgrade --cask nickreck/aimessage/aimessage`, re-wires memory and restarts the daemon; `update --check` only reports. `quit` stops the daemon (open sessions are resumed on the next start). `quit --when-idle` waits until no session is working or waiting for approval; `quit --cancel` drops that scheduled quit. `app` also opens the app.

Plumbing commands, not for daily use: `daemon` (run the daemon in the foreground), `mcp` (MCP server on stdio), `hook EVENT` (called by agent hooks), `api-schema` (print the OpenAPI document).

## Environment

| Variable | Effect |
| --- | --- |
| `AIMESSAGE_HOME` | Data folder, default `~/.aimessage` |
| `AIMESSAGE_CLAUDE_BIN`, `AIMESSAGE_GROK_BIN` | Agent binary to use |
| `AIMESSAGE_PROJECTS_FILE` | Location of `projects.toml` |
| `AIMESSAGE_EMBEDDER`, `AIMESSAGE_ONNXRUNTIME`, `AIMESSAGE_ONNX_MODEL_DIR`, `AIMESSAGE_MODEL_BASE_URL`, `AIMESSAGE_NO_MODEL_DOWNLOAD` | Memory embeddings, see [Memory](memory.md) |
