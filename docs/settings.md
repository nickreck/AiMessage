# Settings

Settings are one JSON document stored in `~/.guild/guild.db`. The Mac app (Settings, `cmd+,`) and the command line edit the same document.

```bash
guild config show                  # the whole document
guild config get monthly_budget    # one key
guild config set notify false
guild config set repos_dir ~/src
guild config edit                  # open as JSON in $VISUAL or $EDITOR; changed keys are saved
guild config path                  # the database file that holds it
```

## Setting values

`config set KEY VALUE` reads VALUE as JSON when it parses (`true`, `5`, `["a","b"]`, `{"claude":50}`) and as plain text otherwise. A text field keeps your text even if it looks like a number. The list fields `tools`, `worktree_copy`, `claude_args` and `grok_args` also accept comma separated text: `guild config set worktree_copy ".env,.env.*,*.local"`.

**Dotted keys** change one entry of a map without touching the rest:

```bash
guild config set monthly_budget.claude 50
guild config set monthly_token_budget.all 8000000
guild config set keymap.new '["n","cmd+n"]'
```

Clear a dotted entry with an empty value or `null`:

```bash
guild config set monthly_budget.claude ""
guild config set keymap.new null      # back to the default binding
```

Only one level of dotted key is supported, and only on map settings (`monthly_budget`, `monthly_token_budget`, `window_budget`, `window_token_budget`, `keymap`, `timesheet_categories`). A value that fails validation is rejected and nothing is saved. `~` at the start of `repos_dir`, `claude_path` and `grok_path` expands to your home folder.

## Every setting

