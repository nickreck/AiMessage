# Daemon API

The Mac app and the command line are both clients of one local HTTP API served by the daemon (`guild daemon`, started on demand).

## Transport and auth

The API listens on a Unix socket, `~/.guild/daemon/daemon.sock` (`$GUILD_HOME/daemon/daemon.sock`). The folder is mode 0700 and the socket 0600, so only your user can connect. On this socket there are no tokens or passwords; file permissions are the whole access model. Nothing listens on a network port unless you turn on [remote access](remote-access.md), which serves a limited set of routes over TLS (see [Remote access](#remote-access) below). Requests are ordinary HTTP/1.1 with JSON bodies (limited to 2 MB). Errors are `{"error": "message"}` with a 4xx or 5xx status.

```bash
curl --unix-socket ~/.guild/daemon/daemon.sock http://guild/v1/health
# {"ok":true,"version":"1.1.2","api_version":1,"quit_pending":false}
```

`quit_pending` is true while the daemon waits to quit once no session is busy. `POST /v1/quit` takes an optional body `{"when":"now"|"idle"|"cancel"}`: `now` (the default) stops the daemon; `idle` stops it at once if no session is working or waiting for approval, otherwise schedules it and replies `{"ok":true,"pending":true,"busy":N}`; `cancel` drops a scheduled quit. Creating, retrying or reopening a session also cancels it.

The socket path must fit in 103 bytes on macOS, see [Troubleshooting](troubleshooting.md).

## Remote access

Off by default. When `remote_enabled` is on, the daemon also serves HTTPS (TLS 1.3, self-signed certificate) on `remote_port` (default 7787). Only an allowlist of routes is served; a route that is not on it, or that uses the wrong method, gets 404 before any auth check. Agent routes (`/v1/work/call`, `/v1/work/tools`), settings, tools, setup and skills are never served.

The routes served remotely (the same list as `remoteRoutes` in `internal/daemon/remote_auth.go`):

- Daemon: `GET /v1/health`, `GET /v1/events`, `POST /v1/viewing`, `POST /v1/remote/pair`.
- Sessions: `GET /v1/sessions`, `POST /v1/sessions`, `POST /v1/sessions/preflight`, `GET /v1/sessions/{id}`.
- Session chat: `GET /v1/sessions/{id}/chat`, `GET /v1/sessions/{id}/chat/messages`, `POST /v1/sessions/{id}/chat/send`, `POST /v1/sessions/{id}/chat/interrupt`, `POST /v1/sessions/{id}/chat/permission`.
- Repos and models: `GET /v1/repos`, `GET /v1/models`.
- Work (reading): `GET /v1/work`, `GET /v1/work/summaries`, `GET /v1/work/questions`, `GET /v1/work/policy`, `GET /v1/work/{id}`.
- Work (reading, one item): `GET /v1/work/{id}/` followed by `entries`, `plans`, `plans/{version}`, `graph`, `questions`, `chat` or `pr`.
- Work (acting): `POST /v1/work`, and `POST /v1/work/{id}/` followed by `answer`, `approve`, `reject`, `message`, `pause`, `resume`, `cancel` or `chat/read`.

Every remote request except `GET /v1/health` carries two headers (`POST /v1/remote/pair` carries only the second):

- `Authorization: Bearer <device token>`: the token from pairing.
- `X-GitHub-Token: <github token>`: a GitHub token for an allowed account. The daemon checks it with `GET https://api.github.com/user`, and the login must be in `remote_github_logins` and match the device's.

Errors:

| Status | Body | Meaning |
| --- | --- | --- |
| 401 | `{"error","part":"device"}` | Unknown or revoked device token (also when `part` is missing) |
| 401 | `{"error","part":"github"}` | GitHub token rejected, or its account is not allowed |
| 403 | `{"error","part":"code"}` | Pairing: wrong, expired or used code |
| 503 | `{"error":"cannot reach GitHub to check your sign-in"}` | GitHub unreachable and no cached pass; clients retry |

The error never repeats a token. Clients that get a 401 stop retrying until the user signs in or pairs again.

**Pairing.** `POST /v1/remote/pairing` (local socket only) makes a one-time code and returns `{code, expires_at, fingerprint, port, hosts, url}`. The `url` is `guild://pair?v=1&code=…&fp=…&port=…&h=host1,host2`; `fp` is the SHA-256 of the certificate as 64 lowercase hex characters. A phone calls `POST /v1/remote/pair` with `{code, device_name}` and only the `X-GitHub-Token` header, and gets `{device_id, token, github_login}`; the token is shown once. A failed GitHub check (401, part `github`) counts as an attempt; 5 failed attempts use up the code. GitHub being unreachable (503) does not count. On the local socket this route is 404.

**Managing it (local socket only).** `GET /v1/remote` returns `{enabled, port, listening, listen_error, fingerprint, hosts, allowed_logins}`. `POST /v1/remote` with `{enabled, port, github_logins}` changes it; with no allowed accounts while `gh` is not logged in it returns 400 "Log in to GitHub with gh first". `GET /v1/remote/devices` lists paired phones, and `DELETE /v1/remote/devices/{id}` revokes one. `POST /v1/settings` refuses the `remote_*` keys; use `/v1/remote`.

**Events.** Remote `GET /v1/events` streams write a `: ping` comment every 30 seconds; clients treat 90 seconds of silence as a dropped connection. Remote streams do not count as the Mac app, so desktop notifications keep working. Revoking a device, or a failed 5-minute GitHub re-check, ends that device's open requests. A `remote_devices` event (no data) fires when a device pairs or is revoked.

## Events

`GET /v1/events` is a server-sent event stream. It starts with `data: {"type":"hello"}`, then one JSON object per line of the form `{"type": ..., "data": ...}`:

| Type | Data |
| --- | --- |
| `session` | The full session row, whenever it changes (status, name, PR, model) |
| `git` | `{"id": SESSION, "git": summary}` when a session's git state changes (checked every 3 seconds) |
| `notify` | `{"id", "name", "status"}` when a session you are not viewing needs you. For a [work item](work.md) that needs you it also carries `kind: "work"`, `work_id`, `entry` and `entry_id`, and `id` is the work item's id |
| `work` | `{"id": WORK_ID}` whenever a [work item](work.md) changes (its row, plans or ledger); refetch it |
| `toast` | `{"id", "name", "message"}` for a short notice, such as a session switching to its fallback model after a usage limit |

While at least one client holds this stream open (the Mac app), the daemon leaves desktop notifications to it; with none, the daemon posts them itself.

A slow client can miss events; re-list sessions if unsure. Clients tell the daemon what is on screen with `POST /v1/viewing {"ids": [...], "work_ids": [...]}`, repeated while visible (entries expire after 4 seconds). `work_ids` are the work items whose request page is on screen: each second one is, a viewed second is recorded against that work (activity session `work:<id>`), which counts as the owner's time on the request in the business report.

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

`POST /v1/sessions` accepts three optional fields besides the usual ones:

- `role`: `""` (an ordinary session), `quick`, `manager` or `worker`. Anything else is a 400. Manager and worker sessions belong to a structured work item and are never shown in a terminal.
- `policy`: `""` or `readonly`. Together with the manager and worker roles it locks the session: it must be Claude in the chat view, and `mode` to terminal, `model` to another tool, `chat/permission-mode` and `chrome` are refused.
- `attachments`: images and files sent with the first `prompt`, in the same shape as `attachments` on `chat/send` (`name`, `media_type`, `data` as base64). Chat sessions only; the daemon saves them under the session's folder. A bad attachment is a 400 and creates nothing.

With `policy: "readonly"` the session may read, search, run tests, builds and diagnostics, and report, but not change anything (see [Read-only sessions](sessions.md#read-only-sessions)). It must be Claude in the chat view: `tool` other than Claude or `mode: "terminal"` is a 400 and creates nothing. Leave `branch` out and it works in a detached scratch worktree of `base` (`.ro-<id>` under the worktrees folder) and reports no `branch`; name an existing `branch` to look at that branch's checkout instead. `new_branch` with a `branch` is a 400. The daemon starts it with `--permission-mode dontAsk` and `--permission-prompts none`, so nothing ever asks for approval, and a tripwire records a session event of kind `violation` and posts a `notify` event if its tracked files or HEAD ever change.

A manager session is created by `POST /v1/work`, not by hand (see [Structured work](work.md)); it is `role: "manager"`, `policy: "readonly"` with `work_id` set.

The session row reports `role`, `work_id` and `policy` when they are set. Manager and worker sessions do not raise `notify` events, do not move in the sidebar when a prompt reaches them, and get no memory recall or stop reminder.

A chat message from something other than the owner carries `source` (`manager`, `worker` or `system`; absent for the owner) in the snapshot and in `chat` events. Its text also starts with a tag such as `[from manager]`.

## Route groups

| Group | Routes |
| --- | --- |
| Daemon | `GET /v1/health`, `GET /v1/events`, `POST /v1/quit`, `POST /v1/viewing`, `GET /v1/openapi.json` |
| Sessions | `GET /v1/sessions`, `POST /v1/sessions`, `POST /v1/sessions/preflight`, `GET /v1/sessions/{id}`, `DELETE /v1/sessions/{id}`, and `POST /v1/sessions/{id}/` `state`, `rename`, `pin`, `kill`, `close`, `remove`, `retry`, `model`, `resize`, `ship/text`, `ship`, `merge`, `pr`, `mode`; `GET` `attach`, `git`, `diff` |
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
| Work | `GET`/`POST /v1/work`, `GET /v1/work/policy`, `GET`/`POST /v1/work/routing`, `POST /v1/work/routing/simulate`, `GET /v1/work/{id}`, `GET /v1/work/{id}/graph`, `GET /v1/work/{id}/pieces/{piece}/reviews`, `GET /v1/work/questions`, `GET /v1/work/{id}/questions`, `POST /v1/work/{id}/pieces/{piece}/route`, `.../pieces/{piece}/retry`, `.../pieces/{piece}/skip`, `POST /v1/work/{id}/pr/retry`, `GET /v1/work/{id}/` `entries`, `plans`, `plans/{version}`, `chat` (the conversation with the planner), `POST /v1/work/{id}/chat/read`, `POST /v1/work/{id}/` `autonomy`, `answer`, `message`, `shape`, `approve`, `reject`, `pause`, `resume`, `cancel`, `close`, `restart`, `cap`, `handoff-session`, and `POST /v1/work/call` (the work MCP server's forward; not for clients). See [Structured work](work.md) and [The factory](factory.md) |
| Skills | `GET`/`POST /v1/skills`, `POST /v1/skills/import` (`{path}`: a folder or .zip), `GET`/`PATCH`/`DELETE /v1/skills/{id}`, `PUT`/`DELETE /v1/skills/{id}/secrets/{name}` (write-only: `{value}` in, never returned). `GET` shows `secrets: [{name, ref, set}]`. A session create request takes `skills: [id]` and the row reports them. See [Skills](skills.md) |
| Memory | `POST /v1/memory/` `search`, `ingest`, `explore`, `tidy`, `call`; `GET /v1/memory/` `sources`, `status`, `review`; `POST /v1/hooks/{event}` |
| Other | `GET /v1/doctor`, `GET /v1/update`, `POST /v1/issues`, `POST /v1/terminals`, `GET /v1/terminals/{id}/attach` |

Creating a session answers `409` with `budget_warning` when a limit is at 80 percent; send the request again with `confirm_budget: true`. Changing the model across tools answers `409` with a `summary`; send again with `confirm: true` and the (possibly edited) `summary`.

## OpenAPI

The document is generated from the daemon's route table, with request and response schemas derived by reflection from the Go types for the main routes (sessions, settings, models, repos, tools, issues, analytics, memory search); other routes list method, path and a summary only. It is served at `GET /v1/openapi.json`, printed by `guild api-schema`, and checked in at [`api/openapi.json`](https://github.com/nickreck/Guild/blob/master/api/openapi.json). CI fails if the file differs from the generated output, so regenerate it after changing routes or API types:

```bash
go run ./cmd/guild api-schema > api/openapi.json
```

See [Development](development.md).
