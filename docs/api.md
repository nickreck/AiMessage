# Daemon API

The Mac app and the command line are both clients of one local HTTP API served by the daemon (`guild daemon`, started on demand).

## Transport and auth

The API listens on a Unix socket, `~/.guild/daemon/daemon.sock` (`$GUILD_HOME/daemon/daemon.sock`). The folder is mode 0700 and the socket 0600, so only your user can connect. On this socket there are no tokens or passwords; file permissions are the whole access model. Guild listens on no network port. [Cloud sync](cloud-sync.md) goes through a hosted service, and the Mac and iPhone talk to that service, not to this socket. Requests are ordinary HTTP/1.1 with JSON bodies (limited to 2 MB). Errors are `{"error": "message"}` with a 4xx or 5xx status.

```bash
curl --unix-socket ~/.guild/daemon/daemon.sock http://guild/v1/health
# {"ok":true,"version":"1.1.2","api_version":1,"quit_pending":false}
```

`quit_pending` is true while the daemon waits to quit once no session is busy. `POST /v1/quit` takes an optional body `{"when":"now"|"idle"|"cancel"}`: `now` (the default) stops the daemon; `idle` stops it at once if no session is working or waiting for approval, otherwise schedules it and replies `{"ok":true,"pending":true,"busy":N}`; `cancel` drops a scheduled quit. Creating, retrying or reopening a session also cancels it.

The socket path must fit in 103 bytes on macOS, see [Troubleshooting](troubleshooting.md).

## Cloud sync

Off until you sign in and switch a project on (see [Cloud sync](cloud-sync.md)). These routes are local socket only; nothing listens on the network.

