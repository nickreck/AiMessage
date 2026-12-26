# Cloud sync

Cloud sync shares a project's Guild work with the people who work on the same GitHub repo. Teammates see each other's commissions, errands, chat, to-dos, project memory and shared settings, on their Macs and on their iPhones. Agents still run only on each person's own Mac. The cloud carries state and commands, and nothing else.

Sync is **off by default**. It is turned on per project, and only for repos with a github.com origin.

## What it does

- Each synced repo has one shared picture of its work. Whoever runs an item is the only one who changes it.
- Anyone else who acts on an item (answers a question, approves a plan, sends a message) sends a command. The Mac that runs the item carries it out. The first answer wins; a later answer to the same question is "already answered".
- Access follows GitHub. Read access to the repo lets you view; write access lets you send commands and change the shared settings.

### The personal space

Some answers are not shared with the repo. A command that asks for an answer (Analytics on the phone, and Draft with AI for a ship) gets its reply in your **personal space**, through `PUT` and `GET /v1/me/records/reply/{command id}` (see [the cloud service API](api.md#the-cloud-service-api)).

- **Yours.** A reply belongs to the GitHub account that sent the command. Only that account can read it; anyone else, or an unknown id, gets "not found".
- **Written by one Mac only.** Only the Mac the command was sent to can write its reply, and only while the command is still waiting. Any later write is refused as "already answered".
- **Size and life.** A reply is at most 1 MiB. It is kept 7 days after its last write, and an account keeps at most 200 replies: a new one drops the oldest.
- **Never in the repo.** Replies are not records, so they never appear in a repo's feed or its record list.

## Setup

1. **The address is built into Guild.** Guild's cloud address is fixed when Guild is built, so nobody enters one and nobody can change it. Nothing connects before you sign in, and no project syncs before you switch it on.
2. On your Mac, open **Settings > Cloud sync**, choose **Sign in with GitHub** (Guild shows a short code and opens GitHub, where you enter it; it asks GitHub for no more than it needs, see [The Guild GitHub App](#the-guild-github-app)), and switch on each project you want to sync. Once signed in, your Mac also sends a few [usage statistics](#usage-statistics).
3. On your iPhone, sign in with GitHub.

These settings live in the settings document (see [Settings](settings.md)):

| Key | Default | Meaning |
| --- | --- | --- |
| `cloud_github_client_id` | the Guild GitHub App | The client id of Guild's GitHub App. Public, not a secret. Empty uses the default. The id of the older OAuth app also uses the default |
| `cloud_repos` | empty | The names of the local projects that sync. Sync is off for every other project |

Your GitHub sign-in is kept in the macOS Keychain under the item "Guild cloud". It is never written to the settings document.

## The Guild GitHub App

Guild signs in through a GitHub App the project owner registered. It is already registered; you do not need to create one. It must have **Enable Device Flow** switched on in its GitHub settings.

- It has **read-only** permissions: repository metadata, pull requests and checks. It cannot read or write your code.
- It sees only the repos you **install it on**. For a private repo (or any repo you want to sync), install the Guild app on it in GitHub: Settings > Applications > Installed GitHub Apps > Guild > Configure. Until you do, the repo is refused (`403`) and Guild tells you to install the app.
- It signs in with GitHub's device flow, so no client secret is needed on your Mac or phone.
- The sign-in lasts eight hours and renews itself for months; Guild refreshes it without asking. To revoke it, remove "Guild" under GitHub > Settings > Applications.
- If you signed in before the Guild GitHub App existed, sign out and sign in again once. The old sign-in could not see private repos.
- Access follows the repo's own permissions. Read access lets you see the synced items. Write access also lets you send commands, answer prompts, and change the shared settings. There is no extra switch on each Mac.

## What syncs and what never does

**Syncs, for each synced repo:**

- open commissions, with their plan, status, questions and the last 50 ledger entries. Each also carries its eight resolved dials (the same values as the Mac's policy, which the phone compares with its preset to show "Custom"), its pieces (title, state, builder model, cost, and the ids of the pieces each one waits for, up to 50 of them), pieces done of total, the spend and budget cap, the pull request with its checks state and three flags (`draft`, `merge_waiting` for a merge that waits on checks, and `mend_running` for a Mend run on it; an older Mac that does not send them reads as false), the bugs found in it (see below), the overlaps with other work, the builder questions still open, the health lines, the final report, and the agents. A budget approval that waits for you is published too, with its kind (start or cap) and cap;
- the activity entries of a commission, as an allow-listed copy of their data: flags and a few fixed words only, never free text or file paths;
- the newest 50 closed commissions and the newest 50 closed errands of each repo, marked closed. Closed builder sessions are not published;
- sessions, including errands (an errand is a session with no commission). An errand also carries its cost, the context left, its branch, its pull request and whether it is closed;
- chat as text. Thinking and tool steps go up as short summaries, and an attachment goes up as its name only;
- all to-dos of the repo;
- the repo's project memory (records about that project);
- shared rubrics, skills and memory rules (see [Shared rubrics and skills](#shared-rubrics-and-skills));
- the permission requests a session is waiting on: the tool name and a short summary.

**Bugs** of a commission sync with it: each one's id, title, description (cut at 1000 bytes), state (`open`, `fixing`, `awaiting_deploy`, `fixed`, `wont_fix` or `duplicate`), severity, who it hits (impact), the way to fix that triage suggested, when it was created, and when its fix deployed. Severity and impact are empty until triage or the owner sets them.

**Limits count bytes, not characters.** Each text cut is a number of UTF-8 bytes, cut on a whole character. So a long non-English text (Chinese, Japanese, emoji) is cut sooner than the same length of English. A worst-case commission body is about 664 KB, which stays under the 1 MiB request limit.

**Never syncs:**

- **diffs and code.** An errand's changes stay on the Mac. A phone's Ship sheet asks the Mac to write the commit and pull request text, and never shows a diff.
- **private sessions.** Mark a session private in Settings > Cloud sync and it is never uploaded;
- global memory (only project memory syncs);
- analytics, usage, terminals, shell history and meetings. A phone's Analytics answer goes only to your personal space. The only exceptions are the few counts listed in [Usage statistics](#usage-statistics) and the numbers listed in [Cost history](#cost-history), which a signed-in Mac sends whether or not any project syncs;
- secrets, Keychain values and tokens;
- local file paths. The repo, worktree, Guild and home folders are replaced with placeholders, and paths inside tool summaries become file names.

Text people type is shared as written, apart from secret redaction and the folder placeholders above. Do not type a secret into a synced chat.

Turning sync off for a project removes that project's items from the cloud, and the Mac forgets its copy of the mirror.

## Who's looking

When someone opens one of a synced project's commissions, errands or sessions, the people who can see that project see who is there: "alice is watching", or "alice is active now" while they type or send something in it (for a minute after the last time they did). It works like the faces at the top of a shared document. Your own other Macs show too, under your own name.

- **What is shared:** your GitHub login, which synced item you have open (its kind and id), and whether you typed or sent something in it in the last minute. Nothing about what you type, and nothing about items in projects that do not sync.
- **When:** while the Mac app's window shows the item. Your Mac tells the cloud within about 5 seconds of a change, and again every 15 seconds while something is open. Closing the item, hiding the window or quitting stops it within about 10 seconds; a Mac that vanishes drops out after 45 seconds.
- **Always on** for the projects that sync. There is no switch. After you turn sync off for a project or sign out, teammates stop seeing you within 45 seconds.
- **Private sessions are never shared**, and neither are helper terminals: only items your Mac has synced are announced.
- **In memory only on the service.** Presence is never written to its database and has no history; a restart of the service forgets it until the next report.
- **The iPhone takes part too.** While the app is in the foreground with a commission or an errand open, it tells the cloud what it shows every 5 seconds, and it says "active" for a minute after you type or send. Leaving the page, backgrounding the app or signing out clears it. Each face carries a laptop or an iPhone glyph, and the wording says where someone is: "alice is watching on a phone", "alice is active now on a Mac", or "You, on your phone" / "You, on another Mac" for yourself. A login may have at most 8 phones looking at one repo at once; a ninth presence report gets `429` with `too_many_devices`.

## What the iPhone can send

The phone acts only by sending commands, and the Mac that owns the item carries each one out. Anyone with push access to the repo may send these, as with approve. The one exception is **Skip** (`work.piece.skip`), which only the commission's owner may send, as on the Mac.

**The phone's rule.** On the iPhone you can create, change and delete commissions and errands, plus their bugs and to-dos. Everything else is read-only. The phone has no settings, Rubrics or Skills pages for a Mac, and no command changes a Mac's settings, sandbox, tools or permission lists.

- Commissions: `work.pause`, `work.resume`, `work.cancel`, `work.close`, `work.cap` (the budget), and `work.autonomy` (how involved you want to be, level 1 to 9, optionally with `dials` to fine-tune the eight dials; see [the dials](api.md#the-cloud-service-api)). Level 0 with dials keeps the commission's level. Each dial is 1 to 5, or 0 for the preset's value.
- Pieces of a commission: `work.piece.route` takes `piece`, `model` and an optional `effort`, and moves the piece to that model. `work.piece.retry` takes `piece` and runs a failed or blocked piece again. `work.piece.skip` takes `piece` and drops it for good; the phone sends it only after you confirm. The confirmation names the unfinished pieces that depend on the skipped one, and they go ahead without it.
- Restart: `work.restart` takes `role` (`manager` for the planner, or `worker` for a builder) and, for a builder, `piece`. The session is relaunched fresh from the plan and the ledger, and the work resumes.
- New work: `work.create` (sent to one of your Macs) takes `kind` (`commission` or `errand`) and `objective`, and `title` optionally. An errand also takes the Quick errand choices: `tool`, `model`, `effort`, `branch`, `new_branch` and `mode` (`chat` or `terminal`). An empty value takes the Mac's default. A commission takes none of the errand choices.
- Compare: `work.compare` (sent to one of your Macs) starts the same errand twice, once with Claude and once with Grok, each on a new branch and each in **chat**, so the phone can follow both. It takes `objective`, and optionally `title`, `branch`, `claude_model`, `claude_effort`, `grok_model` and `grok_effort`. Each tool takes its own model and effort; an empty one takes the default. A model that belongs to the other tool is refused, and nothing starts. If Claude starts and Grok does not, the reply names the Claude errand that did start.
- Forget: `session.forget` (History's Forget) takes no args and deletes a closed errand's record on the Mac, so it disappears from every device that shows the repo. It is refused while the errand is still open.
- Commission pull requests: `work.pr.ready`, `work.pr.merge`, `work.pr.merge_cancel` and `work.pr.retry` take no args. `work.mend` takes `fix` (`both`, `ci` or `comments`; empty means `both`), `note` and `model` (the Mend model; empty takes the default), and starts a Mend run on the commission's pull request.
- Bugs on a commission: `bug.file` takes `description` (at most 20000 characters; there is no title). `bug.start` takes `bug_id` and an optional `as`: `errand` or `commission`, and empty means triage's suggestion, else an errand. `bug.reopen` and `bug.deployed` take `bug_id`.
- Errands: `chat.interrupt` (Stop) and `session.close` (Close) take their usual args. `session.ship` takes `commit`, `message`, `push`, `open_pr`, `title`, `body` and `draft` (see [the ship arguments](api.md#the-cloud-service-api)); at least one of `commit`, `push` or `open_pr` must be true. `session.ship_text` (Draft with AI; the reply is in your personal space), `session.merge` (merge the errand's pull request) and `session.reopen` (reopen a closed errand) take no args.
- To-dos: `todo.create`, `todo.update` and `todo.run` (as an errand, or as a commission). Saving new notes on a to-do clears its stored prompt, so the next run uses the new notes. The title is kept.
- Mend a PR from New: `mend.start` takes `pr` (a number above 0), `fix`, `note` and `model`, and names no repo: the command's repo is used.
- Analytics: `analytics.report` takes `view`, `period`, `page` and `explore` (see the table in [api.md](api.md#the-cloud-service-api)) and asks one of your own Macs for one Analytics answer. Views are `overview`, `delivery`, `quality`, `business`, `explore`, `schema` and `questions`. Its reply is in your personal space and only you can read it. A Mac answers only the sender's own machines.
- Asking your Mac for its choices: `machine.options` takes an optional `repo` (`owner/repo`). Its reply comes back in your personal space, and only you can read it. It holds the Mac's tools, models and efforts, and with `repo` the repo's branches, and the autonomy policy: the presets and the dial wording, the same list the Mac's own How involved uses. A Mac answers only your own machines.

The phone reads a repo's open pull requests itself, from GitHub, for Mend a PR (see [The GitHub pull requests on the phone](#the-github-pull-requests-on-the-phone)).

**How involved on the phone.** A commission's page shows its real dials in the Mac's wording, and changing one sends only the dials you touched, so the others keep their values. The labels and positions come from the Mac's list, and only the tunable dials are offered. The control is **read-only** when the Mac has not sent the dials or the wording (for example, an older Mac), or when no one of your Macs has answered for the list; it then shows the preset name and sends nothing. Teammates' Macs cannot be asked for the list, so only your own Macs supply it.

### The GitHub pull requests on the phone

Mend a PR lists open pull requests with their checks and labels. The phone reads them straight from GitHub's GraphQL API with the sign-in token it already holds, not through the cloud. A private repo is read once the Guild GitHub App is installed on it, as for sync; otherwise start Mend a PR on the Mac instead. A failed read says why in plain words.

### Analytics is only for you

Analytics on the phone is for the person who asked. The answer comes back in your personal space, so no teammate can read it, and it is never written to the repo. The phone keeps the last figures per question with their age, so they still show when the Mac is offline.

The phone's settings that configure a Mac (projects, tools, read-only permission lists, Doctor, keys) are read-only on the phone. No command changes a Mac's sandbox, tools or permission lists.

## Notifications

When notifications are on, the phone gets a notification when:

- a plan waits for your approval ("Plan ready for your approval");
- a question is asked of you ("Needs your decision");
- an errand waits for permission ("Needs your approval");
- work is delivered, once per commission ("Delivered").

A notification carries only the item's title and these plain words. Plan text, code, file names and tool input never go through Apple's servers. Tapping one opens that commission or errand. There is no banner for the item the app is already showing.

Your own items always notify. Teammates' items notify only when **Notify me about teammates' work** is on in the phone's Settings. It is **off by default**, as on the Mac.

A phone's registration lasts 30 days after it last opened the app: the app registers again on every launch and every move to the foreground. A teammate whose repo access was revoked can keep getting titles for up to 30 days, unless they sign out.

## Usage statistics

While your Mac is signed in to the Guild cloud, it sends a short usage report **every 5 minutes**, so the Guild project can see how many people use Guild, which versions they run and roughly what it costs. Signing in is the opt-in: there is no separate switch. **Signing out stops it.** It is sent whether or not any project syncs. Macs that were already signed in before this was added start sending once they update to a version that has it.

**What a report holds, and nothing else** (`PUT /v1/telemetry`; the service refuses a report with any other field):

| Field | What it is |
| --- | --- |
| `machine_id` | The random id this Mac already uses with the cloud (made by Guild, not taken from the hardware) |
| `app_version` | The Guild version, such as `3.12.0` |
| `os_version` | The macOS version, such as `15.2` |
| `arch` | The kind of chip: `arm64` (Apple silicon) or `x86_64` (Intel) |
| `audience` | Whether Guild is set up for an engineer (`engineer`) or a domain expert (`domain_expert`) |
| `agents` | The names of the agent tools switched on, such as `claude` or `grok` |
| `projects` | How many projects are imported into Guild |
| `synced_projects` | How many of them sync with the cloud |
| `open_commissions` | How many commissions are open |
| `open_sessions` | How many sessions are open, errands included |
| `month` | The month the costs cover, as `YYYY-MM` |
| `cost_micros` | The estimated spend so far this month, in millionths of a dollar |
| `cost_by_tool` | The same estimate for each agent tool |

**You can see exactly what your Mac would send:** the Mac app shows the report under Settings > Cloud sync and in the setup wizard, and engineers can read it from the daemon at `GET /v1/cloud/telemetry`.

The service adds the GitHub account the report came from (login and numeric id, from the sign-in), when it arrived, and the days each machine reported on. It keeps only each machine's latest report and that list of days.

**Never sent:** project or repo names, file paths, file names, prompts, chat, code, commission or session titles, tokens, secrets and Keychain values. A report holds counts, names of agent tools, version numbers and cost estimates only.

**Who can read it:** only GitHub accounts with **admin** access to the `nickreck/guild` repo. Everyone else, signed in or not, is refused and sees none of it. Admins see the totals and one row per account: its GitHub login, how many machines it has, the version and time of its latest report, its projects and this month's estimated spend.

## Cost history

While your Mac is signed in to the Guild cloud, it also sends **the cost history of its commissions**: one record per finished piece and one per commission, with numbers, ids and fixed words only. The Guild cloud pools the records of every signed-in account and fits on them the model that estimates what a commission will cost and how long it will take. Every signed-in Mac then estimates with that model. Signing in is the opt-in, as for the usage report. **Signing out stops it.** It is sent whether or not any project syncs.

**When.** With the usage report, every 5 minutes, and only the records that changed since the cloud last took them. After the daemon starts, every record is sent once more, at most 100 pieces and 100 commissions per request. That is also how the history you already have is sent the first time you sign in. Signing in with another account or using another cloud sends every record again too. A record a newer cloud refuses is sent again only once it changes.

**Pieces** (`PUT /v1/estimates/records`, `pieces`; a piece that is merged, failed or skipped):

| Field | What it is |
| --- | --- |
| `work_id`, `piece_id` | The commission's and the piece's ids |
| `status` | How it ended: `merged`, `failed` or `skipped` |
| `kind` | The kind of piece, such as `backend`, `ui` or `docs` |
| `grade`, `computed_grade`, `floor_grade`, `grade_mean` | Its final grade (1 to 5), the grade the scores gave, the lowest grade its facts allowed, and the mean of its scores (0 when unknown) |
| `tier`, `risk`, `context` | The routing tier it got, and the grade's risk and context words |
| `categories` | The score (1 to 5) of each category of the grade, by category id |
| `true_facts` | The ids of the grade's facts that were true |
| `yes`, `blast`, `specificity` | How many facts the planner answered yes, the blast radius score, and how pinned down the piece was (0 to 1) |
| `scope_entries`, `acceptance`, `depends_on` | How many scope entries, acceptance criteria and dependencies it had |
| `builder`, `builder_effort`, `reviewer`, `reviewer_effort` | The models its builder and reviewer ran on, and their effort |
| `builder_ratio`, `reviewer_ratio` | What those models cost against the estimate's reference model |
| `est_low_micros`, `est_high_micros` | The cost range Guild estimated for it before it ran |
| `builder_micros`, `reviewer_micros` | What its builders and reviewers cost, in millionths of a dollar |
| `duration_sec` | Seconds from its first start to its merge (0 when it was not merged) |
| `build_sec`, `review_sec` | The part of `duration_sec` before its builder first reported done, and the rest (review rounds, merge, CI and any waiting); 0 when unknown |
| `diff_additions`, `diff_deletions`, `diff_files` | The lines added and removed and files changed by the commits of its builder sessions (0 when none was recorded) |
| `first_grade`, `first_grade_mean` | How the first plan that held the piece graded it, before any regrade, revised plan or override (0 when unknown) |
| `attempts`, `rejections`, `review_rounds`, `merge_attempts`, `consults`, `failures` | How many builder attempts, review rejections, review rounds, merge attempts, questions to the planner and failures it took |
| `builder_usage`, `reviewer_usage` | What its builder and reviewer sessions used: `input`, `output`, `cache_read` and `cache_write` tokens, `requests`, `turns`, `tool_calls`, `tool_errors`, `lines_added`, `lines_removed` and `compactions` |
| `finished_at` | When it finished |

**Commissions** (`commissions`):

| Field | What it is |
| --- | --- |
| `work_id` | The commission's id |
| `phase`, `finished` | Its phase, and whether it is done (merged or not) |
| `pieces`, `guess_pieces`, `repos` | How many pieces its plan has, how many were guessed before planning, and how many repos it touches |
| `planner`, `planner_ratio` | The planner's model, and what it costs against the reference model |
| `plan_grade`, `autonomy` | The plan's grade and the autonomy level it ran at |
| `discovery_dial`, `plan_detail_dial`, `dial_arm` | How strict Discovery and Plan detail were (1 to 5, 0 when unknown), and the arm of the [dial experiment](work.md#dial-experiment) it was in: `max`, `preset`, `owner`, or empty |
| `plan_micros`, `master_micros`, `total_micros` | What planning cost, what the planner cost after that, and what the whole commission cost |
| `plan_sec`, `build_sec` | Seconds from its creation to the end of planning, and from the plan's approval to its last piece merged (0 while building) |
| `forecast_p50_micros`, `forecast_low_micros`, `forecast_high_micros`, `forecast_p50_sec`, `forecast_p85_sec`, `forecast_basis` | The cost and time estimate the plan was approved with, and what it was based on |
| `planning_p50_micros`, `planning_low_micros`, `planning_high_micros`, `planning_p50_sec`, `planning_p85_sec` | The estimate of planning made when it started |
| `review_rounds`, `consults`, `owner_questions`, `tweak_rounds` | How many review rounds, questions to the planner, questions to you and tweak rounds it had |
| `additions`, `deletions`, `changed_files` | The size of its pull request |
| `created_at`, `finished_at` | When it was created and when it finished |

Each request also carries the Mac's `machine_id`, as the usage report does.

**Never sent:** titles, objectives, plans, names of people, projects or repos, file paths, file names, prompts, chat, code, review text, tokens, secrets and Keychain values. Errands are not recorded.

**What the cloud does with it.** It keeps each record by its ids, replacing it when it is sent again, and fits the shared estimate on the newest of them. A Mac fetches that estimate after sending, keeps the last one it got, and uses it until it gets a newer one, also after a restart. Before it has one, or when the cloud has too few records, it uses the starting point that ships with Guild. Nothing is fitted on the Mac.

**Kept.** Records already sent stay in the cloud after you sign out; signing out only stops new ones.

**You can see exactly what your Mac would send:** Settings > Cloud sync and the setup wizard show how many records it would send and where its estimates come from, and engineers can read an example of each record from the daemon at `GET /v1/cloud/telemetry` (`estimates`).

## Security model

- **Write access means control.** A teammate with write access to a synced repo **can chat with your sessions in that repo, and can Allow or Deny their permission prompts on your Mac.** Anyone you give write access to on GitHub can do this. To keep a session to yourself, mark it private before it runs.
- **Only the owning Mac changes an item.** Commands run on the Mac that owns the item, and only for repos that Mac syncs. A command runs at most once. Skipping a piece is the one command only the commission's owner may send, as on the Mac; a teammate's Skip is refused.
- **Shared code waits for your approval.** A shared Python rubric, and a shared skill that connects to anything (an MCP server, extra allowed commands, or its own environment settings), is not used until you approve that exact version. Each change gets a new fingerprint and needs approval again. Approve or withdraw approval in Settings > Cloud sync.
- **Shared skills can't read your environment.** A shared skill that uses `env:` references is marked invalid and never runs.
- **Shared skill secrets are separate.** A shared skill's secrets are stored in their own Keychain namespace for that repo, under the name "Guild skill shared owner/repo id". They never reuse the secrets of a skill of yours with the same id.
- **Your local values win.** A value you set on your Mac overrides the shared one of the same name.
- **The service can read what it stores.** Data on the service's disk is encrypted at rest, but there is no end-to-end encryption: the service itself reads the records it keeps so it can serve them.

## How the service checks every request

- **Who you are (authentication).** Every `/v1` request carries your GitHub user token as `Authorization: Bearer <token>`. The service asks GitHub who the token belongs to (`GET /user`) and answers `401` if GitHub does not accept it. The answer is reused for 5 minutes, kept under a hash of the token, never the token. If GitHub cannot be reached and there is no fresh answer, the request fails (`503`): the service never lets a request through on a guess.
- **What you may do (authorization).** A route on a repo (`/v1/repos/{owner}/{repo}/...`) asks GitHub what your token may do in that repo: **read** (pull) to read records, commands and the feed; **write** (push) to put records, send a command or answer one. No access is `403`. The answer is what you may do in that repo on GitHub, and it is reused for 5 minutes, so a removed collaborator loses access within about 5 minutes (a live feed re-checks on every ping). Machines belong to the numeric GitHub account that bound them, so only that account can open a feed for a machine or send results for it.
- **Checked for every route.** The service checks sign-in and repo access before any route runs. The routes Guild calls, and the refusals they must give, are a public contract with tests a cloud service must pass: a missing or unknown token is refused, an account with no access to the repo is refused, and an account with read access cannot write. Responses are `Cache-Control: no-store`.
- **What the service never sees:** GitHub passwords. It does see your token while it checks it, so it must be trusted like any service you sign in to. The token is read-only and reaches only the repos the Guild GitHub App is installed on; it cannot read or write code.
- **Not covered by this guard:** rate limiting of callers.

## Shared rubrics and skills

You share a rubric, skill or memory rule from your Mac (through the share action, which calls `POST /v1/cloud/share`). A teammate's copy appears in the repo's settings on their Mac, marked with its state:

- **ready**: used as it is;
- **needs approval**: a Python rubric or a code-running skill, unused until its owner approves it;
- **needs secret**: a skill that needs a secret you have not set on your Mac;
- **local wins**: your own item of the same name is used instead;
- **invalid**: a shared skill that tries to read your environment.

Skill secrets are never shared. Each person sets their own secret values for a shared skill, and they are stored under that repo's namespace.

## Known limits

- An agent's "ask the user" question (AskUserQuestion) is answered only on the Mac that runs it. The phone and teammates see that it is waiting, but cannot answer it.
- A repo syncs only once the Guild GitHub App is installed on it, whether public or private.
- "Forget shared secrets" when sync is turned off is not available yet. Shared secrets stay in the Keychain until you remove them.