| Key | Type | Default | Meaning |
| --- | --- | --- | --- |
| `repos_dir` | text | empty | Folder whose direct subfolders that are git repos show up as repos |
| `repos` | list of `{name, path, title, deploy_workflow}` | empty | Repos you added. Use `repo add`, `repo clone` and `repo rm`. `title` is an optional display name (up to 60 characters) the app shows instead of the name; set it with `repo rename NAME TITLE`. `deploy_workflow` (text, default empty, up to 200 characters, trimmed) is the GitHub Actions workflow that deploys the repo, by file name (`cloud-deploy.yml`) or name: a deployment bug's fix counts as fixed only once a run of it succeeds on the fix's merge commit or a later commit of the default branch. Empty means the owner marks such fixes deployed by hand. Set it with `repo deploy NAME WORKFLOW`; a repo found under `repos_dir` is added to the list when you set it |
| `active_repo` | text | empty | Current repo for one shots, `new` and to-dos. Use `repo use` |
| `tools` | list of `claude`, `grok` | empty | Enabled agents. Use `tools add` and `tools remove`, or setup |
| `model` | text | `opusplan` | Default model for new sessions; the agent that lists it runs them. Empty means the first enabled agent's own default |
| `monthly_budget` | map tool to dollars | empty | Monthly spend limit. Keys `claude`, `grok`, `all` |
| `monthly_token_budget` | map tool to tokens | empty | Monthly token limit. Keys `claude`, `grok`, `all` |
| `window_budget` | map window to dollars | empty | Claude's spend limits. Keys `claude_5h` (rolling 5 hours), `claude_week` (rolling 7 days) |
| `window_token_budget` | map window to tokens | empty | Claude's token limits, same keys |
| `usage_mode` | `cost`, `tokens` | `cost` | How spend is tracked, set in the setup wizard and under Budgets in Settings; what the toolbar meter shows: dollars spent against the budget, or tokens used against the allotment |
| `session_view` | `chat`, `terminal` | `chat` | How a new session opens in the Mac app: as a [chat](sessions.md#chat-view) or in the agent's own terminal. The command line and compare always use the terminal |
| `notify` | bool | `true` | Notify when a session you are not watching needs you. The Mac app posts it; with no app connected the daemon does |
| `activity_log` | bool | `true` | Record typing, watching and agent time for analytics |
| `timesheet_categories` | map of repo name to category | `{}` | Timesheet category for each repo, set one with `config set timesheet_categories.REPO "Category"` and clear it with an empty value. A repo with no entry is its own category. See [Analytics](analytics.md) |
| `timesheet_idle_min` | whole number, 0 or more | `5` | Pauses up to this many minutes inside a work stretch count as work. 0 turns it off |
| `worktree_copy` | list of patterns | `.env`, `.env.*`, `*.local` | Git-ignored files copied into new worktrees |
| `readonly_write_paths` | list of paths | Go, Swift, npm and Cargo caches, `~/.cache` | Folders the Bash sandbox of a [read-only session](sessions.md#read-only-sessions) may write besides its own scratch checkout, so tests and builds can fill their caches. `~` and `$VARS` expand when the session launches; an unset variable is dropped. Must be absolute or start with `~` or `$`, may not be `/` or the home folder, and may not be inside a `.git` folder |
| `readonly_allow_commands` | list of text | empty | Extra commands a read-only session may run, each a command prefix such as `make lint` or `/opt/tools/query`, allowed with any arguments. Most project commands need no entry: tests, builds, `go run` of code in the checkout, the repository's own scripts (`bash scripts/x.sh`, `./scripts/x`), `$(…)`, loops and redirects into `$TMPDIR` are already allowed (see [Read-only sessions](sessions.md#read-only-sessions)). A reviewer may run even more (see [What a reviewer may run](factory.md#review)). The guard still refuses writes outside temp and anything chained to a command that is not allowed |
| `readonly_allow_env` | list of variable names | empty | Extra environment variables a read-only session may set with `export NAME=…` or `NAME=… command`, besides the built-in safe ones (`CI`, `LANG`, `DEVELOPER_DIR` and the like). Each entry is a name of letters, digits and `_` that does not start with a digit. `PATH`, `IFS`, `BASH_ENV`, `ENV`, `CDPATH`, `SHELLOPTS`, `PROMPT_COMMAND`, `HOME`, `TMPDIR`, the zsh names `FPATH`, `ZDOTDIR`, `MANPATH` and `MODULE_PATH`, and names starting `LD_`, `DYLD_`, `GIT_` or `GUILD_SOCK` are refused when saved, whatever their case (zsh ties lowercase `path` to `PATH`), since they change which programs run or where files go. A value still may not be a `$` word, contain `..` or point into temp. A variable a tool reads as flags or code paths (`GOFLAGS`, `NODE_OPTIONS`, `PYTHONPATH`, `RUBYOPT`) can make that tool run other programs, so add one only when you trust what it allows |
| `readonly_allowed_hosts` | list of hosts | `proxy.golang.org`, `sum.golang.org`, `api.github.com`, `github.com` | The hosts the sandbox of a read-only session (master or reviewer) may reach besides `localhost` and `127.0.0.1`, which are always open so tests can start and call local servers. Each entry is a lowercase host name or `*.name` for its subdomains, with no scheme, port or path; a bare `*` is refused. The defaults let Go fetch modules and `gh` read pull requests and issues. Note that with GitHub open, a session can reach GitHub with your `gh` sign-in: the guard only lets `gh` read, but the token is in reach of any program the session runs. To close GitHub, keep only the Go hosts: `guild config set readonly_allowed_hosts proxy.golang.org,sum.golang.org`. Unix sockets stay closed whatever this says |
| `skills` | list of skills | empty | The [skill library](skills.md): each entry bundles a plugin folder, MCP servers and secret references (`keychain:NAME`, `env:NAME`; never a value) that a session can be given. Normally edited with `guild skill` or `/v1/skills`; a literal credential in `env` is refused |
| `work_autonomy` | whole number 1 to 9 | `5` | The autonomy preset a new [work item](work.md) starts at: 1 Free rein to 9 Strict, 5 Balanced (see [Autonomy](work.md#autonomy)). Fine-tuned dials are per commission, not a setting. The Mac app has no setting for it: the New commission sheet starts from this value, and you change the default with `guild config set work_autonomy N` |
| `work_loop_rounds` | whole number 0 to 1000 | `6` | How many manager and worker rounds in a row may leave the worker's branch unchanged before the [work](work.md#loop-guard) is paused and you are asked. `0` turns the guard off |
| `work_max_builders` | whole number 1 to 8 | `3` | How many builder sessions of one [work item](factory.md#execution-parallel-builders) run at the same time. Builders that wait for the master's verification count too |
| `work_dial_experiment` | number 0 to 1 | `0` | The share of new commissions randomised into an arm of the dial experiment: `max` runs Discovery and Plan detail at 5, `preset` leaves them at the autonomy slider's values. It tells whether stricter planning pays for itself in cheaper building and review. Off at 0. A commission whose request sets either dial is never randomised ([work.md](work.md#dial-experiment)) |
| `work_consult_limit` | whole number 1 to 100 | `4` | How many consults one piece's builder may send the master before the piece is failed for you to decide ([when a builder cannot finish](factory.md#when-a-builder-cannot-finish)). A commission can override it with its own `consult_limit` when it is created ([work.md](work.md#api)) |
| `work_cost_cap_usd` | number of dollars, 0 to 1000000 | `0` | Default [cost cap](work.md#cost-cap) of a work item (the cost of its sessions together). `0` means no cap; an item can carry its own with `guild work cap` |
| `work_manager_model`, `work_worker_model` | text | empty | Model of a work item's manager and of its worker. Empty means the default model. Work agents are Claude. `work_manager_model` is the older name of the master default: it applies when `work_planner_model` is empty. The worker setting is used when the plan has no [graph](factory.md#execution-parallel-builders); with a graph each builder runs on its piece's routed model |
| `work_planner_model`, `work_planner_effort` | text | empty | The master (the manager) a new commission starts with, a Claude chat model; the effort is `low`, `medium`, `high`, `xhigh` or `max`. Empty falls back to `work_manager_model` and `work_manager_effort`. A request can choose its own (`planner_model`, `planner_effort`) |
| `work_grading_rubric` | JSON | `null` (the shipped rubric) | The [grading rubric](factory.md#grading-rubric-work_grading_rubric): categories with facts, levels and weights, floors, the risk and context rules and the facts code sets. Saving validates every reference and lists every problem. A request keeps the rubric it was created with. Migrated: the first start of a version with [rubric files](factory.md#your-rubric-files) backs it up and clears it, once; set afterwards (through the API), it applies |
| `work_routing_weights` | JSON | `null` (ambiguity .20, blast_radius .15, security .15, external_impact .10, cost .05, latency .05, novelty .15, verifiability .15) | The older way to set the category weights: used only while there is no `work_grading_rubric` (which carries its own), as the weights of the shipped rubric. A value with the old keys (breadth, risk_score) reads as the defaults. Migrated: the first start of a version with [rubric files](factory.md#your-rubric-files) backs it up and clears it, once; set afterwards (through the API), it applies |
| `work_question_rubric` | JSON | `null` (the shipped facts) | The [question rubric](factory.md#question-rubric-work_question_rubric): the yes or no facts the master states when it answers a builder, which class each one forces, which make the decision important, and what a pure lookup with a true fact becomes. Migrated: the first start of a version with [rubric files](factory.md#your-rubric-files) backs it up and clears it, once; set afterwards (through the API), it applies |
| `work_routing_guide` | text (markdown, up to 64 KB) | empty | The old routing guide. Migrated: the first start of a version with [rubric files](factory.md#your-rubric-files) moves it into the file `routing/Routing guide.md` and clears it, once. It is not read otherwise: write routing guides in Settings, Rubrics, Picking builders and reviewers |
| `work_sensitive_paths` | JSON | `null` (the shipped paths that fit the rubric) | Path glob to [rubric fact](factory.md#facts-set-by-code): a piece whose scope reaches the glob gets that fact set to yes by code. Every fact must exist in the grading rubric; saving lists every problem. Editable in Settings, Routing, where each fact is picked from the grading rubric |
| `work_review_rubric` | JSON | `null` (the shipped items) | List of review items `{id, question, required?, when?}` the reviewer must answer; `when` is `<category> >= N` with a category of the grading rubric. `null` restores the shipped list. Migrated: the first start of a version with [rubric files](factory.md#your-rubric-files) backs it up and clears it, once; set afterwards (through the API), it applies |
| `rubric_library` | list | empty | The entries of the old rubric library (`{id, name, description, projects, created_at}`, with files under `$GUILD_HOME/rubrics/<id>`). Migrated: the first start of a version with [rubric files](factory.md#your-rubric-files) moves each entry's markdown and checks into `code-review` files and clears it, once. It is not read otherwise |
| `work_manager_effort`, `work_worker_effort` | text | empty | Thinking effort of the manager and the worker: `low`, `medium`, `high`, `xhigh` or `max`. Empty means Claude's default |
| `claude_path`, `grok_path` | text | empty | Binary to use. Empty means find it by name |
| `claude_args`, `grok_args` | list of text | empty | Extra arguments added to every launch of that agent |
| `claude_fallback`, `grok_fallback` | text | empty | Model that Retry, and the automatic switch on a usage limit, use |
| `auto_fallback` | bool | `true` | Relaunch a session once on its fallback model when it exits on a usage or rate limit |
| `switch_summary` | bool | `true` | Draft a handoff summary when a session changes agent |
| `memory_enabled` | bool | `true` | Give new sessions memory context. Setup with `--no-memory` sets it to false |
| `grok_no_builtin_memory` | bool | `false` | Start Grok with `--no-memory` so only Guild memory is used |
| `issue_repo` | text, `owner/name` | `nickreck/Guild` | GitHub repo that `issue` files into |
| `active_scheme` | text | `system` | Color scheme name |
| `schemes` | list of schemes | `system`, `day`, `night`, `auburn`, `falcons`, `nordic` | Color schemes, see below |
| `key_style` | `vim`, `classic` | `vim` | Which set of default shortcuts the Mac app uses (Settings, Keys). `keymap` holds only the keys you changed over it |
| `keymap` | map action to key list | see below | Shortcuts for the Mac app |
| `audience` | `engineer`, `domain_expert` | `engineer` | Who you are: an engineer sees key hints and technical detail; a domain expert sees no key hints (every key still works) and the master asks only business and domain questions. Asked in the setup wizard; Settings, General, How you work |
| `chrome_default` | bool | `false` | Start new Claude sessions with Claude in Chrome on |
| `setup_complete` | bool | `false` | Set when setup has run |
| `version` | whole number | `1` | Settings format version. Leave it alone |
| `pr_summary` | bool | `true` | Ship drafts the pull request title and body with the session's agent. Off: the title is the first commit subject and the body lists the commit subjects |
| `embedder` | `auto`, `hash`, `onnx` | `auto` | Memory embedder, applied at daemon start and when changed. `hash` never uses ONNX; `auto` and `onnx` use it when the runtime and model are available. `GUILD_EMBEDDER=hash` overrides it |
| `cloud_github_client_id` | text | the Guild GitHub App | Client id of the GitHub App used to sign in. Public. Empty means the default |
| `cloud_repos` | list of text | empty | Names of the local projects that sync with the cloud. Sync is off for every other project, and only for github.com origins |

Validation: `tool` must be `auto`, `claude` or `grok`; `session_view` must be `chat` or `terminal`; `embedder` must be `auto`, `hash` or `onnx`; `tools` may only hold `claude` and `grok`; budgets and `timesheet_idle_min` cannot be negative. A budget of 0 means no limit. `POST /v1/settings` refuses the `cloud_*` keys; change them in Settings > Cloud sync or with the `/v1/cloud` routes.

The `audience` setting in Settings, General, How you work:

![Settings, General: switching from Engineer to Domain expert hides the key hints](https://raw.githubusercontent.com/nickreck/Guild/master/assets/audience.gif)

## Color schemes

A scheme has a name and six colors written `#RRGGBB`: `background`, `foreground`, `accent`, `warning`, `danger` and `muted`. The scheme colors the whole window (session list, panels, sheets) and the terminal. `system` follows the macOS light or dark appearance and cannot be edited or deleted.

Built-in schemes: `system`, `day`, `night`, `auburn`, `falcons` (shown as "Atlanta Falcons") and `nordic`. The last three are dark. Built-ins appear for existing users after an update; your own schemes are kept after them. Built-ins cannot be deleted or overwritten: `POST /v1/schemes` with a built-in name returns 400, so save a copy under a new name. A custom scheme you saved earlier under a built-in's name keeps that name and replaces the built-in. Change the active scheme with `guild config set active_scheme nordic`, or in Settings, Appearance.

In Settings, Appearance you pick a scheme from swatch cards, then edit it with color pickers or hex fields (`#RGB` or `#RRGGBB`), save it under a new name, and delete your own schemes. Live badges show the contrast of text on the background and of the button label on the accent color, graded against WCAG: 4.5 to 1 is AA and 7 to 1 is AAA. The built-in schemes keep text at 7 to 1 or better. The label on accent-filled controls (the selected session row, prominent buttons) is white when it reaches 4.5 to 1 on the accent; otherwise it is the scheme background if that reaches 4.5 to 1, otherwise white or black, whichever contrasts more. This changes `night`, whose selected-row text is now `#16181D` instead of white. The Generate button asks Claude to propose a palette from a description such as "warm dusk"; it fills the editor and you save it yourself. These actions map to `POST /v1/schemes`, `DELETE /v1/schemes/{name}`, `POST /v1/schemes/check` and `POST /v1/schemes/describe`.

## Keyboard only

Everything in the Mac app can be reached without the mouse.

- **Hints.** Press `;` (the `hints` action) in any window or sheet outside a terminal. Every button, menu, tab, toggle, link, text box and list row gets a yellow label; type it to click that control, Esc to cancel.
- **Moving.** `j`/`k`, `gg`/`G` and `ctrl+d`/`ctrl+u` move through the list of commissions and errands and every pick list, and scroll sheets and Settings. `:` opens the command palette.
- **Text boxes.** Every text box has Vim. It opens in insert mode so typing works at once; Esc (the `text_normal` action) goes to normal mode, which supports counts, `h j k l w W b B e E 0 ^ $ gg G f F t T ; , % { }`, the operators `d c y` with motions and text objects (`iw aw i" a" i( a( i[ i{`), `x X D C s S r J ~ p P u ctrl+r .`, and `v`/`V` selection. Esc in normal mode is left to the app, so it still closes a sheet. The mode shows in the hint bar. In Settings, Keys you can turn this off or remap normal-mode keys (for example `H=^, L=$`).

## Keymap

The keymap maps an action to a list of bindings. A binding is a single key (`n`, `?`, `enter`, `\`), or modifiers joined with `+` and one key (`cmd+n`, `shift+cmd+g`, `ctrl+\`). Modifiers are `cmd`, `shift`, `ctrl` and `alt` (or `opt`). Single keys work in the list of commissions and errands when no text box has focus; bindings with a modifier work everywhere in the app. A binding of two plain keys (`gg`) is a sequence: press them one after the other. Edit them in Settings, Keys (click a binding to record a new one), or with `guild config set keymap.ACTION '["key","key"]'`. Any action you have not changed keeps its default, which depends on the key style in Settings, Keys: Vim (the default) or Classic.

| Action | Vim (default) | Classic |
| --- | --- | --- |
| `analytics` | `ga`, `shift+cmd+t` | `t`, `shift+cmd+t` |
| `back` | `ctrl+\` | `ctrl+\` |
| `bottom` | `G`, `end` | `G`, `end` |
| `budget` | `gb` | `b` |
| `close` (Close) | `dd` | `x` |
| `command` | `:` | `:` |
| `compare` (Compare Claude and Grok) | `alt+cmd+n` | `v`, `alt+cmd+n` |
| `doctor` | `shift+cmd+o` | `shift+cmd+o` |
| `down` | `j`, `down` | `j`, `down` |
| `feedback` | `!` | `!` |
| `half_down` | `ctrl+d`, `pgdown` | `ctrl+d`, `pgdown` |
| `half_up` | `ctrl+u`, `pgup` | `ctrl+u`, `pgup` |
| `help` | `?`, `cmd+/` | `?`, `cmd+/` |
| `hints` | `;` | `;` |
| `history` (History) | `gh`, `shift+cmd+y` | `h`, `shift+cmd+y` |
| `insert` (Start typing in the start box) | `i` | (none) |
| `memory` | `gm` | `m` |
| `model` (Change model) | `shift+cmd+m` | `c`, `shift+cmd+m` |
| `new` (New errand) | `o`, `cmd+n` | `n`, `cmd+n` |
| `new_background` (New errand in the background) | `shift+cmd+n` | `N`, `shift+cmd+n` |
| `new_job` (New commission) | `O`, `shift+cmd+j` | `shift+cmd+j` |
| `next` | `gt`, `cmd+]` | `cmd+]` |
| `open` | `enter`, `l` | `enter`, `l` |
| `palette` | `cmd+k` | `cmd+k` |
| `prev` | `gT`, `cmd+[` | `cmd+[` |
| `quick` (Quick errand) | `shift+cmd+k` | `a`, `shift+cmd+k` |
| `quit` | `:q`, `cmd+q` | `q`, `cmd+q` |
| `refresh` | `r` | `r` |
| `rename` (Rename) | `cw` | `e` |
| `retry` (Retry) | `.` | `f` |
| `search` (Search) | `/` | `/`, `i` |
| `search_next` (Next search match) | `n` | (none) |
| `search_prev` (Previous search match) | `N` | (none) |
| `settings` | `gs`, `cmd+,` | `s`, `cmd+,` |
| `ship` (Ship) | `p`, `shift+cmd+g` | `p`, `shift+cmd+g` |
| `sidebar` (work page) | `h`, `\`, `cmd+\` | `\`, `cmd+\` |
| `text_normal` | `esc`, `ctrl+[` | `esc`, `ctrl+[` |
| `todos` | `gd`, `shift+cmd+d` | `d`, `shift+cmd+d` |
| `top` | `gg`, `home` | `gg`, `home` |
| `up` | `k`, `up` | `k`, `up` |
| `usage` | `gu` | `u` |
| `work_page_next` (Next section of a commission) | `alt+cmd+]` | `alt+cmd+]` |
| `work_page_prev` (Previous section of a commission) | `alt+cmd+[` | `alt+cmd+[` |

The command line reads one binding: `guild attach` detaches with the first `ctrl+KEY` binding of `back` (Ctrl-\ by default). The rest of the keymap is for the Mac app.

## Rubrics pane

Settings, Rubrics holds [your rubric files](factory.md#your-rubric-files), in one list with a section per use:

- **Code review**: builders follow the markdown and the reviewer judges it; the scripts are checks run on each finished branch.
- **Estimating cost and time**: the master reads the markdown when it answers the grading facts; the scripts report grading facts per piece. Below the files, **Sensitive paths** lists the file patterns that set a fact by themselves (a path with a pattern and a fact each, Add a path, Back to Guild's list and Save).
- **Picking builders and reviewers**: the master reads the markdown when it picks each piece's builder and reviewer; the scripts pick them per piece (builder, thinking effort and reviewer), and their choice is final. There is no routing table: this is the only place builders are chosen. Below the files, **Try it** runs the scripts that are on on a piece you describe.

Each file is a row (a document or a script, its name without the extension) with a switch to turn it off and on, Edit and Remove (which asks first). Show Guild's own rubrics lists the ones that ship with Guild, which are on until you switch them off and can be switched but not edited or removed; add a file of the same name to replace one. New rubric and New script start a file; a new script starts from a short template showing what that use's scripts read and print. The editor has the name, the text in a fixed-width font, a preview for markdown, and Save (⌘S); Cancel asks before it discards changes. Drop `.md` or `.py` files on a section to copy them in (a taken name becomes "<name> 2"); other files are refused with a message. Files you add or change in Finder show up after a reload. Changes apply to new requests; requests already running keep the rubrics they started with. The setup wizard's Rubrics step shows the same list. If moving your old rubrics into files failed when Guild started, the pane says why (the `migration_error` of `GET /v1/rubrics`): they are unchanged, and Guild tries again at the next start.

The structured grading, review and question rubrics are not edited here: they are settings (`work_grading_rubric`, `work_review_rubric`, `work_question_rubric`) set through the API, and what a question reaches you is decided by the commission's autonomy level.

## Skills pane

Settings, Skills lists the [skill library](skills.md#managing-skills-in-the-app): add, edit and remove skills and set their credentials.

## Tools pane

Settings, Tools shows each agent that Guild found, with its version, path and whether it is signed in. For each agent you can set the binary path, extra arguments (comma separated) and check it. The same page edits `worktree_copy`. If an agent is missing, onboarding offers its install command (Claude Code: the official install script; Grok: `brew install --cask grok-build`) and the sign-in command (`claude auth login`, `grok login`), run in a helper terminal. From the command line:

```bash
guild tools                 # found, signed in or out, enabled
guild tools check grok
guild tools add grok        # enable
guild tools remove grok     # stop using it; the program stays installed
guild config set claude_path /opt/tools/claude
guild config set claude_args "--verbose"
guild config set claude_fallback sonnet
```

## Related

[Models and budget](models-and-budget.md) for the budget keys, [Memory](memory.md) for the memory keys, [Cloud sync](cloud-sync.md) for sharing and the phone.