| Route | What it does |
| --- | --- |
| `GET /v1/cloud` | Status: `url` (the Guild cloud this build uses), whether this Mac is signed in and as whom, its machine id and name, a sign-in in progress, and each repo with whether it can sync and whether sync is on. Reads nothing remote |
| `GET /v1/cloud/telemetry` | The [usage report](cloud-sync.md#usage-statistics) as this Mac would send it now, made even when signed out, so you can read exactly what is sent: `report` (the fields of `PUT /v1/telemetry`), `signed_in` (it is sent every 5 minutes only while signed in) and `last_sent_at` (when the cloud last took it since the daemon started; absent before). `estimates` is the [cost history](cloud-sync.md#cost-history) sent with it: `pieces` and `commissions` (how many records it would send now), `last_sent_at` (when the cloud last took them; absent before), `model_fitted_at` (when the cloud fitted the estimate model this Mac holds; absent without one), `model_basis` (`history` when that model was fitted on records, else `defaults`), and `example_piece` and `example_commission` (the newest records, exactly as sent; absent without one). Reads nothing remote |
| `POST /v1/cloud/signin` | Start GitHub's device flow: enter `user_code` at `verification_uri`, then poll. 409 when this build has no cloud address; 502 when GitHub cannot be reached |
| `POST /v1/cloud/signin/poll` | Ask once whether the code was entered. `status` is `pending`, `signed_in`, `expired` or `denied`. 409 when no sign-in is in progress |
| `POST /v1/cloud/signout` | Remove the tokens from the Keychain, close the feeds and forget the mirror. Returns the status |
| `POST /v1/cloud/repos` | Turn sync on or off for a repo by name. 400 for a repo without a github.com origin; 404 for an unknown repo. Turning it off deletes its records from the cloud |
| `GET /v1/cloud/records` | The mirrored records of the synced repos that are not deleted, every machine's. Filter with `repo` (`owner/repo`) and `kind` (`work`, `session`, `chat`, `todo`, `memory`, `repo_settings`). `mine` marks this Mac's own |
| `POST /v1/cloud/commands` | Send a command to the machine that owns its target (`kind` `machine` for one of your own machines). Returns the command; poll it for its result. 409 when this Mac does not sync the repo or this build has no cloud address |
| `GET /v1/cloud/presence` | Who else is looking at the synced repos' commissions and sessions now: `viewers`, each with `repo` (`owner/repo`), `login`, `machine_id`, `kind`, `id`, `device` (`mac` or `phone`), `active` (typed or sent in it within the last minute) and `since`. This Mac is left out; your other Macs are listed under your own login. 503 when cloud sync is not running |
| `GET /v1/cloud/commands/{owner}/{name}/{cid}` | A sent command and its status: `pending`, `done`, `rejected` or `failed`, with a message once the owning Mac has run it |
| `GET /v1/cloud/approvals` | Every rubric, skill and memory rule the synced repos share, with its state on this Mac (`ready`, `needs_secret`, `needs_approval`, `local_wins` or `invalid`) and the `content` to read before approving |
| `POST /v1/cloud/approvals` | Approve (`approved: true`) or withdraw the approval of shared content, by its `sha256`. Changed content has a new sha256 and needs approving again. 404 when nothing needing approval has that sha256 |
| `POST /v1/cloud/share` | Put one of your rubrics (`use` and `file`), skills (`id`, secret references only) or the repo's memory rule into the repo's shared settings, or take it out with `remove`. 409 when the repo does not sync |

Two related routes:

- `POST /v1/sessions/{id}/private` marks a session private (or not). A private session is never uploaded.
- `PUT /v1/skills/{id}/secrets/{name}` and `DELETE /v1/skills/{id}/secrets/{name}` take a `repo` query (`?repo=owner/repo`) to set or remove a shared skill's secret. Without `repo` they act on your own skill's secret.

**Errors.** Refusals keep their status and code from the cloud: `403` (`repo` or `machine`), `404` (no such record), `400` (bad arguments). A `401` means you are not signed in. The body is `{"error": "message"}`.

## The cloud service API

The cloud service is a separate HTTP API that the Mac and iPhone call. Its wire types are `cloudapi/wire`, its client routes `wire.Routes`, and `cloudapi/conformance` is the contract a service must pass.

- Routes are under `/v1`.
- Every `/v1` request carries `Authorization: Bearer <GitHub user token>`. Bodies are at most 1 MiB. Errors are `{"error", "code"}`.
- Access is checked with GitHub and cached for 5 minutes. It fails closed: `401` with code `github` when the token is rejected, `403` with code `repo` when the user lacks access to the repo, `503` with code `github_unreachable` when GitHub cannot be reached.

| Route | What it does |
| --- | --- |
| `GET /v1/me` | The signed-in GitHub account |
| `POST /v1/machines`, `GET /v1/machines` | Bind a Mac or phone, and list the machines of the account |
| `PUT /v1/repos/{o}/{r}/records/{kind}/{id}` | Write a record. Owned kinds (`work`, `session`, `chat`, `todo`) can be written only by the first writer's machine. Shared kinds (`memory`, `repo_settings`) keep the highest version |
| `GET /v1/repos/{o}/{r}/records?after=&limit=` | Page through the records, in order |
| `GET /v1/repos/{o}/{r}/feed` | Server-sent events with `Last-Event-ID`: `record`, `command` and `command_result`, and `presence` (who is looking at what, sent first and whenever it changes, never replayed), with a ping every 15 seconds |
| `PUT /v1/repos/{o}/{r}/presence` | Say which of the repo's work items and sessions this machine or phone shows (at most 16, each with `active`); an empty list means none. The body's `device` is `mac` (the default) or `phone`. A phone needs no machine of its own to report. Read access is enough. Answers the repo's presence. It is kept in memory and expires 45 seconds after the last PUT. A ninth live phone for one login in one repo gets `429` with code `too_many_devices` and changes nothing |
| `PUT /v1/repos/{o}/{r}/push/{device}` | Register a phone for push notifications: a body of `wire.PushDevice` (`device_id`, the APNs `token` as hex, `environment` `sandbox` or `production`, and `teammates`: true when this phone is also told about teammates' items, false by default). The phone sends `teammates` on every registration, following its "Notify me about teammates' work" setting. Read access is enough. Answers `204`. A registration lasts 30 days after its last PUT. A token belongs to one phone and one account, so registering it moves it. A ninth phone for one account in one repo gets `429` with `too_many_devices`. A bad token, device or environment is `400` |
| `DELETE /v1/repos/{o}/{r}/push/{device}` | Forget a phone's registration in the repo (signing out). Read access is enough. Answers `204` |
| `POST /v1/repos/{o}/{r}/commands` | Send a command to the owning machine |
| `POST /v1/repos/{o}/{r}/commands/{cid}/result` | The owning machine reports a command's result |
| `GET /v1/repos/{o}/{r}/commands/{cid}` | A command and its status |
| `PUT /v1/me/records/reply/{id}` | Write the reply to a command (`id` is the command's): a JSON body with `machine_id` and the `body` (`command_id`, `kind`, `status` `ok` or `error`, and the answer or `error`). Only the Mac that runs the command writes it, while the command is pending; a later write is `409` (already answered). A reply is at most 1 MiB, kept 7 days after its last write, and an account keeps at most 200 |
| `GET /v1/me/records/reply/{id}` | Read the reply to a command you sent: the reply's fields (`command_id`, `kind`, `status`, `error`, `body`) with `machine_id` and `updated_at` beside them. Only the sender can read it; anyone else, or an expired reply, is `404` |
| `PUT /v1/telemetry` | A signed-in Mac's [usage statistics](cloud-sync.md#usage-statistics) for one of the account's own machines (`403` with code `machine` otherwise). The body has exactly the documented fields; an unknown field, a string over 64 bytes, more than 16 agents or tools, a negative number or a `month` that is not `YYYY-MM` is a `400`. It replaces that machine's last report and answers `204` |
| `PUT /v1/estimates/records` | A signed-in Mac's [cost history](cloud-sync.md#cost-history) for one of the account's own machines (`403` with code `machine` otherwise): `machine_id`, and at most 100 `pieces` and 100 `commissions`. The body has exactly the documented fields; an unknown field, a bad id, a string over 64 bytes, an unknown status, a score outside 1 to 5, or a negative or non-finite number is a `400`. Each record replaces the one with its ids; answers `204` |
| `GET /v1/estimates/model` | The estimate model fitted on every signed-in account's cost history: `models` (builder, reviewer, duration, master, plan_cost and plan_time), `fitted_at`, the `pieces` and `commissions` it was fitted on, and the backtest `scores` its feature sets were chosen by. A piece model's `features` is `base`, `kind_effort`, `categories` or `terms`; a `terms` model also has `terms`, the list of [formula terms](factory.md#forecasts) its coefficients follow. Each score has `set`, `part`, `n`, `median_miss`, `in_range` and, for a formula, `lambda`; its `set` is a named feature set, `rubric` (the rubric formula at its best lambda) or `pinned` (the formula the owner pinned to that part). With too few records it is Guild's shipped starting point |

**Record kinds.** `work` (commissions), `session` (sessions and errands; `pending_permissions` lists the waiting permission requests that can be answered with Allow or Deny), `chat` (one record per message, keyed `<session>/<index>`), `todo`, `memory` (keyed by a hash of label and key) and `repo_settings` (rubrics, skills and memory rules).

**Record actions** sent as commands: `work.answer`, `work.approve`, `work.reject`, `work.message`, `chat.send`, `chat.permission` (`{id, allow}`), `work.pause`, `work.resume`, `work.cancel`, `work.close`, `work.cap` (the budget), `work.autonomy` (`{level}`, 1 to 9, and optionally `dials`), `chat.interrupt`, `session.close`, and `todo.update`. Machine actions are `work.create`, `todo.create` and `todo.run` (`{as}`: `errand` or `commission`). Any signed-in account with write access to the repo may send them. The owning Mac carries each one out. A `409` from the Mac's own route (such as "already answered") is a rejection, and the command is not run again.

**M2 record fields.** A `work` body's `pull_request` carries `draft`, `merge_waiting` and `mend_running` (booleans, false from an older Mac), and `bugs` lists each bug (`id`, `title`, `description` cut at 1000 bytes, `state`, `severity`, `impact`, `fix_kind_suggested`, `created_at`, `deployed_at`).

**M2 actions** sent as commands (each takes the args shown, and refuses others):

| Action | Args | Target |
| --- | --- | --- |
| `session.ship` | `commit` (bool), `message` (string, optional), `push` (bool), `open_pr` (bool), `title` (string, optional), `body` (string, optional), `draft` (bool, optional). At least one of `commit`, `push` or `open_pr` must be true | the errand's Mac |
| `session.ship_text` | no args (`{}`); its reply is in the sender's personal space | the errand's Mac |
| `session.merge`, `session.reopen` | no args (`{}`) | the errand's Mac |
| `work.pr.ready`, `work.pr.merge`, `work.pr.merge_cancel`, `work.pr.retry` | no args (`{}`) | the commission's Mac |
| `work.mend` | `fix` (`both`, `ci` or `comments`; empty means `both`), `note` (string, optional), `model` (optional) | the commission's Mac |
| `mend.start` | `pr` (number above 0), `fix`, `note` and `model` (as `work.mend`); no repo, the command's repo is used | one of your own Macs |
| `bug.file` | `description` (string, at most 20000 characters; no title) | the commission's Mac |
| `bug.start` | `bug_id` (string), `as` (optional: `errand` or `commission`; empty means triage's suggestion, else errand) | the commission's Mac |
| `bug.reopen`, `bug.deployed` | `bug_id` (string) | the commission's Mac |
| `analytics.report` | `view` (required), `period` (`day`, `week`, `month`, `quarter` or `year`; required except for `schema` and `questions`), `page` (optional, 0 or more; not for `schema` or `questions`), `explore` (only with view `explore`). Views: `overview`, `delivery`, `quality`, `business`, `explore`, `schema`, `questions` | one of the sender's own Macs |

**M3 record fields.** A `work` body's `dials` holds the commission's eight resolved dials (`discovery`, `requirements`, `planner_freedom`, `plan_detail`, `supervision`, `consult_rights`, `code_review`, `test_level`, each 1 to 5), the same values as the policy of GET `/v1/work/{id}`; an older Mac omits it. Each piece carries `depends_on`, the ids of the pieces it waits for (an empty list when none, at most 50 listed).

**M3 actions** sent as commands (each takes the args shown, and refuses others):

| Action | Args | Target |
| --- | --- | --- |
| `work.piece.route` | `piece` (string), `model` (string), `effort` (optional) | the commission's Mac |
| `work.piece.retry` | `piece` (string) | the commission's Mac |
| `work.piece.skip` | `piece` (string). Only the commission's owner may send it; anyone else is refused | the commission's Mac |
| `work.restart` | `role` (`manager` or `worker`), `piece` (only with `worker`, to restart that piece's builder) | the commission's Mac |
| `work.autonomy` | `level` (1 to 9; 0 is allowed only with `dials`, and keeps the commission's level), `dials` (optional: any of the eight dials, each 1 to 5 or 0 for the preset's value; `code_review` and `test_level` are accepted but have no effect, as the Mac keeps them at the strictest) | the commission's Mac |
| `work.create` | `kind` (`commission` or `errand`), `objective` (string), `title` (optional). An errand also takes `tool`, `model`, `effort`, `branch`, `new_branch` and `mode` (`chat` or `terminal`); a commission takes none of these | one of your own Macs |
| `work.compare` | `objective` (string), `title` and `branch` (each optional), `claude_model`, `claude_effort`, `grok_model`, `grok_effort` (each optional; a model of the other tool is refused). Starts a Claude and a Grok errand in chat, each on a new branch | one of your own Macs |
| `session.forget` | no args (`{}`); refused while the errand is open | the errand's Mac |
| `machine.options` | `repo` (optional, `owner/repo`; the repo's branches are listed only with it) | one of your own Macs |

**The `machine.options` reply** is the Mac's answer, read in your personal space (see [The personal space](cloud-sync.md#the-personal-space)). Its JSON has `tools`, `models` (each model as GET `/v1/models` lists it), `efforts` (per tool), `branches` (only when `repo` was asked for) and `policy`: the same list GET `/v1/work/policy` returns (presets, classes, dispositions, job dials and their wording). Only the sender can read it.

Bodies are snapshots. They never contain local absolute paths, secrets or Keychain values. Times are RFC 3339. Missing keys read as defaults, unknown keys are ignored, and a deleted record has a `null` body.

## Events

`GET /v1/events` is a server-sent event stream. It starts with `data: {"type":"hello"}`, then one JSON object per line of the form `{"type": ..., "data": ...}`:

| Type | Data |
| --- | --- |
| `session` | The full session row, whenever it changes (status, name, PR, model) |
| `git` | `{"id": SESSION, "git": summary}` when a session's git state changes (checked every 3 seconds) |
| `progress` | `{"id": SESSION, "progress": {"done", "total", "current"}}` when a running chat agent's own task list changes: how many of its steps are done, how many there are, and what it is doing now (`current`, absent when no step is in progress). `progress` is `null` when the list is now empty. Session rows carry the same `progress` while the agent runs and keeps a list. It comes from Claude's task tools (`TaskCreate`, `TaskUpdate`, `TodoWrite`) and from ACP `plan` updates; terminal sessions have none |
| `notify` | `{"id", "name", "status"}` when a session you are not viewing needs you. For a [work item](work.md) that needs you it also carries `kind: "work"`, `work_id`, `entry` and `entry_id`, and `id` is the work item's id |
| `work` | `{"id": WORK_ID}` whenever a [work item](work.md) changes (its row, plans or ledger); refetch it |
| `toast` | `{"id", "name", "message"}` for a short notice, such as a session switching to its fallback model after a usage limit |
| `cloud` | A [cloud sync](cloud-sync.md) change: `{"repo", "kind", "id"}` for a mirrored record, `{"repo", "command", "status"}` for a command result, `{"repo", "presence": "changed"}` when who is looking at the repo's items changed (refetch `GET /v1/cloud/presence`), `{"status": "changed"}` for the sign-in and the repos synced |

While at least one client holds this stream open (the Mac app), the daemon leaves desktop notifications to it; with none, the daemon posts them itself.

A slow client can miss events; re-list sessions if unsure. Clients tell the daemon what is on screen with `POST /v1/viewing {"ids": [...], "work_ids": [...]}`, repeated while visible (entries expire after 4 seconds). `work_ids` are the work items whose request page is on screen: each second one is, a viewed second is recorded against that work (activity session `work:<id>`), which counts as the owner's time on the request in the business report.

`POST /v1/viewing` also takes `cloud`, the other machines' synced items on screen (a teammate's page): `[{"repo": "owner/repo", "kind": "work" or "session", "id": ...}]`, with the same 4-second expiry; a bad repo, kind or id is a 400. In the repos that sync, the daemon tells the cloud every 5 seconds what changed (and repeats it every 15 seconds while something is on screen): the sessions and commission pages it pushed (never a private session) and these cloud items. See [Who's looking](cloud-sync.md#whos-looking).

## Attach frames

`GET /v1/sessions/{id}/attach` and `GET /v1/terminals/{id}/attach` upgrade the connection (`Upgrade: guild-terminal`; the reply is `101 Switching Protocols`) to a stream of frames. A frame is one type byte, a big-endian 32-bit length and that many payload bytes; a payload is at most 1 MiB.

| Direction | Type | Payload |
| --- | --- | --- |
| daemon to client | `S` | Snapshot of the screen so far, sent first |
| daemon to client | `O` | Output, in chunks of at most 32 KiB |
| daemon to client | `X` | Process exit, a big-endian int32 code |
| client to daemon | `I` | Input bytes |
| client to daemon | `R` | Resize: two big-endian uint16, columns then rows |

Input on a session attach counts as typing for [analytics](analytics.md). `POST /v1/sessions/{id}/resize` is the non-streaming way to resize.

## Listing sessions

`GET /v1/sessions` lists the open sessions. `GET /v1/sessions?closed=1` lists closed **tasks** instead: sessions that belong to no work item and are not a manager, worker or reviewer, newest first. `limit=N` caps the list (default 200, at most 1000; a value that is not a positive number is a 400). A closed row keeps its pull request: when a task closes because its pull request merged or closed, `pr_state` holds the final state, `MERGED` or `CLOSED`. The Mac app lists these as Done.

## Session roles

`POST /v1/sessions` accepts four optional fields besides the usual ones:

- `role`: `""` (an ordinary session), `quick`, `manager` or `worker`. Anything else is a 400. Manager and worker sessions belong to a structured work item and are never shown in a terminal.
- `policy`: `""` or `readonly`. Together with the manager and worker roles it locks the session: it must be Claude in the chat view, and `mode` to terminal, `model` to another tool, `chat/permission-mode` and `chrome` are refused.
- `extra_repos`: more projects the session works in besides `repo`, each `{repo, base}`. Each gets its own worktree on the session's branch, reported in `extra_worktrees` on the session row. Claude only, and not with `no_repo` or `no_worktree`; see [Errands across projects](sessions.md#errands-across-projects). `ship`, `ship/text` (as a query parameter), `merge` and `pr` take `repo` to act in one of them; a project the session does not work in is a 400.
- `attachments`: images and files sent with the first `prompt`, in the same shape as `attachments` on `chat/send` (`name`, `media_type`, `data` as base64). Chat sessions only; the daemon saves them under the session's folder. A bad attachment is a 400 and creates nothing.

With `policy: "readonly"` the session may read, search, run tests, builds and diagnostics, and report, but not change anything (see [Read-only sessions](sessions.md#read-only-sessions)). It must be Claude in the chat view: `tool` other than Claude or `mode: "terminal"` is a 400 and creates nothing. Leave `branch` out and it works in a detached scratch worktree of `base` (`.ro-<id>` under the worktrees folder) and reports no `branch`; name an existing `branch` to look at that branch's checkout instead. `new_branch` with a `branch` is a 400. The daemon starts it with `--permission-mode dontAsk` and `--permission-prompts none`, so nothing ever asks for approval, and a tripwire records a session event of kind `violation` and posts a `notify` event if its tracked files or HEAD ever change.

A manager session is created by `POST /v1/work`, not by hand (see [Structured work](work.md)); it is `role: "manager"`, `policy: "readonly"` with `work_id` set.

The session row reports `role`, `work_id` and `policy` when they are set. Manager and worker sessions do not raise `notify` events, do not move up the list when a prompt reaches them, and get no memory recall or stop reminder.

A chat message from something other than the owner carries `source` (`manager`, `worker` or `system`; absent for the owner) in the snapshot and in `chat` events. Its text also starts with a tag such as `[from manager]`.

## Route groups

| Group | Routes |
| --- | --- |
| Daemon | `GET /v1/health`, `GET /v1/events`, `POST /v1/quit`, `POST /v1/viewing`, `GET /v1/openapi.json` |
| Sessions | `GET /v1/sessions`, `POST /v1/sessions`, `POST /v1/sessions/preflight`, `GET /v1/sessions/stats` (pull request, CI state and cost per session, for the list), `GET /v1/sessions/{id}`, `DELETE /v1/sessions/{id}`, and `POST /v1/sessions/{id}/` `state`, `rename`, `pin`, `kill`, `close`, `remove`, `retry`, `model`, `resize`, `ship/text`, `ship`, `merge`, `pr`, `mode`; `GET` `attach`, `git`, `diff` |
| Chat | `GET /v1/sessions/{id}/chat` (the conversation, with `seq` and `epoch`; `?limit=N`, at most 500, returns only the last N messages with `has_older`, and `active` for earlier messages that still have a running tool call or background command), `GET /v1/sessions/{id}/chat/messages?before=<id>|after=<id>&limit=N` (a page of up to N messages next to that message, with `has_older`, `has_newer`, `seq`, `epoch`; 404 for an unknown id), `POST /v1/sessions/{id}/chat/` `send`, `interrupt`, `permission` (allow, deny, or answer an agent's questions). Changes arrive on `GET /v1/events` as `chat` events: see [Chat view](sessions.md#chat-view) |
| History | `GET /v1/history`, `POST /v1/history/{id}/reopen`, `POST /v1/history/{id}/forget`, `DELETE /v1/history/{id}` |
| Repos and worktrees | `GET`/`POST /v1/repos`, `PATCH /v1/repos/{name}` (set or clear the display `title`), `DELETE /v1/repos/{name}`, `GET /v1/repos/{name}/branches`, `POST /v1/repos/active`, `GET /v1/worktrees`, `POST /v1/worktrees/prune`, `POST /v1/worktrees/remove` |
| Models and tools | `GET /v1/models`, `POST /v1/models/refresh`, `POST /v1/models/default`, `GET /v1/tools`, `POST /v1/tools/check`, `POST /v1/tools/{tool}/` `set`, `remove`, `check`, `install` |
| Setup | `GET /v1/setup`, `POST /v1/setup/jobs` (install or login, run in the background), `GET /v1/setup/jobs/{id}`, `POST /v1/setup/finish` |
| Settings | `GET`/`POST /v1/settings`, `GET`/`POST /v1/schemes`, `DELETE /v1/schemes/{name}`, `POST /v1/schemes/` `use`, `check`, `describe`. `POST /v1/schemes` rejects a built-in scheme's name with 400; save a copy under a new name. |
| Budget | `GET /v1/budget`, `POST /v1/budget/check`, `GET /v1/usage` (all three return the month report) |
| Cost | `GET /v1/cost?session=ID` (tokens by kind, cost and unpriced models; default is the session that last had usage), `POST /v1/usage/ingest` (the tokens hook reports a finished turn) |
| Analytics | `GET /v1/analytics`, `GET /v1/analytics/schema`, `GET /v1/analytics/explore`, `GET /v1/analytics/business`, `GET /v1/analytics/delivery` (each takes `period=day|week|month|quarter|year`, default `month`, and `page=N` for earlier windows), `POST /v1/analytics/import`, `GET`/`POST /v1/meetings`, `POST /v1/meetings/import`, `DELETE /v1/meetings` |
| Notes | `GET`/`POST /v1/todos` (`?repo=`, `?tag=`), `GET /v1/todos/tags`, `POST`/`DELETE /v1/todos/{id}`, `POST /v1/todos/{id}/run` (a to-do carries `session_id` and `work_id`, the work item it was planned as; `GET` adds `link` and `work_link`), `GET`/`POST /v1/prompts`, `DELETE /v1/prompts/{id}`, `GET`/`POST /v1/shell/history` |
| Work | `GET`/`POST /v1/work`, `GET /v1/work/policy`, `GET`/`POST /v1/work/routing`, `POST /v1/work/routing/simulate`, `GET /v1/work/{id}`, `GET /v1/work/{id}/graph`, `GET /v1/work/{id}/pieces/{piece}/reviews`, `GET /v1/work/questions`, `GET /v1/work/{id}/questions`, `POST /v1/work/{id}/pieces/{piece}/route`, `.../pieces/{piece}/retry`, `.../pieces/{piece}/skip`, `POST /v1/work/{id}/pr/retry`, `GET /v1/work/{id}/pr` and `prs` (every pull request with its project), `POST /v1/work/{id}/pr/ready`, `pr/merge`, `pr/merge/cancel` and `mend` (each takes `repo` to name a project's pull request; the main one by default), `GET /v1/work/{id}/` `entries`, `plans`, `plans/{version}`, `chat` (the conversation with the planner), `POST /v1/work/{id}/chat/read`, `POST /v1/work/{id}/` `autonomy`, `answer`, `message`, `shape`, `approve`, `reject`, `pause`, `resume`, `cancel`, `close`, `restart`, `cap`, `handoff-session`, and `POST /v1/work/call` (the work MCP server's forward; not for clients). See [Structured work](work.md) and [The factory](factory.md) |
| Skills | `GET`/`POST /v1/skills`, `POST /v1/skills/import` (`{path}`: a folder or .zip), `GET`/`PATCH`/`DELETE /v1/skills/{id}`, `PUT`/`DELETE /v1/skills/{id}/secrets/{name}` (write-only: `{value}` in, never returned). `GET` shows `secrets: [{name, ref, set}]`. A session create request takes `skills: [id]` and the row reports them. See [Skills](skills.md) |
| Memory | `POST /v1/memory/` `search`, `ingest`, `explore`, `tidy`, `call`; `GET /v1/memory/` `sources`, `status`, `review`; `POST /v1/hooks/{event}` |
| Bugs | `GET`/`POST /v1/bugs` (`?repo=`, `?status=`), `PATCH /v1/bugs/{id}`, `GET`/`POST /v1/work/{id}/bugs` (bugs found in a commission, with their audit trail) |
| Links | `GET /v1/links?item=ID` (the links of a commission or errand), `GET /v1/links/graph?repo=REPO` (a project's work map), `POST /v1/links` (`{from, to, kind}`), `POST /v1/links/{id}/confirm`, `DELETE /v1/links/{id}`. See [Linked work](links.md) |
| Other | `GET /v1/doctor`, `GET /v1/update`, `POST /v1/issues`, `POST /v1/terminals`, `GET /v1/terminals/{id}/attach` |

Creating a session answers `409` with `budget_warning` when a limit is at 80 percent; send the request again with `confirm_budget: true`. Changing the model across tools answers `409` with a `summary`; send again with `confirm: true` and the (possibly edited) `summary`.

## OpenAPI

The document is generated from the daemon's route table, with request and response schemas derived by reflection from the Go types for the main routes (sessions, settings, models, repos, tools, issues, analytics, memory search); other routes list method, path and a summary only. It is served at `GET /v1/openapi.json`, printed by `guild api-schema`, and checked in at [`api/openapi.json`](https://github.com/nickreck/Guild/blob/master/api/openapi.json). CI fails if the file differs from the generated output, so regenerate it after changing routes or API types:

```bash
go run ./cmd/guild api-schema > api/openapi.json
```

See [Development](development.md).
