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

1. Deploy the service once (see [Running the service on AWS](#running-the-service-on-aws)). The deploy's job summary shows its address and says whether Guild already ships it. The address is `https://<id>.cloudfront.net`, or, once you have set up [a domain of your own](#a-domain-of-your-own), that domain, such as `https://api.guild.com`.
2. **The address ships with Guild.** Guild and the iPhone app already know the service's address, so nobody enters one. Guild's code holds it in two places, the daemon's settings defaults and the app code the Mac and iPhone apps share, and a test keeps the two equal. Until the iPhone app reads the shared one, it also takes the address from the `GuildCloudURL` key in its Info.plist. If you deploy your own service, set all three to its address in one commit.
3. On your Mac, open **Settings > Cloud sync**, choose **Sign in with GitHub** (Guild shows a short code and opens GitHub, where you enter it; it asks GitHub for no more than it needs, see [The GitHub OAuth app](#the-github-oauth-app)), and switch on each project you want to sync. Once signed in, your Mac also sends a few [usage statistics](#usage-statistics).
4. On your iPhone, sign in with GitHub.

To use another cloud, such as one you run yourself, enter its address under **Settings > Cloud sync > Use a different cloud** on the Mac. On the iPhone, a build with no shipped address asks for it on the sign-in screen.

These settings live in the settings document (see [Settings](settings.md)):

| Key | Default | Meaning |
| --- | --- | --- |
| `cloud_url` | empty | Another cloud to use instead of the one shipped with Guild. Empty means the shipped one. Nothing connects before you sign in, and no project syncs before you switch it on |
| `cloud_github_client_id` | `Ov23liOfjQH7D9QrL8J9` | The client id of Guild's GitHub OAuth app. Public, not a secret. Empty uses the default |
| `cloud_repos` | empty | The names of the local projects that sync. Sync is off for every other project |

Your GitHub sign-in is kept in the macOS Keychain under the item "Guild cloud". It is never written to the settings document.

## The GitHub OAuth app

Guild signs in through a GitHub OAuth app the project owner registered. It is already registered; you do not need to create one. It must have **Enable Device Flow** switched on in its GitHub settings.

- It asks GitHub for **no scopes**. The token can tell the service who you are, and nothing more: it cannot read or write code.
- It signs in with GitHub's device flow, so no client secret is needed on your Mac or phone.
- The token does not expire. To revoke it, remove "Guild" under GitHub > Settings > Applications > Authorized OAuth Apps.
- **Only public repos can sync.** A token with no scopes cannot see a private repo, so a private repo is refused (`403`). Syncing private repos needs a different sign-in; see [Known limits](#known-limits).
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
- analytics, usage, terminals, shell history and meetings. A phone's Analytics answer goes only to your personal space. The only exception is the few counts listed in [Usage statistics](#usage-statistics), which a signed-in Mac sends whether or not any project syncs;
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

Mend a PR lists open pull requests with their checks and labels. The phone reads them straight from GitHub's GraphQL API with the sign-in token it already holds, not through the cloud. Only **public** repos are read, for the same reason as sync: the token has no scopes. For a private repo, start Mend a PR on the Mac instead. A failed read says why in plain words.

### Analytics is only for you

Analytics on the phone is for the person who asked. The answer comes back in your personal space, so no teammate can read it, and it is never written to the repo. The phone keeps the last figures per question with their age, so they still show when the Mac is offline.

The phone's settings that configure a Mac (projects, tools, read-only permission lists, Doctor, keys) are read-only on the phone. No command changes a Mac's sandbox, tools or permission lists.

## Notifications

With push on, the phone gets a notification when:

- a plan waits for your approval ("Plan ready for your approval");
- a question is asked of you ("Needs your decision");
- an errand waits for permission ("Needs your approval");
- work is delivered, once per commission ("Delivered").

A notification carries only the item's title and these plain words. Plan text, code, file names and tool input never go through Apple's servers. Tapping one opens that commission or errand. There is no banner for the item the app is already showing.

Your own items always notify. Teammates' items notify only when **Notify me about teammates' work** is on in the phone's Settings. It is **off by default**, as on the Mac.

A phone's registration lasts 30 days after it last opened the app: the app registers again on every launch and every move to the foreground. A teammate whose repo access was revoked can keep getting titles for up to 30 days, unless they sign out.

**Turning push on.** Until these steps are done, push is off, and nothing else changes.

1. Create an APNs key for the bundle id `dev.guild.mobile` in the Apple developer account. Keep its `.p8` file.
2. Set three GitHub repo secrets: `GUILD_CLOUD_APNS_KEY` (the `.p8` file's contents), `GUILD_CLOUD_APNS_KEY_ID` (the key id) and `GUILD_CLOUD_APNS_TEAM_ID` (the team id).
3. Make sure the deploy identity has `ssm:PutParameter` on `/guild-cloud/apns/*`; the deploy needs it once the secrets are set. Also grant `ssm:DeleteParameters` on the same path: the deploy uses it only to clear a parameter whose secret was removed. If it is denied, the deploy warns and leaves the parameter in place.
4. Redeploy (run the cloud deploy workflow, or merge a change to the service). The deploy stores the three values as SecureStrings under `/guild-cloud/apns/`. The host writes the key to `/etc/guild-cloud/apns.p8` (mode 600, owned by the service user) and the ids to its environment file.

With no secrets set, push is off, and the deploy makes no AWS calls for push. The service then sends nothing, and everything else works.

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

The Mac counts "this month" in its own time zone, while the dashboard adds up the current UTC month, so a few hours of spend around the turn of a month may show in the month before or after.

The service adds the GitHub account the report came from (login and numeric id, from the sign-in), when it arrived, and the days each machine reported on. It keeps only each machine's latest report and that list of days.

**Never sent:** project or repo names, file paths, file names, prompts, chat, code, commission or session titles, tokens, secrets and Keychain values. A report holds counts, names of agent tools, version numbers and cost estimates only.

**Who can read it:** only GitHub accounts with **admin** access to the `nickreck/guild` repo (the service's `--admin-repo`), through `GET /v1/admin/summary` and `GET /v1/admin/users`. Everyone else, signed in or not, is refused and sees none of it. Admins see the totals and one row per account: its GitHub login, how many machines it has, the version and time of its latest report, its projects and this month's estimated spend. They read it on [the admin dashboard](#the-admin-dashboard).

## The admin dashboard

The service has a web page for the [usage statistics](#usage-statistics) at **`<cloud address>/admin`**, such as `https://<id>.cloudfront.net/admin`. Only admins of the admin repo (`nickreck/guild`) see any numbers on it.

**Signing in.** Choose **Sign in with GitHub**. The page shows a short code and a link to GitHub, where you enter it, just as on the Mac. The page asks the service to start and check the sign-in (`POST /admin/signin` and `POST /admin/signin/poll`), because a browser cannot talk to GitHub's sign-in directly. If the code expires or the sign-in is refused on GitHub, the page says so and offers **Start again**. It uses Guild's own GitHub OAuth app, with no scopes. The token GitHub gives back is kept in the browser tab only (`sessionStorage`): closing the tab or choosing **Sign out** forgets it. Like the Mac's token, it stays valid on GitHub until you remove "Guild" under GitHub > Settings > Applications.

**What it shows.** It refreshes every 30 seconds while the tab is visible. Each figure says which period it covers, because they differ. Times and dates are shown in UTC, and say so ("Updated Dec 23, 14:05 UTC"); amounts are in US dollars.

| Figure | Covers |
| --- | --- |
| Live now | Accounts (and machines) that reported in the last 10 minutes |
| Users (ever), Machines (ever) | Every account and machine that ever reported |
| Active 7 days, Active 30 days | Accounts that reported on one of the last 7 or 30 UTC days, today included |
| Projects | Imported projects, and how many of them sync, on the machines seen in the last 30 days |
| Spend this month | The estimated spend reported for the current UTC month, in all and per agent |
| App versions (chart) | Machines per Guild version, seen in the last 30 days; with more than 10 versions, all but the 9 largest are grouped as "Other". A long version name is shortened; pointing at its bar shows it in full |
| Daily active users (chart) | Accounts that reported on each of the last 30 UTC days; "Show as a table" lists the numbers |
| Agents, Audience | Machines with each agent switched on, and set up for engineers or domain experts, seen in the last 30 days |
| Users | One row per account, most recently seen first (at most 500): GitHub login, machines, latest version, last seen, projects and this month's spend |

The page follows the browser's light or dark appearance.

**When you are not an admin.** After sign-in the page asks for the statistics. An account without admin access to the admin repo sees the service's refusal ("you need admin access to nickreck/guild on GitHub") and no numbers, and can sign out to try another account. A sign-in GitHub no longer accepts goes back to the sign-in screen. When GitHub or the service cannot be reached, the page says so, offers **Try again**, and keeps trying every 30 seconds.

**How the page is built.** The service renders the dashboard and the sign-in steps as HTML on its side, and the page swaps them in with [htmx](https://htmx.org) (`GET /admin/dashboard`, `POST /admin/signin`, `POST /admin/signin/poll`). The page's own script is small: it keeps the token, sends it with the dashboard request only, and shows the sign-in, the dashboard or a notice. htmx 2.0.11 is copied into the service unchanged (its minified build from the npm package) and served from `/admin/htmx.min.js`, so the page loads nothing from another site; a test checks the copy against its pinned SHA-256.

**How the page is protected.** The page is four files built into the service: the page, its script, its style sheet and htmx, with no outside fonts, scripts or images. The service sends them, and every piece of the dashboard it renders, with a content security policy that lets the page load only those files and call only the service, forbids inline script and style and framing, and sends no referrer. htmx is set up so that it never evaluates code from the page and keeps no copy of the dashboard in the browser's storage. Every value from the reports is escaped as text when the service renders it, and the GitHub link is only a link when it is an `https` address. The three dashboard routes answer only requests that carry the `HX-Request: true` header htmx sends: a browser must ask the service before it sends that header from another site, so no other site can post a form to them. When the sign-in finishes, the token comes back only in the `HX-Trigger` response header the page reads, never in the page itself. Tests fail if the script uses a call that writes markup, or if the page or its templates hold inline code.

## Security model

- **Write access means control.** A teammate with write access to a synced repo **can chat with your sessions in that repo, and can Allow or Deny their permission prompts on your Mac.** Anyone you give write access to on GitHub can do this. To keep a session to yourself, mark it private before it runs.
- **Only the owning Mac changes an item.** Commands run on the Mac that owns the item, and only for repos that Mac syncs. A command runs at most once. Skipping a piece is the one command only the commission's owner may send, as on the Mac; a teammate's Skip is refused.
- **Shared code waits for your approval.** A shared Python rubric, and a shared skill that connects to anything (an MCP server, extra allowed commands, or its own environment settings), is not used until you approve that exact version. Each change gets a new fingerprint and needs approval again. Approve or withdraw approval in Settings > Cloud sync.
- **Shared skills can't read your environment.** A shared skill that uses `env:` references is marked invalid and never runs.
- **Shared skill secrets are separate.** A shared skill's secrets are stored in their own Keychain namespace for that repo, under the name "Guild skill shared owner/repo id". They never reuse the secrets of a skill of yours with the same id.
- **Your local values win.** A value you set on your Mac overrides the shared one of the same name.
- **The service can read what it stores.** Data on the service's disk is encrypted at rest, but there is no end-to-end encryption: the service itself reads the records it keeps so it can serve them.

## How the service checks every request

- **Who you are (authentication).** Every request except the public routes (see below) carries your GitHub user token as `Authorization: Bearer <token>`. The service asks GitHub who the token belongs to (`GET /user`) and answers `401` if GitHub does not accept it. The answer is reused for 5 minutes, kept under a hash of the token, never the token. If GitHub cannot be reached and there is no fresh answer, the request fails (`503`): the service never lets a request through on a guess.
- **What you may do (authorization).** A route on a repo (`/v1/repos/{owner}/{repo}/...`) asks GitHub what your token may do in that repo: **read** (pull) to read records, commands and the feed; **write** (push) to put records, send a command or answer one. No access is `403`. The answer is what you may do in that repo on GitHub, and it is reused for 5 minutes, so a removed collaborator loses access within about 5 minutes (a live feed re-checks on every ping). The admin routes (`/v1/admin/summary`, `/v1/admin/users` and the dashboard's `GET /admin/dashboard`, the [usage statistics](#usage-statistics)) ask GitHub whether your token has **admin** access to the admin repo (`nickreck/guild` unless the service is started with another `--admin-repo`); write access is not enough, and anything less is `403` with code `admin`. Machines belong to the numeric GitHub account that bound them, so only that account can open a feed for a machine or send results for it.
- **Where it is enforced.** In one place, a guard in front of every handler (`route` in `internal/cloud/server.go`). A route must declare who may call it (public, any signed-in account, repo read, repo write, or admin); one that declares nothing stops the service from starting, and handlers never check sign-in themselves. The only public routes are `GET /healthz`, the two admin sign-in relays, `POST /admin/signin` and `POST /admin/signin/poll`, and the [admin dashboard](#the-admin-dashboard)'s four files (`GET /admin`, `/admin/app.js`, `/admin/app.css` and `/admin/htmx.min.js`), which hold no data. The relays pass GitHub's device flow through for a browser (which cannot call GitHub's OAuth endpoints itself), always with the service's own OAuth app; they answer only requests with `HX-Request: true`, store nothing and log no code or token, and the token they hand back is the browser's own, which still has to pass the admin check. Tests walk every declared route and check that each refuses a missing, unknown and revoked token, that repo routes refuse an account with no access, and read-only accounts on write routes, and that admin routes refuse an account with write but not admin access. Responses are `Cache-Control: no-store`.
- **What the service never sees:** GitHub passwords. It does see your token while it checks it, so it must be trusted like any service you sign in to. The token has no scopes, so it can only identify you.
- **Not covered by this guard:** the service does not rate-limit callers itself, and CloudFront has no firewall rules in front of it. The service host accepts traffic only from CloudFront's VPC origin, so it cannot be reached directly.

## Shared rubrics and skills

You share a rubric, skill or memory rule from your Mac (through the share action, which calls `POST /v1/cloud/share`). A teammate's copy appears in the repo's settings on their Mac, marked with its state:

- **ready**: used as it is;
- **needs approval**: a Python rubric or a code-running skill, unused until its owner approves it;
- **needs secret**: a skill that needs a secret you have not set on your Mac;
- **local wins**: your own item of the same name is used instead;
- **invalid**: a shared skill that tries to read your environment.

Skill secrets are never shared. Each person sets their own secret values for a shared skill, and they are stored under that repo's namespace.

## Running the service on AWS

This part is for whoever deploys the service.

- The deploy is `.github/workflows/cloud-deploy.yml`, in region **us-east-2**. It runs on every merge to `master` that changes the service, and can be started by hand from the Actions tab.
- **On a pull request** that changes the service, the same workflow checks `tofu fmt` and `tofu validate`, runs `tofu plan` and posts the plan as a comment on the pull request (updated on every push). A plan changes nothing in AWS and takes no lock. Until the first deploy has created the state bucket, the plan lists everything that deploy will create. Pull requests from forks get no plan. The comment hides the AWS account id and the alert email, because the repository is public. **On merge to `master`** the workflow applies the configuration and installs the release.
- **Repo secrets:** `AWS_ACCESS_KEY` and `AWS_ACCESS_KEY_SECRET`, and `CLOUDFLARE_API_TOKEN` (required when `GUILD_CLOUD_DOMAIN` is set: an API token with Zone > DNS > Edit on the domain's zone only).
- **Role for pull request plans:** if you use `AWS_ROLE_ARN`, its trust policy must also allow the repository's pull request tokens (subject `repo:<owner>/<repo>:pull_request`), and the role needs read access to the infrastructure and the state bucket for plans.
- **Repo variables:** `GUILD_CLOUD_ALERT_EMAIL` (required; the address the budget alarm writes to), `AWS_ROLE_ARN` (optional; if set, the deploy uses GitHub's OIDC token to assume that role instead of the keys), `GUILD_CLOUD_DOMAIN` (optional; a host name of your own for the service, such as `api.guild.com` for this deployment, see [A domain of your own](#a-domain-of-your-own)) and `GUILD_CLOUD_CLOUDFLARE_ZONE_ID` (optional, used only with `GUILD_CLOUD_DOMAIN`: the zone id of the domain's Cloudflare zone, from the Overview page of that zone in the Cloudflare dashboard; it is not secret. When it is empty, the deploy looks the zone up from the domain with the Cloudflare token).
- **The infrastructure** is the [OpenTofu](https://opentofu.org) configuration in `deploy/cloud/aws` (`*.tf`). The deploy applies it with `tofu apply`. Its state is kept in a private, versioned S3 bucket named `guild-cloud-tfstate-<account>-<region>`, which the first deploy creates. It contains:
  - CloudFront in front of a VPC origin, at `https://<id>.cloudfront.net` and, if `GUILD_CLOUD_DOMAIN` is set, also at that domain;
  - with `GUILD_CLOUD_DOMAIN` set, an ACM certificate for the domain in us-east-1 (where CloudFront takes certificates from), and two DNS records in Cloudflare, DNS only (not proxied): the ACM validation CNAME and the domain's CNAME to CloudFront. OpenTofu manages those two records and nothing else in the zone, and changes no zone setting. The deploy waits up to 30 minutes for ACM to issue the certificate, then puts the domain on CloudFront;
  - a private t4g.micro instance running `guild-cloud`, installed from a release staged in S3;
  - a t4g.micro NAT instance (a nano has too little memory to install its firewall), so the private instance can reach GitHub, Systems Manager and S3;
  - an encrypted 8 GB gp3 data disk with daily snapshots kept 7 days;
  - a private S3 bucket for releases (old releases expire after 30 days);
  - a monthly **$25 budget** alarm, which emails at 80% of actual spend and at 100% of forecast spend. It covers the **whole AWS account**, not only Guild.
- **Cost:** about $18–20 a month: the two micros about $6 each, the public IPv4 addresses about $3.65, the disks and snapshots about $2, and CloudFront free at this traffic. The domain's certificate is free.
- **The first deploy is one apply.** CloudFront's VPC origin gets its own security group when it is created, and the same apply then lets that group reach the service. Watch the first run until the job summary shows the URL and the health check passes.
- **Looking at a change by hand:** with AWS credentials, `tofu -chdir=deploy/cloud/aws init -backend-config=bucket=<state bucket> -backend-config=region=us-east-2`, then `TF_VAR_alert_email=<address> tofu -chdir=deploy/cloud/aws plan`. With `GUILD_CLOUD_DOMAIN` set, the plan also needs `TF_VAR_domain=<domain>`, `TF_VAR_cloudflare_zone_id=<zone id>` and `CLOUDFLARE_API_TOKEN=<token>` (the token as above); without them it plans to remove the domain's certificate and records. Needs OpenTofu 1.10 or later.
- **Rollback:** run the workflow by hand and set `ref` to an older commit. The same deploy installs that commit.
- **Where the data lives:** the database is on the encrypted data disk at `/var/lib/guild-cloud`. The disk is snapshotted daily, and its snapshots remain if the infrastructure is destroyed. `tofu destroy` refuses to delete the disk (`prevent_destroy`) until that line is removed on purpose, and then keeps a final snapshot.
- **Address:** the URL is in the workflow's job summary, with what to set to ship it (see [Setup](#setup)).

### A domain of your own

CloudFront's name, `https://<id>.cloudfront.net`, changes if the distribution is ever replaced, and every Mac and phone would lose the service. A domain you own, such as `api.guild.com`, does not. To move the service to new infrastructure, keep the same domain, so the Macs and phones keep their address. The domain's records are managed by OpenTofu, so a move is a change to the configuration, not an edit in the Cloudflare dashboard. The one domain serves the whole service, the API and the [admin dashboard](#the-admin-dashboard).

1. Set the repo variable `GUILD_CLOUD_DOMAIN` to the host name (for this deployment, `api.guild.com`): lower case, no `https://`, no path and no trailing dot. The domain's DNS must be in Cloudflare.
2. Set the repo secret `CLOUDFLARE_API_TOKEN` to an API token with Zone > DNS > Edit on the domain's zone only. It is required when `GUILD_CLOUD_DOMAIN` is set: without it, the deploy stops before it touches AWS. The deploy finds the zone with the token, asking Cloudflare for the domain and then each parent name (for `api.guild.com`, then `guild.com`). If it cannot (the job says "Could not find the Cloudflare zone"), check that the token covers the zone, or set the repo variable `GUILD_CLOUD_CLOUDFLARE_ZONE_ID` to the zone id from the zone's Overview page in the Cloudflare dashboard; when it is set, no lookup is made.
3. Deploy once (merge to `master`, or run the workflow by hand). That one apply creates the two DNS records in Cloudflare, DNS only (not proxied): the **validation record**, a CNAME that proves to ACM that you own the domain, and the **host record**, `<domain>` CNAME `<id>.cloudfront.net`. It waits for ACM to issue the certificate, then puts the domain on CloudFront. Keep the validation record: ACM needs it to renew the certificate. Proxied records would break the certificate check and TLS, so the records are never proxied.
4. The job summary, under **Custom domain**, says whether `https://<domain>` answers. That check never fails the deploy: DNS can take a few minutes to spread. The deploy's own health check always uses the CloudFront address.
5. Once `https://api.guild.com/healthz` answers `ok`, ship the new address: set it in the places [Setup](#setup) names, in one pull request. The job summary then reports that Guild already ships the address.

**Records that already exist.** Either or both of the two records may already exist in Cloudflare, for example because you added them by hand before this flow. The first deploy adopts each one that exists (it is imported into state, not duplicated) and creates the one that is missing. Each record is adopted on its own. Check the plan comment on the pull request before merging: it shows what will be imported and what will be created, and nothing should be destroyed.

**Never edit these two records in the Cloudflare dashboard.** The next deploy puts them back to what OpenTofu manages. To change where the domain points, change the configuration.

**Removing `GUILD_CLOUD_DOMAIN`, or reverting this change.** The next deploy deletes the two records and the certificate, and CloudFront stops answering at the domain. The CloudFront address keeps working.

**If validation times out.** The deploy's apply waits up to 30 minutes for ACM to issue the certificate. If it fails there, fix the cause (for example, the token's permissions) and run the workflow again. ACM gives up 72 hours after the request, when the certificate shows as `VALIDATION_TIMED_OUT` (or `FAILED`) and will never be issued. Request it again with `TF_VAR_alert_email=<address> TF_VAR_domain=<domain> TF_VAR_cloudflare_zone_id=<zone id> CLOUDFLARE_API_TOKEN=<token> tofu -chdir=deploy/cloud/aws apply -replace='aws_acm_certificate.domain[0]'` (after the `init` with `-backend-config` in "Looking at a change by hand").

Macs and phones that saved the CloudFront address, or entered it by hand, keep it. It goes on working as long as that distribution exists.

**Running it locally** (for development): `go run ./cmd/guild-cloud --addr :8080 --db ./guild-cloud.db`, or build the image from `deploy/cloud/Dockerfile`. `--admin-repo owner/repo` (default `nickreck/guild`) picks the repo whose admins may read the usage statistics, and `--github-client-id` (default Guild's OAuth app) the app the admin sign-in uses. `GUILD_CLOUD_GITHUB_API` and `GUILD_CLOUD_GITHUB_URL` point the token checks and the admin sign-in at another GitHub, for tests.

## Upgrading a local test cloud

This milestone put the telemetry table ahead of the push tables in the cloud service's database migrations. A local test cloud (`--db`) made from the M1 build must be deleted and created again; migrating it in place would apply the later migrations to the wrong tables.

## Known limits

- An agent's "ask the user" question (AskUserQuestion) is answered only on the Mac that runs it. The phone and teammates see that it is waiting, but cannot answer it.
- Only public repos can sync, because the sign-in asks for no scopes. Private repos need a sign-in that can see them, which is not built yet.
- Presence ("Who's looking") is kept in the service's memory, so it is right only while the service runs as a single instance, as the AWS deploy does. Running several instances behind a load balancer would split it.
- "Forget shared secrets" when sync is turned off is not available yet. Shared secrets stay in the Keychain until you remove them.
