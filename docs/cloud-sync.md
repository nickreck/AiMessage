# Cloud sync

Cloud sync shares a project's Guild work with the people who work on the same GitHub repo. Teammates see each other's commissions, errands, chat, to-dos, project memory and shared settings, on their Macs and on their iPhones. Agents still run only on each person's own Mac. The cloud carries state and commands, and nothing else.

Sync is **off by default**. It is turned on per project, and only for repos with a github.com origin.

## What it does

- Each synced repo has one shared picture of its work. Whoever runs an item is the only one who changes it.
- Anyone else who acts on an item (answers a question, approves a plan, sends a message) sends a command. The Mac that runs the item carries it out. The first answer wins; a later answer to the same question is "already answered".
- Access follows GitHub. Read access to the repo lets you view; write access lets you send commands and change the shared settings.

## Setup

1. Deploy the service once (see [Running the service on AWS](#running-the-service-on-aws)). The deploy's job summary shows its address, `https://<id>.cloudfront.net`, and says whether Guild already ships it.
2. **The address ships with Guild.** Guild and the iPhone app already know the service's address (`DefaultCloudURL` in `internal/config/config.go` and `GuildCloudURL` in `apps/ios/GuildMobile/Info.plist`; a test keeps the two equal), so nobody enters one. If you deploy your own service, set both to its address in one commit.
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

- open commissions, with their plan, status, questions and the last 50 ledger entries;
- sessions, including errands (an errand is a session with no commission);
- chat as text. Thinking and tool steps go up as short summaries, and an attachment goes up as its name only;
- all to-dos of the repo;
- the repo's project memory (records about that project);
- shared rubrics, skills and memory rules (see [Shared rubrics and skills](#shared-rubrics-and-skills));
- the permission requests a session is waiting on: the tool name and a short summary.

**Never syncs:**

- **private sessions.** Mark a session private in Settings > Cloud sync and it is never uploaded;
- global memory (only project memory syncs);
- analytics, usage, terminals, shell history, bugs and meetings. The only exception is the few counts listed in [Usage statistics](#usage-statistics), which a signed-in Mac sends whether or not any project syncs;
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
- **The iPhone does not take part yet:** it neither shows who is looking nor says that you are.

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

**Signing in.** Choose **Sign in with GitHub**. The page shows a short code and a link to GitHub, where you enter it, just as on the Mac. The page asks the service to start and check the sign-in (`POST /v1/admin/signin` and `POST /v1/admin/signin/poll`), because a browser cannot talk to GitHub's sign-in directly. It uses Guild's own GitHub OAuth app, with no scopes. The token GitHub gives back is kept in the browser tab only (`sessionStorage`): closing the tab or choosing **Sign out** forgets it. Like the Mac's token, it stays valid on GitHub until you remove "Guild" under GitHub > Settings > Applications.

**What it shows.** It refreshes every 30 seconds while the tab is visible. Each figure says which period it covers, because they differ:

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

**How the page is protected.** The page is three files built into the service (`internal/cloud/admin`): the page, its script and its style sheet, with no outside fonts, scripts or images. The service sends them with a content security policy that lets the page load only those files and call only the service, forbids inline script and style and framing, and sends no referrer. The script puts every value it gets from the service into the page as plain text, never as markup, and a test fails if it uses a call that would.

## Security model

- **Write access means control.** A teammate with write access to a synced repo **can chat with your sessions in that repo, and can Allow or Deny their permission prompts on your Mac.** Anyone you give write access to on GitHub can do this. To keep a session to yourself, mark it private before it runs.
- **Only the owning Mac changes an item.** Commands run on the Mac that owns the item, and only for repos that Mac syncs. A command runs at most once.
- **Shared code waits for your approval.** A shared Python rubric, and a shared skill that connects to anything (an MCP server, extra allowed commands, or its own environment settings), is not used until you approve that exact version. Each change gets a new fingerprint and needs approval again. Approve or withdraw approval in Settings > Cloud sync.
- **Shared skills can't read your environment.** A shared skill that uses `env:` references is marked invalid and never runs.
- **Shared skill secrets are separate.** A shared skill's secrets are stored in their own Keychain namespace for that repo, under the name "Guild skill shared owner/repo id". They never reuse the secrets of a skill of yours with the same id.
- **Your local values win.** A value you set on your Mac overrides the shared one of the same name.
- **The service can read what it stores.** Data on the service's disk is encrypted at rest, but there is no end-to-end encryption: the service itself reads the records it keeps so it can serve them.

## How the service checks every request

- **Who you are (authentication).** Every request except the public routes (see below) carries your GitHub user token as `Authorization: Bearer <token>`. The service asks GitHub who the token belongs to (`GET /user`) and answers `401` if GitHub does not accept it. The answer is reused for 5 minutes, kept under a hash of the token, never the token. If GitHub cannot be reached and there is no fresh answer, the request fails (`503`): the service never lets a request through on a guess.
- **What you may do (authorization).** A route on a repo (`/v1/repos/{owner}/{repo}/...`) asks GitHub what your token may do in that repo: **read** (pull) to read records, commands and the feed; **write** (push) to put records, send a command or answer one. No access is `403`. The answer is what you may do in that repo on GitHub, and it is reused for 5 minutes, so a removed collaborator loses access within about 5 minutes (a live feed re-checks on every ping). The admin routes (`/v1/admin/summary` and `/v1/admin/users`, the [usage statistics](#usage-statistics)) ask GitHub whether your token has **admin** access to the admin repo (`nickreck/guild` unless the service is started with another `--admin-repo`); write access is not enough, and anything less is `403` with code `admin`. Machines belong to the numeric GitHub account that bound them, so only that account can open a feed for a machine or send results for it.
- **Where it is enforced.** In one place, a guard in front of every handler (`route` in `internal/cloud/server.go`). A route must declare who may call it (public, any signed-in account, repo read, repo write, or admin); one that declares nothing stops the service from starting, and handlers never check sign-in themselves. The only public routes are `GET /healthz`, the two admin sign-in relays, `POST /v1/admin/signin` and `POST /v1/admin/signin/poll`, and the [admin dashboard](#the-admin-dashboard)'s three files (`GET /admin`, `/admin/app.js` and `/admin/app.css`), which hold no data. The relays pass GitHub's device flow through for a browser (which cannot call GitHub's OAuth endpoints itself), always with the service's own OAuth app; they store nothing and log no code or token, and the token they hand back is the browser's own, which still has to pass the admin check. Tests walk every declared route and check that each refuses a missing, unknown and revoked token, that repo routes refuse an account with no access, and read-only accounts on write routes, and that admin routes refuse an account with write but not admin access. Responses are `Cache-Control: no-store`.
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
- **Repo secrets:** `AWS_ACCESS_KEY` and `AWS_ACCESS_KEY_SECRET`.
- **Role for pull request plans:** if you use `AWS_ROLE_ARN`, its trust policy must also allow the repository's pull request tokens (subject `repo:<owner>/<repo>:pull_request`), and the role needs read access to the infrastructure and the state bucket for plans.
- **Repo variables:** `GUILD_CLOUD_ALERT_EMAIL` (required; the address the budget alarm writes to) and `AWS_ROLE_ARN` (optional; if set, the deploy uses GitHub's OIDC token to assume that role instead of the keys).
- **The infrastructure** is the [OpenTofu](https://opentofu.org) configuration in `deploy/cloud/aws` (`*.tf`). The deploy applies it with `tofu apply`. Its state is kept in a private, versioned S3 bucket named `guild-cloud-tfstate-<account>-<region>`, which the first deploy creates. It contains:
  - CloudFront in front of a VPC origin, with no domain name; the address is `https://<id>.cloudfront.net`;
  - a private t4g.micro instance running `guild-cloud`, installed from a release staged in S3;
  - a t4g.micro NAT instance (a nano has too little memory to install its firewall), so the private instance can reach GitHub, Systems Manager and S3;
  - an encrypted 8 GB gp3 data disk with daily snapshots kept 7 days;
  - a private S3 bucket for releases (old releases expire after 30 days);
  - a monthly **$25 budget** alarm, which emails at 80% of actual spend and at 100% of forecast spend. It covers the **whole AWS account**, not only Guild.
- **Cost:** about $18–20 a month: the two micros about $6 each, the public IPv4 addresses about $3.65, the disks and snapshots about $2, and CloudFront free at this traffic.
- **The first deploy is one apply.** CloudFront's VPC origin gets its own security group when it is created, and the same apply then lets that group reach the service. Watch the first run until the job summary shows the URL and the health check passes.
- **Looking at a change by hand:** with AWS credentials, `tofu -chdir=deploy/cloud/aws init -backend-config=bucket=<state bucket> -backend-config=region=us-east-2`, then `TF_VAR_alert_email=<address> tofu -chdir=deploy/cloud/aws plan`. Needs OpenTofu 1.10 or later.
- **Rollback:** run the workflow by hand and set `ref` to an older commit. The same deploy installs that commit.
- **Where the data lives:** the database is on the encrypted data disk at `/var/lib/guild-cloud`. The disk is snapshotted daily, and its snapshots remain if the infrastructure is destroyed. `tofu destroy` refuses to delete the disk (`prevent_destroy`) until that line is removed on purpose, and then keeps a final snapshot.
- **Address:** the URL is in the workflow's job summary, with what to set to ship it (see [Setup](#setup)).

**Running it locally** (for development): `go run ./cmd/guild-cloud --addr :8080 --db ./guild-cloud.db`, or build the image from `deploy/cloud/Dockerfile`. `--admin-repo owner/repo` (default `nickreck/guild`) picks the repo whose admins may read the usage statistics, and `--github-client-id` (default Guild's OAuth app) the app the admin sign-in uses. `GUILD_CLOUD_GITHUB_API` and `GUILD_CLOUD_GITHUB_URL` point the token checks and the admin sign-in at another GitHub, for tests.

## Known limits

- An agent's "ask the user" question (AskUserQuestion) is answered only on the Mac that runs it. The phone and teammates see that it is waiting, but cannot answer it.
- Only public repos can sync, because the sign-in asks for no scopes. Private repos need a sign-in that can see them, which is not built yet.
- The iPhone has no to-dos and no Stop button.
- Presence ("Who's looking") is kept in the service's memory, so it is right only while the service runs as a single instance, as the AWS deploy does. Running several instances behind a load balancer would split it.
- "Forget shared secrets" when sync is turned off is not available yet. Shared secrets stay in the Keychain until you remove them.
