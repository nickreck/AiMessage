# Structured work

A **work item** is how you hand an agent a piece of engineering that needs thinking before doing. You give an objective and set an **autonomy** slider. A read-only **manager** agent investigates the repository, keeps a living, versioned **plan**, and asks you only what it has to. When the plan is ready it is handed off. Everything that happens is written to the work item's **ledger**, which is what the app shows live and what survives a restart.

This page describes what exists now: planning with the manager, the ledger, the plan, autonomy, and an interim handoff. The worker agent that implements the plan, and the manager's supervision of it, come later (phase names below say where). For one-shot tasks use [quick mode](sessions.md#quick-mode) instead.

## The model

- A work item has a title, a repository, a start point (`base`), an objective, a `shape`, an `autonomy` level with its resolved `policy`, a `phase`, a manager session, and plan and ledger history. It is stored in the `work`, `work_plans` and `work_entries` tables.
- The **manager** is an ordinary Claude chat session with `role: "manager"`, `policy: "readonly"` and `work_id` set. It works in a detached **scratch worktree** of the repository at `base` (`.ro-<session id>` under the worktrees folder), under the same sandbox, guard hook and tripwire as any [read-only session](sessions.md#read-only-sessions). It cannot edit files, commit or prompt you; it reaches you only through its tools.
- **Phases**: `planning` (the manager investigates and revises the plan), `awaiting_approval` (it submitted the plan and the policy wants you to approve the handoff), `ready` (the plan is approved and handed off), then `implementing`, `verifying` and `done` (not built yet), and `cancelled`. `paused` is a separate flag (`work.paused`) that keeps the phase. `ready` is where the planning loop ends today: start the interim handoff session below.
- **Needs you** is computed, never stored: the open `owner_question` and `approval_request` entries (`open_items`, counted in `needs_you`).

Shapes (what kind of objective this is), set at creation or corrected later, or recorded by the manager when left empty: `solution` (you know the solution; the manager plans it faithfully and flags real problems with evidence), `outcome` (you know the outcome, the approach is open), `experiment` (the point is to learn; the branch is disposable), `exploratory` (you do not yet know what you want; the manager first posts an options brief and gets a direction).

## Autonomy

The slider has five positions. Each resolves to a **policy**: for each decision class, what the manager may do.

| Decision class | 1 Free rein | 2 Light touch | 3 Balanced (default) | 4 Close | 5 Strict |
|---|---|---|---|---|---|
| `approach` (ways to the same outcome) | decide | decide | inform | ask | ask |
| `assumption` (about what you want) | decide | inform | inform, **ask if important** | ask | ask |
| `handoff` (approving the plan) | inform | inform | ask | ask | ask |
| `plan_revision` (same outcome and scope, after handoff) | decide | inform | inform | ask | ask |
| `scope` (scope or direction change, challenging the objective) | inform | ask | ask | ask | ask |
| `risky` (irreversible, destructive, external, costly) | ask | ask | ask | ask | ask |

`decide` acts and only logs; `inform` acts and posts a checkpoint; `ask` waits for you. Each level also sets four dials, rendered as text into the manager's prompt: discovery depth, question posture, plan detail and supervision cadence. `GET /v1/work/policy` returns all of it (including the three display groups "decides alone", "decides and tells you", "asks first" for each level), so a client does not need to duplicate the matrix.

Enforced by the daemon, not by the prompt: a `decision` checkpoint answers `proceed` or `ask` by the policy (on `ask` it becomes a question for you); `submit_plan` waits for your approval exactly when `handoff` is `ask`; after handoff a plan revision whose class is `ask` is stored as `proposed` and is not current until you approve it. `change_class` is self-reported by the manager, so show the diff.

The slider is live. `POST /v1/work/{id}/autonomy` re-resolves and stores the policy, writes an `autonomy_changed` entry and delivers the new policy to the manager as a message (the manager's system prompt is frozen when its conversation resumes, so a policy change is never a relaunch flag). Questions already open stay open. Every question can be answered with **you decide**, which hands that one decision back to the manager.

## The ledger

`GET /v1/work/{id}/entries?after=ID&limit=N` returns the ledger oldest first as `{entries, last}`; pass `last` as `after` next time. Entries are never edited, except two timestamps: `delivered_at` (an entry addressed to a session reached it) and `resolved_at` (an open owner item was answered or withdrawn).

An entry has `id`, `at`, `kind`, `from_role` and `to_role` (`owner`, `manager`, `worker`, `system`), `title`, `class`, `body`, `reply_to`, `delivered_at`, `resolved_at` and a `data` object whose fields depend on the kind:

| Kind | From to | `data` and notes |
|---|---|---|
| `directive` | system or owner to manager | A message to the manager. The kickoff (`title` "Kickoff", first message; `body` is the whole brief), an owner message (`POST message`), a shape correction (`data.shape`), or the reminder to use `ask_owner` (system). |
| `checkpoint` | manager to owner | `data.checkpoint_kind`: `finding`, `hypothesis`, `risk` or `alternative`. `title` is the point, `body` the detail. |
| `decision` | manager to owner | `class`; `data.disposition` (`decide`, `inform`, `ask`), `data.result` (`proceed`, `ask`), `data.decision_kind` (`decision` or `direction`, the one-time challenge of your solution), `data.important`. Show `inform` and `ask`; `decide` is log only. |
| `owner_question` | manager to owner | **Open until `resolved_at`.** `data.questions`: a list of `{question, header?, options?: [{label, description?}], multi_select?}`; `data.context` (also `body`); `class`; `data.decision` and `reply_to` when it came from a decision. |
| `owner_answer` | owner to manager | `reply_to` is the question id. `data.answers` (map keyed by question text), or `data.text`, or `data.you_decide` true. `body` is the rendered text the manager receives. |
| `plan_revised` | manager to owner | `data.version`, `data.state` (`current` or `proposed`), `data.disposition`, `data.change_class`; `body` is the change note. |
| `approval_request` | manager to owner | **Open until `resolved_at`.** `data.kind` is `handoff` (approve the plan so it can be handed off) or `plan_revision` (approve a proposed revision), `data.version`. |
| `approval` | owner or system | `data.approved` (bool), `data.kind`, `data.version`, `data.reason` (for a rejection), `data.auto` (true when the policy needed no approval). Owner decisions are addressed to the manager. |
| `phase` | system or owner | A phase change (`data.from`, `data.to`, `title` is the new phase), a pause or resume (`data.paused`), or the item closing (`data.closed`). |
| `autonomy_changed` | owner to manager | `data.from`, `data.to`, `data.name`; `body` is the policy message the manager receives. |
| `progress` | system or owner | "Manager restarted" notices; "Started a session from the plan" (`data.session`, `data.plan_version`, `data.handoff_session`). |
| `stalled` | system to owner | The manager keeps stopping and could not be restarted. Raises a `notify` event. Not an open item. |
| `violation` | system to owner | The read-only manager changed its tracked files or HEAD; the scratch tree was reset. Raises a `notify` event. |

Reserved for the worker phase (not written yet): `consult`, `consult_answer`, `worker_idle`.

## Plans

`GET /v1/work/{id}/plans` lists every version, `.../plans/{version}` returns one: `{work_id, version, body, change_note, change_class, state, created_at}`. Versions only go up. `state` is `current` (what the work is following; exactly one), `proposed` (a revision waiting for your approval; at most one, and the current plan stays in force), `superseded` or `rejected`. The plan body is free text written for another AI agent, with no template. The plan lives only in the database, never in a worktree. A diff against any earlier version is the client's job.

The detail (`GET /v1/work/{id}`) carries `plan` (current) and `proposed_plan`.

## The manager's tools

The manager gets one MCP server, `aimessage-work`, launched as `aimessage work-mcp` (from `--mcp-config state/mcp-<session>.json`); it sits next to the global memory server. Calls are forwarded to `POST /v1/work/call` with the session id and a per-launch token (see below). The tools:

| Tool | Does |
|---|---|
| `get_work_state` | Objective, shape, phase, the policy in force (and as text), current and proposed plan, open items, the latest entries. |
| `post_checkpoint(kind, class?, title, body, important?)` | `kind` is `finding`, `hypothesis`, `risk`, `alternative`, `shape` (title is the shape), `decision` or `direction`. A decision or direction returns `proceed` or `ask` by the policy for its `class` (default `approach`, `scope` for a direction); on `ask` it is also recorded as an open question. |
| `ask_owner(questions, context, class?)` | **Asynchronous.** Records an open `owner_question` and returns at once with its id. The answer arrives later as a chat message to the manager, tagged with the ledger id. |
| `update_plan(body, change_note, change_class?)` | Writes the next plan version (the whole plan). The same text as the newest version is not a new version. Before handoff it is current; after handoff it is `proposed` when the class's disposition is `ask`. A new version supersedes a waiting proposal. Editing the plan while it awaits approval withdraws that request and returns to `planning`. |
| `submit_plan` | Declares the current plan ready. When `handoff` is `ask`: phase `awaiting_approval` and an `approval_request`. Otherwise: phase `ready` at once, with an `approval` entry marked `auto`. Idempotent. |

Every call is idempotent on the `idem_key` the MCP server sends (one key per call, reused when it retries), so a retry after a timeout cannot write twice. If the daemon cannot be reached the tool returns text starting `pending, retry` instead of an error. Tools are filtered by the calling session's role (the manager's list above; a worker's will differ).

## How the daemon drives it

An **orchestrator** runs one goroutine per open work item and reconciles it every 5 seconds, and sooner when something changes. Reconciling is idempotent and reads only the database and live session state, so a missed event costs at most 5 seconds. It does these things:

- **Delivers** every ledger entry addressed to the manager (the kickoff, your messages and answers, approvals and rejections, policy changes) as a chat message from `owner` or `system`. Each message carries the entry's id (`(ledger #N)`). An entry is marked `delivered_at` only once the agent has started answering the message; a message not acknowledged before the agent was relaunched is sent again, and a duplicate is harmless.
- **Kicks off** a new manager with the objective, attachment paths, start point, shape and policy.
- **After a daemon restart**, sends each live manager one short message that it was resumed, what is still open with you, and to continue if its last turn was cut off. The kickoff is not sent again.
- **Relaunches** a manager that exits: first by resuming its conversation, the next time on a fresh conversation (same session id, so cost keeps summing) whose first message is built from the objective, policy, current plan and a digest of the ledger. After four in a row it stops and writes a `stalled` entry.
- **Nudges** a manager that ended its turn on a question in chat text, once per message, to use `ask_owner`.
- **Pauses**: a paused work item delivers nothing and its manager's current turn is interrupted.

A manager is settled when its session status is waiting and no tool or background subagent is in flight, not when the chat is merely idle: a message sent mid-turn shares one result with the running turn, and a background subagent can finish after the parent's result.

## Safety of the manager

The manager launches with `--permission-mode dontAsk --permission-prompts none`, so nothing ever asks you; the write tools are disallowed; its tools are limited to reading, `Agent`, web access, the memory server and the work server (`mcp__aimessage-work__*`). Its Bash is sandboxed and guarded as for any read-only session. The tripwire resets the scratch tree and writes a `violation` entry if it ever changes. `claude_args` cannot loosen any of this. The work token is a random value per session, kept in memory and in `state/work-token-<session>` (mode 0600) so restarts keep working; it is passed in the environment (`AIMESSAGE_WORK_TOKEN`) and in the MCP config file, and is removed when the work item ends.

## Interim handoff

Until a worker is started by the work item itself, `POST /v1/work/{id}/handoff-session` starts an ordinary chat session in the same repository (role `quick`, its own branch and worktree, `work_id` set so its cost counts with the item) whose first message is the current plan with a short brief. It answers with the session row. It needs a plan; the plan does not have to be approved.

## Ending

`POST /v1/work/{id}/cancel` sets the phase to `cancelled`; `.../close` closes the item as it is. Both close the manager (and worker, later) session and force-remove the scratch worktree, withdraw what was waiting on you, and stop the orchestrator for that item. Cancelling or closing twice is fine. A closed item still answers `GET`, but any change answers `409`.

## API

All routes are in [`api/openapi.json`](../api/openapi.json). Errors are `{"error": ...}`; `404` for an unknown item, `409` for a closed one (and for a budget warning on create, see below), `400` for a bad request.

| Route | Does |
|---|---|
| `GET /v1/work?all=1` | `{work: [WorkSummary]}`: the open items (all with `all=1`), newest first. Each is the work row plus `needs_you` and `manager_status`. |
| `POST /v1/work` | Create. Body below. Answers a `WorkDetail`. `409` with `budget_warning` when over budget; send again with `confirm_budget: true`. |
| `GET /v1/work/policy` | `{default, classes, dispositions, presets: [{level, name, policy, groups}]}`. |
| `GET /v1/work/{id}` | `WorkDetail`, below. |
| `GET /v1/work/{id}/entries?after=&limit=` | `{entries, last}`. |
| `GET /v1/work/{id}/plans`, `.../plans/{version}` | `{plans}`; one plan. |
| `POST /v1/work/{id}/autonomy` | `{level}` 1 to 5. |
| `POST /v1/work/{id}/answer` | `{entry, answers? | text? | you_decide?}`. Answering twice is `400`. |
| `POST /v1/work/{id}/message` | `{text}` to the manager. |
| `POST /v1/work/{id}/shape` | `{shape}`: `solution`, `outcome`, `experiment`, `exploratory` or `""`. |
| `POST /v1/work/{id}/approve`, `.../reject` | `{version, reason?}`: the plan version an open `approval_request` names. Approving what is already approved is a no-op. |
| `POST /v1/work/{id}/pause`, `.../resume`, `.../cancel`, `.../close` | No body. |
| `POST /v1/work/{id}/handoff-session` | `{model?, effort?, confirm_budget?}`; answers a session row. |
| `POST /v1/work/call` | Tool forward for `aimessage work-mcp`; authenticated by session and token. Not for the app. |

Every route except `call` and the reads answers (or, for actions, returns) a `WorkDetail`.

`POST /v1/work` body: `{title?, repo, base?, branch?, objective, shape?, autonomy?, manager_model?, manager_effort?, attachments?, confirm_budget?}`. `repo` and `objective` are required. `autonomy` 0 or absent uses the `work_autonomy` setting. `base` (or `branch`, an alias) is where the manager's scratch checkout starts. Attachments are `{name, media_type, data (base64)}`, saved under `state/attachments/<work id>`; their paths are in the kickoff and the folder is readable by the manager.

`WorkDetail`: `{work, policy, groups, plan?, proposed_plan?, open_items, needs_you, sessions, cost}`. `work` is `{id, title, repo, base, objective, shape, autonomy, phase, paused, manager_session, worker_session, plan_version, approved_version, created_at, updated_at, closed}`. `policy` is `{level, name, gates: {class: {disposition, if_important?, note?}}, discovery, questions, plan_detail, supervision}`. `sessions` are session rows with the work item's id (the manager, and sessions started from the plan). `cost` is `{cost_micros?, cost, lower_bound?}` summed over those sessions at list price; `cost` reads `unavailable` when nothing was priced.

## Events

Every change publishes `{"type": "work", "data": {"id": WORK_ID}}` on `GET /v1/events`; refetch the item (and the ledger from your last cursor). Events can be missed, so refetch on reconnect. When a new question, approval request, stall or violation needs you, a `notify` event also fires with `{"id": WORK_ID, "work_id", "name": TITLE, "status": "waiting", "kind": "work", "entry": ENTRY_KIND, "entry_id"}`. The manager and worker sessions raise no `notify` events of their own; they still publish `session` events as usual, and their chat changes arrive as `chat` events.

## In the Mac app

Press `w` (or use the sidebar `+` menu, File, Plan Work, or the command palette) to open the Plan Work sheet: objective with attachments and an optional kind of work, repo, start point, autonomy, and agents. A work item is a row in the sidebar with its sessions nested under it; rows are ordered with the sessions, those that need you first, then those working, then the rest. Its page shows, top to bottom: what needs you, the phase stepper (cancelled and paused look different from the phases), the autonomy slider (live), the plan with a version menu and a line diff against any other version, a box to message the manager, the activity feed (filters for messages, checkpoints, decisions, plan revisions, phase and autonomy; decisions the manager made alone are hidden unless asked for) and the agents with their cost. A closed or cancelled item is read-only.

A question card is the same card as an agent's question in chat, with "You decide" next to Send. An approval card shows the plan version, the manager's change note, and a diff against what the plan replaces (the previous version for a handoff, the current plan for a proposed revision); Reject asks for a reason the manager reads. The dock badge and notifications count the open questions and approval requests of all work, with the texts "Needs your answer", "Plan needs approval", "Stalled" and "Read-only violation". Stalled and violation entries also show as a notice on the page until dismissed.

## Command line

`aimessage work new|ls|show|plan|answer|message|autonomy|approve|reject|cancel`; see [Command line](command-line.md). The settings `work_autonomy`, `work_manager_model`, `work_manager_effort`, `work_worker_model` and `work_worker_effort` set the defaults ([Settings](settings.md)).

## Not built yet

The worker session and the handoff gate that starts it, `consult_manager`, plan propagation to a worker, verification and completion, the manager's `answer_worker`, `instruct_worker`, `refresh_workspace` and `complete_work` tools, a loop guard and cost cap, and a bootstrap that also recovers a worker. The orchestrator, the ledger and the `worker_session` column are shaped for them.
