# Structured work

A commission is a small guild at work, and this is the page about how it runs. A planner (the master) investigates and writes the plan. Builders each make one scoped piece in their own worktree. Independent reviewers check every piece before it counts. You stay in charge: you set how involved to be, and you approve the plan and the finished work. The care is the point: plan first, keep each piece small, review everything, test what you build.

A **work item** (a commission in the Mac app) is how you hand an agent a piece of engineering that needs thinking before doing. You give an objective and set an **autonomy** slider. A read-only **manager** agent investigates the repository, keeps a living, versioned **plan**, and asks you only what it has to. When the plan is ready it is handed off. Everything that happens is written to the work item's **ledger**, which is what the app shows live and what survives a restart.

This page describes what exists now: hardening (loop guard, cost cap), planning with the manager, the ledger, the plan, autonomy, the **worker** that implements the plan and the manager's supervision of it. For a single quick change use a [quick errand](sessions.md#quick-mode) instead. The Mac app calls a work item a commission: see [In the Mac app](#in-the-mac-app). To follow one from start to finish, see [Getting started](getting-started.md). Commissions and errands can build on each other or relate: see [Linked work](links.md).

## The model

- A work item has a title, a repository, a start point (`base`), an objective, a `shape`, an `autonomy` level with its resolved `policy`, a `phase`, a manager session, and plan and ledger history. It is stored in the `work`, `work_plans` and `work_entries` tables.
- The **manager** is an ordinary Claude chat session with `role: "manager"`, `policy: "readonly"` and `work_id` set. It works in a detached **scratch worktree** of the repository at `base` (`.ro-<session id>` under the worktrees folder), under the same sandbox, guard hook and tripwire as any [read-only session](sessions.md#read-only-sessions). It cannot edit files, commit or prompt you; it reaches you only through its tools.
- **Phases**: `planning` (the manager investigates and revises the plan), `awaiting_approval` (it submitted the plan and the policy wants you to approve the handoff), `ready` (the plan is approved and handed off; the daemon starts the worker, normally within a few seconds), `implementing` (the worker is working), `verifying` (the worker reported done, or its pull request ended, and the manager checks the result), `done` (the master's `complete_work`: the draft pull request is being opened), `cancelled`, and the pull request phases `pr_open`, `draft_ready` and `in_review`, which follow `done` while the pull request is open. `tweaking` is the pull request phase of a [tweak round](#tweak-rounds). `paused` is a separate flag (`work.paused`) that keeps the phase.
- The **worker** is an ordinary Claude chat session with `role: "worker"` and `work_id` set, in its own worktree and `agent/<slug>-<hex>` branch cut from the work's start point, like any session (see [The worker](#the-worker)).
- **Needs you** is computed, never stored: the open `owner_question` and `approval_request` entries (`open_items`, counted in `needs_you`).

### Several projects

In the Mac app, **Also change** next to the project in the start box (Home and the New commission sheet) adds the other projects. The work list shows every project of a commission joined with " + ". The Deliverables section has one block for each project (its own description, Next step and Mend), headed "Projects: A + B", and its Ready, Merge and Mend act on that project's pull request. A commission in one project looks as before.

One commission can change several projects at once, for example a change to the Mac app that the iPhone app and the cloud service then use. You pick the projects when you start it: the first is the **main project** (`repo` and `base`, as for any commission) and the others are its **extra projects** (`extra_repos`, each with its own `base`). A commission in one project works exactly as before.

- Each project must be a known project, named once, and not the main one again; anything else is a `400` and nothing is created. Each extra project records the [rubrics](factory.md#one-rubric-per-request) of its own shared settings when the commission is created.
- The master gets a read-only scratch checkout in every project, each at its start point. Its kickoff and its prompt name every project, and say that every piece names its project, that a piece's scope is relative to its project, that `depends_on` across projects only orders the building (a builder cannot build against another project's unmerged code, but can read it with `git -C <folder> show <branch>:<file>`), and that the plan states the contracts between the projects and which change must land first.
- `get_work_state` lists the projects under `repos` (`repo`, `base`, `main`, and `scratch`, the master's folder there). `refresh_workspace` takes `repo` to refresh one project's scratch folder.
- Pieces of the plan graph name their project in `repo` (see [Pieces](factory.md#pieces)). Scopes conflict only between pieces of the same project.
- Every project has its own integration branch, all with one name. The main project's branch is made when building starts, and an extra project's once a piece of the graph changes it; a project no piece changes gets none. The master can read each project's integration worktree. Each extra project's integration worktree is named for the project, so two projects whose folders share a name do not meet.
- A piece's builder works in the piece's project, on a branch cut from that project's integration branch, and the piece is merged there. Its builder prompt says which project it is in, and that a dependency in another project is merged into that project's branch, not into its own. Its reviewer reads a checkout of the piece's project, its rubric checks run there, and its review request and prompts use that project's rubrics.
- The whole change has one reviewer. It gets a checkout of each project with a merged piece, each at that project's integration tip, and each is refreshed before a round. It sees the projects that had merged pieces when it started; a project whose first piece lands later is covered once a new plan replaces the reviewer. A project's tip is the newest merge of one of its pieces: `piece_merged` carries the piece's project in `data.repo` (empty, or missing on older entries, for the main one). The review is of the combination of every project's tip, so a merge in any project asks for a new one. The rubric checks of the whole change run on each project's tip with that project's rubrics, and a failed check in any project asks for changes (with several projects, each result names its project). The request lists each project's commit in `data.tips` (`[{repo, tip}]`), and each `checks_run` entry names its project in `data.repo`.
- `complete_work` opens one draft pull request in each project that has a merged piece, from that project's integration branch. A project with no merged piece gets none, the main one included: its integration worktree is removed and its branch is deleted when it holds no commits, and the commission does not wait for it. The ship gate waits until every project with merged pieces has its pull request. Each body covers only its own project's pieces and ends with a "Pull requests of this change" section that lists every pull request, marks the reader's own "(this one)", and says the merge order: which to merge first when pieces of one project depend on pieces of another, to merge them together when the dependencies go both ways, or that any order will do. The main project's `deliverable` entry keeps its idempotency key (`deliverable:pr:<id>`); an extra project's is `deliverable:pr:<id>:<project>`, and its `data.repo` names the project.
- Each pull request has its own phase, recorded as a `pr_phase` entry (`data.repo`, `data.phase`). The commission's phase is the least advanced phase among the open ones (`pr_open`, then `draft_ready`, then `in_review`). Once every pull request has ended it is `merged` if all of them merged, and `not_merged` otherwise. The commission stays open until the last one ends; the master is told of each one that ends before that.
- Mark ready, merge, cancel a waiting merge and Mend act on one pull request, named by the `repo` query (the project's name; empty or absent means the main project). An unknown project is a `400`. Merging still needs that pull request in review, so one project's pull request can be merged while the other is still a draft. The watcher polls every open pull request, and each push, CI result and comment it reports names its project. The auto-Mend limit counts per pull request.
- Cancelling removes every builder, reviewer and integration worktree in every project, and deletes the branches that hold no commits in each.
- Overlap with other work is compared project by project: another commission or errand in an extra project overlaps only where it meets this commission's pieces or changes in that project. In what `related_work` and the "Overlapping work" notices show, each path of a commission across projects is named `<project>:/<path>`.
- Cloud sync, analytics, bugs, to-dos and links stay on the main project. Cloud sync publishes one pull request: the main project's, or the first one opened when the main project has none, with that pull request's own checks, draft flag, waiting merge and Mend run. The phone's pull request actions act on that same pull request.

Shapes (what kind of objective this is) are the manager's to decide: it records the one it chose with a `shape` checkpoint, and you cannot set or correct it. Until it does, `shape` is empty. The shapes: `solution` (you know the solution; the manager plans it faithfully and flags real problems with evidence), `outcome` (you know the outcome, the approach is open), `experiment` (the point is to learn; the branch is disposable), `exploratory` (you do not yet know what you want; the manager first posts an options brief and gets a direction).

## Autonomy

The **How involved** slider has nine positions (presets): 1 Free rein, 2 Hands off, 3 Light touch, 4 Plan check, 5 Balanced (the default), 6 Careful, 7 Close, 8 Very close, 9 Strict. Each preset sets eight **dials**, each 1 (loosest) to 5 (strictest), and the policy is resolved from the dials. Code review and testing are always at 5, the strictest, for every job; the other six you can fine-tune (in the Mac app under **Fine-tune**, below the slider). The policy is then **custom**, shown as "Custom (from <preset>)", and the work item keeps the level it was tuned from.

| Dial (`id`) | What it sets |
|---|---|
| Discovery (`discovery`) | How much the planner investigates before it plans (text in its prompt). |
| Requirements gathering (`requirements`) | How much it asks you about what you want: the `assumption` gate and its question posture. At 5 the acceptance criteria are signed off by you. |
| Planner freedom (`planner_freedom`) | What it decides alone: the `approach`, `handoff`, `plan_revision` and `scope` gates. |
| Plan detail (`plan_detail`) | How much detail the plan gives the builders (text). |
| Supervision (`supervision`) | How closely it follows the builders' work (text). |
| Answering builders' questions (`consult_rights`) | What it may answer alone when a builder or reviewer consults it (see [Gated answers](#gated-answers)). |
| Code review (`code_review`) | How strict the independent review is. Always 5 (very strict); not a setting. |
| Testing (`test_level`) | How much automated testing the builders must add. Always 5 (thorough); not a setting. |

The presets, in that order: 1 `1,1,1,1,1,3,5,5`; 2 `1,1,2,1,2,3,5,5`; 3 `2,2,2,2,2,3,5,5`; 4 `2,2,3,3,3,3,5,5`; 5 `3,3,4,3,3,3,5,5`; 6 `4,4,4,4,4,3,5,5`; 7 `5,4,5,5,4,3,5,5`; 8 `5,5,5,5,4,3,5,5`; 9 `5,5,5,5,5,3,5,5`. Every preset leaves answering builders' questions at 3, and has code review and testing at 5. A value sent for code review or testing (by the API or an older app) is ignored, so it never makes a job custom.

The gates the presets resolve to, for each decision class:

| Decision class | 1 | 2 | 3 | 4 | 5 | 6 | 7 | 8 | 9 |
|---|---|---|---|---|---|---|---|---|---|
| `approach` (ways to the same outcome) | decide | decide | decide | decide | inform | inform | ask | ask | ask |
| `assumption` (about what you want) | decide | decide | inform | inform | inform, **ask if important** | ask | ask | ask | ask |
| `handoff` (approving the plan) | inform | inform | inform | ask | ask | ask | ask | ask | ask |
| `plan_revision` (same outcome and scope, after handoff) | decide | inform | inform | inform | inform | inform | ask | ask | ask |
| `scope` (scope or direction change, challenging the objective) | inform | ask | ask | ask | ask | ask | ask | ask | ask |
| `risky` (irreversible, destructive, external, costly) | ask | ask | ask | ask | ask | ask | ask | ask | ask |

Planner freedom 1 to 5 sets approach / handoff / plan_revision / scope to decide/inform/decide/inform, decide/inform/inform/ask, decide/ask/inform/ask, inform/ask/inform/ask and ask/ask/ask/ask. Requirements 1 to 5 sets the assumption gate to decide, inform, inform (ask if important), ask, and ask (every non-trivial assumption). `risky` always asks, whatever the dials.

`decide` acts and only logs; `inform` acts and posts a checkpoint; `ask` waits for you. Discovery, requirements, plan detail and supervision are also rendered as text into the planner's prompt, and the prompt lists all eight dials with their levels, so the planner writes acceptance criteria that match the testing level. `GET /v1/work/policy` returns the presets (each with its resolved policy, dials and the three display groups "decides alone", "decides and tells you", "asks first") and the six dials you can fine-tune with the label and description of their five levels, so a client draws everything from the daemon and duplicates nothing. Code review and testing are left out of that list.

**Quality bar.** Code review and testing set the review items of every piece and of the whole-change review, on top of the rubric (only the shipped item ids are touched; a custom rubric's own items are never removed), and a "Quality bar for this job" section in the builders', the worker's and the reviewers' instructions. Every job runs at 5 and 5; the lower levels only apply to jobs closed before the bar was pinned:

- Code review 1 drops `no_unrelated_changes` and `error_handling`, and the review reports only what breaks correctness, safety or the acceptance criteria; 2 keeps them optional and skips style nits; 3 is the rubric as it is; 4 makes both required; 5 also adds the required item `code_quality` and reports minor findings.
- Testing 1 drops `tests_cover_change` (the build and the existing tests must still pass); 2 makes it optional; 3 is the rubric as it is; 4 adds the required item `tests_edge_cases`; 5 also adds `tests_regression`.

Enforced by the daemon, not by the prompt: a `decision` checkpoint answers `proceed` or `ask` by the policy (on `ask` it becomes a question for you); `submit_plan` waits for your approval exactly when `handoff` is `ask`; after handoff a plan revision whose class is `ask` is stored as `proposed` and is not current until you approve it. `change_class` is self-reported by the manager, so show the diff.

The slider and every dial are live. `POST /v1/work/{id}/autonomy` re-resolves and stores the policy, writes an `autonomy_changed` entry and delivers the new policy to the manager as a message (the manager's system prompt is frozen when its conversation resumes, so a policy change is never a relaunch flag). Code review and testing stay at 5 whatever is sent. When the daemon starts, it raises code review and testing to 5 on every open job stored lower, once: it writes an `autonomy_changed` entry from the system, and every builder at work on a piece (or the single worker) gets a "Quality bar changed" message with the new standard. Reviewers need none, because each review round is built from the policy in force. Questions already open stay open. Every question can be answered with **you decide**, which hands that one decision back to the manager.

### Dial experiment

Running Discovery and Plan detail at the strictest costs more planning (on one owner's history, a median of $0.73 at Discovery 1 against $3.46 at 5), and nothing yet shows it pays back in cheaper building and review. The `work_dial_experiment` setting (0, off, by default) randomises that share of new commissions into one of two arms, balanced within each slider position: `max` sets Discovery and Plan detail to 5, `preset` keeps the slider's values. A request that sets either dial is the owner's choice and is never randomised (it is marked `owner`). The arm is stored in the policy as `experiment`, shown by `guild work show` and `GET /v1/work/{id}`, and sent in the commission's cost record with both dial values, so the Guild cloud can compare the whole cost and time of the two arms. The dials stay yours to change, on the Mac and with `guild work autonomy`, until that comparison shows a saving.

## The ledger

`GET /v1/work/{id}/entries?after=ID&limit=N` returns the ledger oldest first as `{entries, last}`; pass `last` as `after` next time. Entries are never edited, except two timestamps: `delivered_at` (an entry addressed to a session reached it) and `resolved_at` (an open owner item was answered or withdrawn).

An entry has `id`, `at`, `kind`, `from_role` and `to_role` (`owner`, `manager`, `worker`, `system`), `title`, `class`, `body`, `reply_to`, `delivered_at`, `resolved_at` and a `data` object whose fields depend on the kind:

| Kind | From to | `data` and notes |
|---|---|---|
| `directive` | system or owner to manager | A message to the manager. The kickoff (`title` "Kickoff", first message; `body` is the whole brief), an owner message (`POST message`), a shape correction (`data.shape`, from older jobs: the owner can no longer set the shape), or the reminder to use `ask_owner` (system). |
| `checkpoint` | manager to owner | `data.checkpoint_kind`: `finding`, `hypothesis`, `risk` or `alternative`. `title` is the point, `body` the detail. |
| `decision` | manager to owner | `class`; `data.disposition` (`decide`, `inform`, `ask`), `data.result` (`proceed`, `ask`), `data.decision_kind` (`decision` or `direction`, the one-time challenge of your solution), `data.important`. Show `inform` and `ask`; `decide` is log only. |
| `owner_question` | manager to owner | **Open until `resolved_at`.** `data.questions`: a list of `{question, header?, options?: [{label, description?}], multi_select?}`; `data.context` (also `body`); `class`; `data.decision` and `reply_to` when it came from a decision. |
| `owner_answer` | owner to manager | `reply_to` is the question id. `data.answers` (map keyed by question text), or `data.text`, or `data.you_decide` true. `body` is the rendered text the manager receives. |
| `plan_revised` | manager to owner | `data.version`, `data.state` (`current` or `proposed`), `data.disposition`, `data.change_class`; `body` is the change note. |
| `approval_request` | manager or system to owner | **Open until `resolved_at`.** `data.kind` is `handoff` (approve the plan so it can be handed off), `plan_revision` (approve a proposed revision) or `budget` (the monthly budget warning is active, so the worker was not started; `data.warning` says why, `data.version` is the approved plan version, from `system`). Approving a `budget` request lets the worker start; rejecting it pauses the work. Answer all of them with `approve` or `reject` and `data.version`. |
| `approval` | owner or system | `data.approved` (bool), `data.kind`, `data.version`, `data.reason` (for a rejection), `data.auto` (true when the policy needed no approval). Owner decisions are addressed to the manager, except a budget decision (addressed to `system`). |
| `phase` | system or owner | A phase change (`data.from`, `data.to`, `title` is the new phase), a pause or resume (`data.paused`), or the item closing (`data.closed`). |
| `autonomy_changed` | owner to manager | `data.from`, `data.to`, `data.name`, `data.custom`, `data.dials`, `data.changed` (the dial ids that changed); `body` is the policy message the manager receives. |
| `progress` | system, owner or worker | "Manager restarted" and "Worker restarted" notices; "Worker started" (system to owner: `data.session`, `data.plan_version`, `data.branch`, `data.worktree`); "Started a session from the plan" (`data.session`, `data.plan_version`, `data.handoff_session`); a worker's `report_progress` (worker to manager: `data.milestone`, `data.summary`); the worker's `report_done` (worker to manager: `data.done` true, `data.summary`, `data.verification`); the end of the worker's pull request (system to manager: `data.pr_ended` true, `data.prs`). |
| `consult` | worker to manager | A question from the worker. `body` and `data.question`, `data.kind` (`ambiguity`, `wrong_assumption`, `plan_gap`, `improvement`, `blocker`, `approach_change`), `data.context`. Not an owner item. **Open** (see `open_consults` in the detail) until a `consult_answer` replies to it. `resolved_at` means the worker's wait ended, in-band or by timeout. |
| `consult_answer` | manager to worker | `reply_to` is the consult. `body` is the answer. Delivered in-band as the worker's tool result or as a message, never both: `delivered_at` is set either way. |
| `worker_idle` | system to manager | The worker ended a turn without reporting done and without a consult waiting; once per worker turn (`data.message` is the turn's last assistant message id). The manager decides: instruct the worker or complete the work. |
| `stalled` | system to owner | The manager or the worker keeps stopping and could not be restarted; the worker could not be started; or the manager ended two turns without answering a consult (`data.consult`). Raises a `notify` event. Not an open item. |
| `checkpoint` with `data.completion` true | manager to owner | The manager's report when it completed the work (`complete_work`). Raises a `notify` event. |
| `violation` | system to owner | The read-only manager changed its tracked files or HEAD; the scratch tree was reset. Raises a `notify` event. |
| `session_started` | system to owner | The planner or the single worker started: `data.session`, `data.role` (`manager` or `worker`), `data.model`, `data.effort`, `data.tool`. Written once per session (idempotency key `sessionstarted:<session>`), when the daemon creates the planner, when a reconcile creates a planner that was never created, and when the worker starts. Builders and reviewers have `piece_started` and `review_started` instead. It keeps a session's model in the ledger after the session itself is deleted. Never delivered to an agent and not in the chat. |
| `model_changed` | system to owner | The owner switched the planner to another Claude model on its own conversation (`POST /v1/sessions/{id}/model`): `data.session`, `data.role` (`manager`), `data.from` (empty when the planner ran on the default) and `data.to`. One entry per switch; the planner's `session_started` is not rewritten, so analytics keeps the model it started on. Never delivered to an agent and not in the chat. |
| `session_relaunched` | system to owner | One attempt to relaunch a session: `data.session`, `data.role` (`manager`, `worker` or `reviewer`), `data.how` (`resume`, on its own conversation, or `restart`, on a fresh one), `data.reason` (`exited`, the process ended, or `owner`, the owner asked for a restart), `data.ok`, and `data.error` (also `body`) when the attempt failed. Never delivered to an agent and not in the chat. |
| `tweak_started` | system to manager | A [tweak round](#tweak-rounds) started: `data.round` (1 for the first), `data.version` (the plan version handed off). |
| `tweak_synced` | system to owner | The round's integration branch was brought up to date with the pull request's branch (fast-forward only): `data.round`, `data.sha`. |
| `tweak_finished` | system to owner | The round was pushed to the pull request: `data.round`, `data.version`, `data.number` (the pull request), `data.sha`. |
| `links_suggested` | system | What the cheap model suggested the new commission links to ([Linked work](links.md#suggestions)), written once when it answers: `title` "Suggested related work: N", "No related work found" or "Could not suggest related work"; `data.model`, `data.links` (the ids of the suggested links it saved), and `data.failed` true with `data.error` when it could not. Not written when the project has no other commission or errand to compare with (the model is not asked), or when the daemon quit first. Addressed to nobody: never delivered to an agent. |

Every work tool call a job's agent makes (the MCP tools above and below) is also recorded, outside the ledger, in the table `work_tool_calls`: `work_id`, `session_id`, `role`, `piece_id` (the piece a builder or reviewer serves; empty for the planner), `name`, `at` (unix ms), `duration_ms` (for `consult_manager`, the wait for the answer), `ok`, `error` (at most 500 characters), `args_bytes` (the size of the arguments' JSON; their contents are not kept) and the caller's `idem_key`. Calls the session may not make, and calls from a builder or reviewer that no longer serves anything, are recorded too, with `ok` false. Recording never fails or changes a call. The rows go with their work item. Together with the ledger, the sessions' events and their usage they make the job's event stream ([Analytics](analytics.md)).

Two more things are open owner items. A `plan_revision` approval request (above). And an `owner_question` with `data.kind` `session_closed` (`data.role`, `data.session`): "A session was closed. Resume, restart it, or close the work?", raised when the manager or worker session was closed by hand (the work is paused meanwhile). Its options are Resume, Restart the session and Close the work. Answering it through `POST /v1/work/{id}/answer` with text containing "restart" or "close" does that, anything else resumes; `resume`, `restart` and `close` resolve it too. It never reaches the manager. An `ask_owner` question may carry `data.consult`, the id of the worker's consult the manager is passing up.

## Plans

`GET /v1/work/{id}/plans` lists every version, `.../plans/{version}` returns one: `{work_id, version, body, change_note, change_class, state, created_at}`. Versions only go up. `state` is `current` (what the work is following; exactly one), `proposed` (a revision waiting for your approval; at most one, and the current plan stays in force), `superseded` or `rejected`. The plan body is free text written for another AI agent, with no template. The plan lives only in the database, never in a worktree. A diff against any earlier version is the client's job.

The detail (`GET /v1/work/{id}`) carries `plan` (current) and `proposed_plan`.

## The manager's tools

The manager gets one MCP server, `guild-work`, launched as `guild work-mcp` (from `--mcp-config state/mcp-<session>.json`); it sits next to the global memory server. Calls are forwarded to `POST /v1/work/call` with the session id and a per-launch token (see below). The tools:

| Tool | Does |
|---|---|
| `get_work_state` | Objective, shape, phase, the policy in force (and as text), current and proposed plan, open items, the latest entries. A commission across [several projects](#several-projects) also gets `repos`. |
| `related_work` | Read-only. The other open commissions and running errands in the same repo (in every project of a commission across [several projects](#several-projects)) (purpose, phase, plan excerpt, declared scopes, changed files) and where they overlap this work item; and `linked`, the commissions and errands [linked](links.md) to it, finished ones included: for each the link (`link_id`, `kind`, `state`, `direction`: `builds_on`, `built_on_by` or `related_to`), `item_kind`, `item_id`, `title`, `status`, `summary` (its objective or prompt), `pr_url` and, for a commission, `plan_excerpt`. When the links cannot be read, `linked` is empty and `linked_error` says why; the rest still comes back. |
| `post_checkpoint(kind, class?, title, body, important?)` | `kind` is `finding`, `hypothesis`, `risk`, `alternative`, `shape` (title is the shape), `decision` or `direction`. A decision or direction returns `proceed` or `ask` by the policy for its `class` (default `approach`, `scope` for a direction); on `ask` it is also recorded as an open question. |
| `ask_owner(questions, context, class?, consult_id?)` | **Asynchronous.** Records an open `owner_question` and returns at once with its id. The answer arrives later as a chat message to the manager, tagged with the ledger id. |
| `update_plan(body, change_note, change_class?)` | Writes the next plan version (the whole plan). The same text as the newest version is not a new version. Before handoff it is current; after handoff it is `proposed` when the class's disposition is `ask`. A new version supersedes a waiting proposal. Editing the plan while it awaits approval withdraws that request and returns to `planning`. |
| `request_errand(prompt, reason, title?)` | **Asynchronous.** Asks you to start an errand (one agent, working at once on its own) for side work that is not part of the plan: an `approval_request` entry with `data.kind` `errand` (`title`, `prompt`, `reason`; `data.version` is -1 so plan and cost cap decisions never match it). Nothing starts until you decide with `POST /v1/work/{id}/errand-requests/{entry}` (`approve`, `reason`). Approving starts a quick errand in the commission's repo on its base branch, on the `work_worker_model`, links it to the commission as related work, and tells the master its session in an `approval` entry; declining tells the master why. The errand is not an agent of the commission: the master does not supervise it. If it cannot start, the request stays open. |
| `reply_owner(text, reply_to?)` | Answers a message the owner sent in the chat, like a chat message. Writes a `planner_reply` entry (manager to owner, `reply_to` the ledger id of the owner's message) and returns `{status: "sent", entry}`. It reaches the owner only, never a session, and changes nothing else. See [Chatting with the planner](#chatting-with-the-master). |
| `answer_worker(consult_id, answer)` | Answers a consult. The only way an answer reaches the worker. |
| `instruct_worker(message)` | Sends the worker instructions (after it went idle, or after verifying). From `verifying` it moves the work back to `implementing`. |
| `refresh_workspace(ref?, piece?, repo?)` | Checks the worker branch tip (or `ref`) out into your scratch tree via the daemon; see [refresh_workspace](#refresh_workspace). |
| `complete_work(report, type, type_reason?)` | Phase `done`; `type` (feature, fix, improvement, maintenance or investigation) is required, see [Request type](factory.md#request-type). The report goes to the owner as a checkpoint with `data.completion`; both sessions are closed. In a tweak round it pushes the round to the open pull request instead (see [Tweak rounds](#tweak-rounds)). |
| `submit_plan` | Declares the current plan ready. When `handoff` is `ask`: phase `awaiting_approval` and an `approval_request`. Otherwise: phase `ready` at once, with an `approval` entry marked `auto`. Idempotent. In a pull request phase it starts a [tweak round](#tweak-rounds) instead. |
| `update_plan`, `submit_plan_graph` | In a pull request phase they work as before, and `submit_plan` is the only call that starts a tweak round. |

Every call is idempotent on the `idem_key` the MCP server sends (one key per call, reused when it retries), so a retry after a timeout cannot write twice. If the daemon cannot be reached the tool returns text starting `pending, retry` instead of an error. Tools are filtered by the calling session's role: the manager's list above, and the worker's, below. The worker has no tool that reaches the owner, and the daemon refuses every manager tool when a worker calls it.

## Chatting with the master

The planner's own chat text reaches nobody; it talks to you through tools. You can write to it at any time with `POST /v1/work/{id}/message` (`guild work message WORK TEXT`): to change your mind about the design or add requirements. Your message is a `directive` entry delivered to the planner as `[from owner] ... (ledger #N)`. The planner is told to answer with `reply_owner(text, reply_to=N)` (short and plain) and still to act through the tools: a change to what is built goes through `update_plan` with the right `change_class`, so the autonomy policy decides whether you must approve it; a decision through `post_checkpoint`; a question through `ask_owner`. A plan change is never only in a reply.

`GET /v1/work/{id}/chat` (`guild work chat WORK [--json]`) is the conversation, oldest first, a read model over the ledger: `{messages, unread, last_read}`. Each message is `{id, at, from, kind, title?, text, reply_to?, question_id?, open?, questions?}`:

| Ledger entry | `from` | `kind` | Notes |
|---|---|---|---|
| your `directive` | `you` | `message` | Shape corrections and mirrored builder messages are not shown. |
| `planner_reply` | `planner` | `reply` | `reply_to` is your message's id. |
| `owner_question` | `planner` | `question` | `question_id` is the entry id (answer it with `POST .../answer`), `open` while unanswered, `text` the questions as plain text, `questions` the raw payload. |
| `owner_answer` | `you` | `answer` | `reply_to` is the question. |
| manager `checkpoint` and `decision` | `planner` | `update` | `title` and `text`. |

`unread` counts the planner's items (reply, question, update) with an id above `last_read`. The marker is stored per work item; `POST /v1/work/{id}/chat/read` `{up_to}` moves it forward (never back) and answers the new view. `WorkDetail` and the items of `GET /v1/work` carry `chat_unread` for a badge.

## The worker

When the work item reaches `ready` (you approved the plan, or the policy's `handoff` is not `ask`) the orchestrator starts the worker itself. The worker is claimed under the work item's lock, so two triggers (your approval and a reconcile, say) start exactly one; the claim records `worker_session` and moves the phase to `implementing`, and the session is then created (a crash in between is repaired by the next reconcile). If a budget warning is active at that moment the worker is **not** started: an open `approval_request` of kind `budget` is raised instead, and the worker starts once you approve it (rejecting it pauses the work). A budget you approved is not asked again.

The worker is a chat session in its own worktree and branch (`agent/<slug>-<hex>`, from the work's start point), with the model and effort of the `work_worker_model` and `work_worker_effort` settings. Its system prompt says: the plan is the source of truth (the plan text is in the prompt, but the prompt is frozen on resume, so it calls `get_plan` after a compaction and when told the plan changed); do not redo discovery; make ordinary engineering decisions alone; run the tests and iterate to the acceptance criteria; send everything ambiguous, blocked or not covered by the plan to the manager; never try to reach you (it has no question tool). It runs in the usual permission mode with the work and memory tools pre-allowed. The manager's `--add-dir` gains the worker's worktree, which takes effect when the manager is next launched; meanwhile it is told the path and to use read-only `git -C <path> diff` and `log`. The manager's sandbox cannot write there.

| Worker tool | Does |
|---|---|
| `get_plan` | The current plan. A proposed revision waiting for you is never shown. |
| `consult_manager(kind, question, context?)` | See below. `kind` is `ambiguity`, `wrong_assumption`, `plan_gap`, `improvement`, `blocker` or `approach_change`. |
| `report_progress(milestone, summary?)` | A milestone, delivered to the manager. |
| `report_done(summary, verification?)` | Phase `verifying`; the manager is asked to verify against the acceptance criteria. |

### Consults

`consult_manager` writes a `consult` entry (idempotent on a key made from the call's arguments, so repeating the same call after "pending, retry" or a daemon restart finds the same consult) and delivers it to the manager as a message tagged with the entry id (`Consult #N from the worker`). It then waits up to about 95 seconds for the manager's `answer_worker`.

- **In time**: the answer is the tool result. It is marked delivered in the same database transaction that ends the wait, so it is never also sent as a message.
- **Too slow**: the tool returns `pending: continue with work that does not depend on this, or end your turn; the answer will arrive as a message`, the wait is ended, and when the answer comes the orchestrator sends it to the worker as one message from the manager. The ledger decides which of the two happens: a single claim, whichever way the race between the answer and the timeout goes, and also across a daemon restart (a wait that has no live caller any more is ended by the orchestrator before it sends the answer).
- **Gated**: see [Gated answers](#gated-answers): code decides whether the answer is delivered at once, delivered with a note to you, or held until you answer.
- **Prose**: a manager that answers in chat text instead of `answer_worker` gets one reminder; if its next turn ends the same way the work gets a `stalled` entry and you are notified. A consult the manager cannot decide within its authority becomes an `ask_owner` question (with `consult_id`), and counts as handled while you have it open.

### Gated answers

`answer_worker(consult_id, answer, class, facts)` carries two more required arguments, and **code**, not the planner, decides what happens to the answer:

- `class` is the [decision class](#autonomy) the question falls under (`approach`, `assumption`, `scope`, `risky`, ...), or `none` for a pure fact lookup.
- `facts` states the yes or no facts of the work item's **question rubric** (`work_question_rubric`, recorded when the request was created; shipped: `changes_acceptance_or_scope`, `irreversible_or_external`, `security_relevant`, `adds_cost` and `owner_preference_only`). Every one must be given.

The facts **force** the class as the rubric says. Shipped: `irreversible_or_external` or `security_relevant` makes it `risky`; `changes_acceptance_or_scope` makes it `scope`; a `none` lookup with any fact true becomes an `approach` (or an `assumption` when `owner_preference_only` is true). Any true fact makes the decision **important** (a fact is important or not in the rubric). The tool schema, its description and the planner prompt list the facts of the request's rubric; see [Rubrics are settings](factory.md#rubrics-are-settings). The work item's autonomy policy then gives the disposition for the class and importance:

- **decide**: the answer is delivered and logged.
- **inform**: the answer is delivered, and you get a checkpoint saying what was decided.
- **ask**: the answer is **held** as the planner's recommendation and an `owner_question` is raised for you automatically (the question, the builder's context and the recommended answer, linked by `data.consult`). The builder keeps waiting. When you answer, the daemon tells the planner, who calls `answer_worker` again; that call is delivered because your answer is on record.

The disposition comes from the policy's **consult gates**, set by the `consult_rights` dial: 1 decides everything but `risky`; 2 informs, and asks about `scope` and `risky`; 3 (every preset) uses the planner's own gates, as above; 4 informs about `approach` and `plan_revision` and asks about the rest; 5 asks about every class. A policy stored before the dials existed uses the planner's own gates.

`class: none` with no true fact always delivers. The `consult_answer` entry stores `{class, effective_class, facts, important, disposition, held, owner_question}`, and a held consult writes a `consult_held` entry. `ask_owner(consult_id)` stays as a manual path. A consult held for you is not nagged about. Reviewers' questions use the same path.

### Questions

Every consult is durable, so there is a log of what builders and reviewers asked the planner and what became of each question. It is a read model over the ledger; nothing extra is stored.

- `GET /v1/work/{id}/questions` (oldest first) and `GET /v1/work/questions?limit=N` (all requests, newest first; default 200, 1 to 1000) answer `{questions, summary}`. A question is `{id, work_id, work_title, piece?, asker_role (builder, worker or reviewer), asker_session, asker_model, kind, question, context?, asked_at, answer?, answered_at?, wait_seconds, class, effective_class, facts, disposition, held, went_to_owner, owner_question?, owner_answer?, delivered (in_band or message), status}`. `status` is `waiting` (not answered), `with_owner` (put to you) or `answered`. The summary is `{asked, answered_alone, answered_and_told, sent_to_owner, waiting, median_wait_seconds}`.
- `guild work questions [WORK]` prints them; see [Command line](command-line.md).
- In the Mac app, the **Questions** link on the request page (with the count) opens them in the page's side panel: who asked, the question and what the planner did ("Answered", "Answered and told you", "Asked you" or "Waiting"), with the answer on expand. Analytics has a **Questions** tab for all requests, with the counts and the typical wait.

### Plan changes during implementation

`update_plan` after handoff uses its `change_class`. When the class's disposition is `ask`, the version is `proposed`, you get an `approval_request`, and the worker is **not** told until you approve; a rejection tells the manager your reason and the worker never hears of it. Otherwise (`decide` or `inform`) the version is current at once, `approved_version` moves to it, and the worker gets a message, `Plan version N: <change note>. Call get_plan ...`. The worker is never told about autonomy changes.

### Idle, done and verification

When the worker's session is settled (waiting, nothing running, as for the manager), with no consult waiting and no `report_done` since its last prompt, the orchestrator writes a `worker_idle` entry to the manager, once for each worker turn. `report_done` moves the phase to `verifying` and messages the manager. The manager then sends the worker back with `instruct_worker` (phase `implementing` again) or calls `complete_work`: phase `done`, the report posted to you, both sessions closed by the normal close path and the work item closed. The worker's branch and pull request are left for you to review and merge; the worktree is removed unless it holds uncommitted work.

### Restarts, exits and closed sessions

After a daemon restart a restored worker gets one "resumed" message (open consults, the plan version, and "continue" if its turn was cut off). A worker that exits is resumed once, then relaunched fresh on the same session id (so cost keeps summing) with a prompt built from the plan, a digest of the ledger and the branch's `git log` and diff summary. A session that was **closed** is never treated as a crash. Closing the manager or the worker by hand pauses the work and raises the "A session was closed" item above; `POST /v1/work/{id}/resume` reopens a closed session, `POST /v1/work/{id}/restart` (`{role}`) relaunches the manager or worker fresh from the plan and the ledger.

When the worker's pull request is merged or closed, the session is **not** auto-closed (as an ordinary session would be): the work item records a `progress` entry with `data.pr_ended`, moves `implementing` to `verifying` and tells the manager, who verifies and completes. Sessions of a work item are closed only by the work item.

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

The manager launches with `--permission-mode dontAsk --permission-prompts none`, so nothing ever asks you; the write tools are disallowed; its tools are limited to reading, `Agent`, web access, the memory server and the work server (`mcp__guild-work__*`). Its Bash is sandboxed and guarded as for any read-only session. The tripwire resets the scratch tree and writes a `violation` entry if it ever changes. `claude_args` cannot loosen any of this. The work token is a random value per session, kept in memory and in `state/work-token-<session>` (mode 0600) so restarts keep working; it is passed in the environment (`GUILD_WORK_TOKEN`) and in the MCP config file, and is removed when the work item ends.

## Grading, slicing and routing

After the plan is stable the manager (the **planner**) grades and slices it with the tool `submit_plan_graph`: pieces with a kind, scope, acceptance criteria, dependencies, optional review requirements and a yes or no answer to every fact of the rubric. A graph is required: `submit_plan` is refused without one (a small change is one piece). Code validates the graph, grades it from the facts, routes every piece to the cheapest fitting builder model and shows you the estimated cost range and how long it should take with the approval request (`data.estimate_low_usd`, `data.estimate_high_usd`, `data.estimate_p50_sec`, `data.estimate_p85_sec`, `data.plan_grade`); the time runs from your approval (how long you take to approve is not in it) and comes from this Mac's past pieces, including the time their builders waited for answers ([Time estimate](factory.md#time-estimate)). The planner may name a preferred builder model per piece (`model`: haiku, sonnet, opus or fable) to delegate easy work to small models and keep big ones for hard work. Code honours it only when that model is installed, priced, within budget and offered in the piece's tier or one tier either side; otherwise the piece is routed as usual and its route says why. Grades, efforts and tools stay with code, and your own route override wins. The tool is allowed while the work is open; after handoff, a graph for the approved plan follows the same gate as a plan revision. The ledger gets `routing` and `plan_graded` entries. The whole of it, with the rubric, the formulas and how a builder is chosen, is in [The factory](factory.md). The grading, review and question rubrics are settings, and every request keeps the ones in force when it was created: editing Settings never changes a request that is running ([Rubrics are settings](factory.md#rubrics-are-settings)).

A piece may list [skills](skills.md#skills-in-a-plan) (a database, a cloud account) from the ones its project allows: only that piece's builder gets them, its reviewer the read-only ones among them. A skill that can change things raises the piece's grade, and a plan that uses one needs your approval (a `risky` decision) whatever the autonomy level.

A work item **with a graph** is carried out by one **builder** per piece (see [Builders](#builders-work-with-a-plan-graph)), each reviewed by an independent reviewer before the planner may accept it ([Review](factory.md#review)); one without a graph (only work already in flight) keeps the single worker below.

## Builders (work with a plan graph)

The orchestrator runs the [factory's execution engine](factory.md#execution-parallel-builders): an integration branch in the daemon's own worktree, a scheduler that starts pieces as their dependencies merge (up to `work_max_builders`), one builder session per piece in its own worktree and branch, merges into the integration branch, escalation, and one draft pull request at the end. Builders are claimed with one conditional update, so a piece never starts twice, and everything is derived from the database and git, so a restart resumes where it was.

A builder is a worker session (role `worker`) whose piece is found from `work_pieces.session_id` (no new column on the session row): `get_plan` returns the plan and its piece (scope, acceptance, dependencies with what their builders reported), its `consult_manager` consults are tagged with the piece and count against `work_consult_limit`, and `report_done` marks the piece `reviewing`: an independent reviewer checks it and the planner then decides. A builder is never told about other builders except through the summaries of the pieces it depends on. The prompt is the worker prompt specialised for the piece, and says to touch only its scope.

The planner supervises many builders. Consults arrive naming their piece and are answered with `answer_worker(consult_id, answer)` exactly as before. For a finished piece it uses the new tool `accept_piece(piece, note)` (the daemon merges it) or `instruct_worker(piece, message)` (`piece` is required when work is built by pieces; a piece sent back `review_rounds` times (3 unless the commission says otherwise) fails for the owner to decide). `accept_piece` is refused until the current round has a review, and needs `waive` (a reason you are shown) to accept over a review that asked for changes. `refresh_workspace` with no `ref` checks out the integration branch; `piece` checks out one piece's branch. When every piece is merged the phase becomes `verifying` and the planner verifies the integrated result, then `complete_work(report)`; the daemon pushes the integration branch and opens the pull request, which is `WorkDetail.deliverables`. Pause interrupts every builder; cancel closes them, removes their worktrees and the integration worktree (of every project, see [Several projects](#several-projects)), and deletes only branches without commits. The planner also looks after its builders and reviewers: `message_reviewer(piece, message)` nudges a reviewer, `manage_session(action, role, piece, reason)` restarts a session on a fresh conversation or replaces it with a new one on the same branch or open review (optionally on another model), and `retry_piece(piece, reason)` runs a failed or blocked piece again. Restarting asks the owner first where the autonomy policy asks for an approach, and replacing or retrying where it asks for a risky action; the owner then answers a question and the planner calls again. Each request is a `session_action` entry in the activity, with the planner's reason. Skipping a piece stays with the owner. The owner can `retry` or `skip` a piece and `retry` the pull request.

A commission built in milestones can get more pieces after the first milestone merged: the planner submits a new plan version and, once it is approved, its graph runs. If the commission was in `verifying` and the new graph has a piece that is not merged or skipped, the phase goes back to `implementing` (the ledger says "the approved plan adds pieces that are not built yet") so builders start on the new pieces, as when a piece is retried. The whole-change reviewer of the finished round is let go and its session closed; a new review starts only once the new pieces are merged, and an approval of the old round never counts for the new tip, so `complete_work` stays refused until then. A new plan version that adds nothing leaves a `verifying` commission as it is.

## Interim handoff

The work item now starts its own worker. `POST /v1/work/{id}/handoff-session` remains for a second, hand-started implementation: it starts an ordinary chat session in the same repository (role `quick`, its own branch and worktree, `work_id` set so its cost counts with the item) whose first message is the current plan with a short brief; for a commission across several projects it also gets a worktree on the same branch in each extra project. It answers with the session row. It needs a plan; the plan does not have to be approved.

## Tweak rounds

While the pull request is open (`pr_open`, `draft_ready` or `in_review`), the owner can still ask the master for changes in the chat. The master makes them as a **tweak round**: builders work on the pull request's own branch, and the same pull request is updated. It never opens a second one.

In a commission across [several projects](#several-projects), the round syncs the integration branch of every project whose pull request is open, and pushes only the projects in which a piece of the round merged. A project that gets its first piece in the round gets a new draft pull request, and every open body is rewritten to list it. A piece in a project whose pull request has already merged or closed is refused when the round is submitted, because that pull request can no longer change.

The flow:

1. The master revises the plan with `update_plan` (a revision in a pull request phase is saved as the current text but approves nothing), slices only the new work with `submit_plan_graph` (merged pieces keep their ids), and calls `submit_plan`. That is the only call that starts a round.
2. `submit_plan` goes through the normal handoff gate. Under an autonomy policy that asks, you get an approval request with the cost estimate, and the pull request phase stays put until you approve. Otherwise the round starts at once. Rejecting it leaves the pull request phase as it was.
3. `submit_plan` is refused while a Mend run is open (the master waits for it), when no piece is left to build, and for a work item built by a single worker (it has no pieces to build with).
4. When the round starts the phase is `tweaking`. The pull request is still watched: pushes, CI and comments reach the master, and a merge or close still ends the work.
5. Before the first builder of the round starts, the integration branch is brought up to date with the pull request's branch. This is a fast-forward only merge of `origin/<branch>` (`tweak_synced`). Nothing is reset or forced. If the branch has diverged, the round stalls with an owner notice that says so, and no builder starts; you bring the branches together by hand. The sync is retried on every reconcile with backoff, and the owner notice is shown once per round.
6. Each piece gets a builder and an independent reviewer, as in the first round. Each round gets a fresh whole-change reviewer. Once the pieces are merged the master verifies the result and calls `complete_work`.
7. `complete_work` pushes the integration branch to the same pull request, fast-forward only (never a force-push), and records `tweak_finished`. The body of the pull request is rewritten from the new plan and report, and any new labels are added. The title is never changed. The work returns to `pr_open` and the CI cycle runs again on the new head commit. The round can repeat any number of times until the pull request is merged or closed.

If the push fails, the owner gets a stalled notice and the daemon retries the push automatically. Until it succeeds, `complete_work` is refused, so the report cannot change while it is pending.

Things refused while a round is building:

- **Mend** (`409`): the pull request cannot be mended while the round builds on its branch. Start Mend once the round is pushed.
- **Merge** and **Mark ready for review**: marking ready needs `pr_open` or `draft_ready`, and merging needs `in_review`, so neither works in `tweaking`.

The Mac app shows the phase as **Making changes**.

## Ending

`POST /v1/work/{id}/cancel` sets the phase to `cancelled`; `.../close` closes the item as it is. Both close the manager and worker sessions (the worker by the normal close path: its branch stays) and force-remove the scratch worktree, withdraw what was waiting on you, and stop the orchestrator for that item. Cancelling or closing twice is fine. A closed item still answers `GET`, but any change answers `409`.

## API

All routes are in [`api/openapi.json`](https://github.com/nickreck/Guild/blob/master/api/openapi.json). Errors are `{"error": ...}`; `404` for an unknown item, `409` for a closed one, for a change the state does not allow (see [Pause, resume and cancel](#pause-resume-and-cancel)) and for a budget warning on create (see below), `400` for a bad request.

| Route | Does |
|---|---|
| `GET /v1/work?all=1` | `{work: [WorkSummary]}`: the open items (all with `all=1`), newest first. Each is the work row plus `needs_you` and `manager_status`. |
| `POST /v1/work` | Create. Body below. Answers a `WorkDetail`. `409` with `budget_warning` when over budget; send again with `confirm_budget: true`. |
| `GET /v1/work/policy` | `{default, classes, dispositions, presets: [{level, name, policy, groups}], dials: [{id, label, description, levels: [{level, label, description}]}]}`. |
| `GET /v1/work/{id}` | `WorkDetail`, below. |
| `GET /v1/work/{id}/entries?after=&limit=` | `{entries, last}`. |
| `GET /v1/work/{id}/plans`, `.../plans/{version}` | `{plans}`; one plan. |
| `POST /v1/work/{id}/autonomy` | `{level, dials?}`: `level` 1 to 9 alone resets to that preset; with `dials` (each 1 to 5; a dial that is 0 or absent takes the preset's value) the preset is fine-tuned, and `level` 0 keeps the current level. `code_review` and `test_level` are ignored (always 5). Another dial out of range is a `400`. |
| `POST /v1/work/{id}/answer` | `{entry, answers? | text? | you_decide?}`. Answering twice is `400`. |
| `POST /v1/work/{id}/message` | `{text}` to the manager; it answers in the chat. |
| `GET /v1/work/{id}/chat` | The conversation with the planner: `{messages, unread, last_read}`. |
| `POST /v1/work/{id}/chat/read` | `{up_to}`: mark the chat read up to a ledger id; only moves forward. Answers the same view. |
| `POST /v1/work/{id}/approve`, `.../reject` | `{version, reason?, raise_to?}`: the plan version an open `approval_request` names (`raise_to`, dollars, is for a cost cap request). Approving what is already approved is a no-op. |
| `POST /v1/work/{id}/pause`, `.../resume`, `.../cancel`, `.../close` | No body. `resume` also reopens a manager or worker session that was closed by hand. |
| `POST /v1/work/{id}/cap` | `{usd}`: this item's cost cap in dollars (`0` removes it, so `work_cost_cap_usd` applies). Raising it past an open cap request approves that request. |
| `POST /v1/work/{id}/restart` | `{role}` (`manager` or `worker`): relaunch that session on a fresh conversation built from the plan and the ledger (also when it was closed), unpause the work and resolve the "session closed" item. |
| `POST /v1/work/{id}/handoff-session` | `{model?, effort?, confirm_budget?}`; answers a session row. |
| `GET /v1/work/{id}/pr?repo=&refresh=1`, `GET /v1/work/{id}/prs` | One pull request with its CI, comments, Mend runs and waiting merge (`project` and `pr_phase`, its own phase, name it), and `{prs}`, every pull request of the work item with its project. Without `repo`, `.../pr` answers the main project's (or, when the main project has none, the first one opened). |
| `POST /v1/work/{id}/pr/ready?repo=`, `.../pr/merge?repo=`, `.../pr/merge/cancel?repo=`, `.../mend?repo=` | Act on the pull request of project `repo` (the main one when empty). `400` for a project the work item does not have, `409` when that pull request's phase does not allow it. |
| `GET /v1/work/{id}/graph` | `{graph}`: the plan graph with each piece's grade, tier, builder model and estimated cost, or `{graph: null}`. See [The factory](factory.md). |
| `POST /v1/work/{id}/pieces/{piece}/route` | `{model, effort?}`: choose the model of a piece yourself. |
| `GET /v1/work/routing`, `POST /v1/work/routing`, `POST /v1/work/routing/simulate` | The grading weights, sensitive paths and rubrics, and the routing simulator. See [The factory](factory.md#api). |
| `GET /v1/work/events?since=&limit=&cursor=&text=1`, `GET /v1/work/{id}/events`, `GET /v1/work/summaries?since=` | The versioned job event stream (every job, paged; one job) and one summary row per job. See [Job events](analytics.md#commission-events). |
| `POST /v1/work/call` | Tool forward for `guild work-mcp`; authenticated by session and token. Not for the app. |

Every route except `call` and the reads answers (or, for actions, returns) a `WorkDetail`.

`POST /v1/work` body: `{title?, cost_cap_usd?, repo, base?, branch?, extra_repos?, objective, autonomy?, dials?, planner_model?, planner_effort?, manager_model?, manager_effort?, attachments?, confirm_budget?, client_key?, review_rounds?, consult_limit?}`. `repo` and `objective` are required. Without a `title` the job starts with the first eight words of the objective, then the cheapest Claude model (haiku) names it from the objective and the planner session is renamed to match; a title you set first is kept. `planner_model` and `planner_effort` choose the planner (the manager); they default from `work_planner_model` and `work_planner_effort`, which fall back to the older `work_manager_*` settings, and `manager_model` and `manager_effort` remain accepted as aliases. A model that is not a Claude model is a `400`. `autonomy` 0 or absent uses the `work_autonomy` setting. `dials` (optional, each 1 to 5, 0 or absent takes the preset's value) fine-tune that preset; the policy is `custom` when they differ from it, and a dial out of range is a `400`. `code_review` and `test_level` are ignored: they are always 5. A `shape` sent by an older client is ignored too; the manager decides it. The CLI has `guild work new --dial NAME=N` (repeatable). `base` (or `branch`, an alias) is where the manager's scratch checkout starts. `extra_repos` (`[{repo, base?}]`) are the other projects the commission changes (see [Several projects](#several-projects)). Attachments are `{name, media_type, data (base64)}`, saved under `state/attachments/<work id>`; their paths are in the kickoff and the folder is readable by the manager. `review_rounds` (1 to 10) and `consult_limit` (1 to 100) override the default of 3 send-backs and the `work_consult_limit` setting for this job only: how many send-backs after a review, and how many consults from one piece's builder, before that piece moves to a stronger builder. `0` or absent uses the setting; anything else is a `400`. Both are set once, at creation (like the rubrics), and come back on the work item (`GET /v1/work/{id}`, `GET /v1/work`), where `0` means the setting applies. The CLI has `guild work new --review-rounds N --consult-limit N`.

`WorkDetail`: `{work, policy, groups, plan?, proposed_plan?, open_items, needs_you, chat_unread, open_consults, sessions, cost, health, planner_model?, planner_effort?, graph?, plan_grade?, repos}`. `graph` and `plan_grade` appear once the planner has submitted a plan graph (see [The factory](factory.md)). `repos` lists every project of the work item, the main one first: `{repo, base, integration_branch?, pr?}`, where `pr` is that project's pull request (a deliverable) once it is open. `open_consults` are the worker consults without an answer (ledger entries; they are not owner items). `work` is `{id, title, repo, base, objective, shape, autonomy, phase, paused, manager_session, worker_session, plan_version, approved_version, created_at, updated_at, closed}`. `policy` is `{level, name, gates: {class: {disposition, if_important?, note?}}, discovery, questions, plan_detail, supervision, dials: {discovery, requirements, planner_freedom, plan_detail, supervision, consult_rights, code_review, test_level}, custom?, consult_gates?}`. `sessions` are session rows with the work item's id (the manager, the worker and any session started from the plan). `cost` is `{cost_micros?, cost, lower_bound?}` summed over those sessions at list price; `cost` reads `unavailable` when nothing was priced.

## Events

Every change publishes `{"type": "work", "data": {"id": WORK_ID}}` on `GET /v1/events`; refetch the item (and the ledger from your last cursor). Events can be missed, so refetch on reconnect. When a new question, approval request, stall or violation needs you, a `notify` event also fires with `{"id": WORK_ID, "work_id", "name": TITLE, "status": "waiting", "kind": "work", "entry": ENTRY_KIND, "entry_id"}`. The manager and worker sessions raise no `notify` events of their own; they still publish `session` events as usual, and their chat changes arrive as `chat` events.

## In the Mac app

The app speaks business language: a work item is a **request**, the parts of its plan are **pieces**, the manager is the **master**, the worker is the **builder**, the reviewer is the **reviewer**, a repo is a **project**, the ledger is **Activity**, an open question or approval is a **decision**, the cost cap is the **budget**, a pull request is the **deliverable**, and the phases read Planning, Waiting for your approval, Ready, Building, Reviewing and Delivered, and Making changes while a tweak round builds on an open pull request. The daemon and the API keep their own names (this page above). In the window a request is called a **commission**, next to **errands** (sessions sent straight to one agent); both are listed and started from the same place.

**Starting.** Press `shift+cmd+j` (or New, New commission… on the work page or the bar, File, New Commission…, or the command palette). The start box asks what you want built (with attachments), which project (add one from a folder or a web address) and, under **Also change**, any further projects the commission changes (sent as `extra_repos`; the first project is the main one), how involved you want to be (the autonomy slider with its three-group summary), who plans it (the model chip: a Claude model, and under **How much care** an effort; the default is the `work_manager_model` and `work_manager_effort` settings, or `work_planner_model` when it exists) and an optional budget (`cost_cap_usd`). It sends `POST /v1/work`. A budget warning from the daemon (409) is shown before it starts anyway. Choosing **Errand** in the box instead of **Commission** (or **Quick errand** in the New menu) skips all of that except the project and starts a [quick session](sessions.md#quick-mode). The last choices are remembered. From a [to-do](todos.md#planning-a-to-do-as-a-commission), `w` in the To-dos sheet opens the same start box with the to-do's text and project filled in and links the two.

![A commission from the request to the plan approval, then its progress, agents and spend](https://raw.githubusercontent.com/nickreck/Guild/master/assets/commission.gif)

**Notices.** Each notice in the window and each macOS notification carries one of four icons:

| State of the commission | What it means | Notice | A click |
| --- | --- | --- | --- |
| A question, a plan or plan change or budget to approve, a stall, a read-only violation, or 80% of the budget used | The master or builder needs you. | Needs you (exclamation mark) | Opens the commission |
| Delivered | The work is finished and the deliverable is ready. | Done (check mark) | Opens the commission and its deliverable |
| Any other progress report, such as a pull request opened | Good to know; nothing to do. | Update (info mark) | Opens the commission |
| Closed or cancelled without a delivery | Nothing more will happen. | Closed (archive box) | Only dismisses the notice; a closed commission is not opened |

A notice already on screen turns into a Closed one when its commission closes, and loses its answer buttons. Errands use the same four icons (see [Sessions](sessions.md#notifications)).

**The work page.** Every commission and errand in one list, grouped by project (or by state, or not at all), with **Needs me** first: a commission with a decision open, an errand waiting for you, or an errand that finished and is ready for review. A commission card has a progress ring (pieces merged out of all pieces, or without pieces its place in the six stages), the title, the project's title and a status line ("Building · 2 of 4 pieces", "Waiting for you", "Delivered", "Closed"); an errand card has a status dot and "Ready for review", "Stopped", "Merged" or "Closed". An errand is Done only once it is closed, which happens when its pull request merges or closes (or by hand). Done commissions and errands stay below an "Earlier" heading, greyed (thirty at first, **Show more** for older ones). The filters narrow it by project (remembered across launches), by state and by kind, and, once teammates' items are listed (Guild Cloud sync), by **Whose**: All, **Mine** (this Mac's items and those from your other Macs) or **Others**, with a chip for each person when two or more others have items. Whose and the person are not remembered. The search field (`cmd+f`) matches titles and projects. The Dock icon counts what Needs me lists. Right-click a commission for the request menu. While something is open, the bar under the toolbar shows a pill for each item, a filter button and the New menu.

**The start box.** Shown on the right when nothing is selected, or after New commission: it starts a commission or an errand. "What do you want built?", the request box, how involved and the budget. With no project yet it shows **Add a project**.

**The request page.** One page, no tabs: a short overview that fits about one screen at 820pt wide, with the details in a panel on the right. The header (title, stage, decisions, pieces, project, master model, **Chat with the master**, More) and a **progress band** stay at the top. The band says in plain words where the commission is (the work list's own sentence, such as "Building · 2 of 4 pieces", "Waiting for you" or "Delivered"), shows a bar (pieces merged over all pieces) and the stage stepper (cancelled and paused look different). Below it come small cards in this order: what **needs you**, only when something does (stall and violation notices until dismissed, **Decisions**, "The builder is waiting on the master", **Overlapping work**), answered in place; **Deliverable** (each pull request's state, a tally of its checks and the next step, or the links the ledger recorded before the daemon has read it, or that it could not be opened; and the master's closing summary once delivered; left out while there is nothing); **The work** (a row for **What you asked for**, one for the **Plan** with its version and status, one compact row per piece with its title, a status pill and its builder in friendly words, and the **Review of the whole change** once there is one; no agent rows, to keep the card short); **Spend** (`spendLine`, "$1.20 of $5.00", and the budget bar); and buttons for **Agents** (with the number of agents), **Activity**, **Questions** and **Bugs** with their counts (the page reads the questions and bugs while it is on screen). A click on a card or row opens its full view in the **inspector**, a panel on the right edge with a scrim over the rest: the **Plan** (the full text, the version menu and a line comparison against any other version), a piece (its grade, reviews, builder, Change builder, Try again and Skip, and its **Details**: the criteria it has to meet, where it may work and the ledger entries about that piece; then **Agents on this piece**: its builder and reviewer, each with **Open session**), **Agents** (every session once, the master first, each with the pieces it builds or reviews and its status; a click opens that agent), an agent (an **All agents** link back, status, a bar and "3 of 7 steps done · Writing tests" for one that keeps a task list, cost, Change model and **Open session**), the **Deliverables** (each project's pull request with its checks and comments and the Next step, **Description** and **Mend**, Try again when it could not be opened, and the **Summary**), **Spend** (with the split between master and builder and Change budget), **Activity** (plain sentences, filters; decisions the master made alone are hidden unless asked for), **Questions**, **Bugs** and the **Review of the whole change**. One panel shows at a time: the inspector and the chat replace each other, and Esc or a click on the dimmed page closes either. **How involved do you want to be?** (the same control as the New commission form; a change applies at once; dimmed on a closed commission) and **Related work** (left out on a closed commission) are in **Commission settings…** in the More menu. The master's live thinking is not shown; the chat drawer shows typing dots while it works. `alt+cmd+]` and `alt+cmd+[` (Go menu: Next Section, Previous Section) jump to the next and previous card. A closed or cancelled request is read-only.

**Decisions.** A question card is the same card as an agent's question in chat, with "You decide" next to Send. An approval card shows the plan version, a summary, the master's change note, and a comparison against what the plan replaces; "Send back" asks for a reason the master reads. A budget approval says why building was not started. When the budget raised it, the card shows the budget and what was spent and has a **Raise the budget to $** field (suggesting half again); Approve raises the budget and resumes, No keeps the request paused. A stall caused by the loop guard lists its most recent rounds and points to the loop decision: Continue, Redirect (type the new direction under "Something else") or Cancel. The dock badge and notifications count the open decisions of all requests, with the texts "Needs your decision", "Plan ready for your approval", "Needs your approval to continue", "Plan change needs your approval", "Close to your budget", "Needs your attention" and "Delivered".

**The request menu.** Pause or Resume (which also reopens an agent closed by hand), Budget, Open session (master chat, builder chat, both side by side), Restart an agent, Cancel Commission and Close.

**Activity wording.** Every ledger kind has a plain sentence (`ActivityText` in AgentKit): for example a `consult` reads "The builder asked the master: ...", a `worker_idle` is a quiet "The builder is waiting for the master", a `phase` entry "Now: Building", and an unknown kind (a newer daemon's) reads "Update" with its title instead of its raw name.

**Projects.** Settings > Projects lists the repositories. **Add a project** takes a folder or a web address and asks for a name; the pencil renames a project and the bin removes it from the list (its folder and requests stay).

**Budget.** The Spend card and the request menu set this request's own budget (0 removes it, so the Settings default applies); the defaults are settings you change with `guild config set` (the master `work_planner_model`, the builder `work_worker_model`, involvement `work_autonomy`, rounds before the loop guard pauses `work_loop_rounds`, and the budget `work_cost_cap_usd`).

**Cost.** The request page, its card on the work page and [Analytics](analytics.md) all count the master and builder together. In Analytics, group `activity` or `sessions` by `work` for a request's spend and time, and by `role` to compare the masters, builders, reviewers and errands (the table reads Master, Builder, Reviewer and Errand; the stored role values stay `manager`, `worker`, `reviewer` and `quick`).

## Command line

`guild work new|ls|show|plan|answer|message|autonomy|approve|reject|cancel`; see [Command line](command-line.md). The settings `work_autonomy`, `work_planner_model`, `work_planner_effort` (or the older `work_manager_model` and `work_manager_effort`), `work_worker_model` and `work_worker_effort` set the defaults ([Settings](settings.md)). `guild work graph WORK`, `work route show|simulate` and `work route WORK PIECE MODEL` cover the plan graph and routing ([The factory](factory.md)).

## Hardening

### Loop guard

A manager and a worker can keep each other busy without the worker's branch ever changing. A **round** is one exchange ending: a consult answered, or the worker stopping (`worker_idle`, or reporting done). After `work_loop_rounds` (default 6, `0` turns the guard off) consecutive rounds in which the worker's branch is exactly as it was after the round before, the work is **paused** and both agents' turns are interrupted. The branch fingerprint is a hash of `HEAD`, `git status` (so untracked files count) and the full `git diff HEAD`, so reading and running tests never counts as progress and any real change resets the count. The first round only sets the baseline.

The counter lives in the work row, and each round is a ledger entry id counted once, so a daemon restart neither loses nor double counts rounds. It surfaces as:

- a `stalled` entry (system to owner, notifies) with `data`: `{"cause": "loop", "rounds": 6, "last": [{"entry": 41, "kind": "consult_answer"|"worker_idle"|"worker_done", "at": "...", "summary": "..."}], "fingerprint": "..."}` (`last` holds up to the last 8 rounds, oldest first);
- a `phase` entry titled "Paused" with `data.paused` true and `data.cause` "loop";
- an open `owner_question` with `data.kind` `loop_guard` (`data.rounds`, `data.stalled`, `data.context`) and the options **Continue**, **Redirect** and **Cancel the work**. Answer it through `POST /v1/work/{id}/answer`: text starting with "continue" resets the counter and resumes; "cancel" cancels the work; anything else (optionally prefixed "Redirect:") is the owner's new direction, delivered to the manager as an owner directive, and resumes. A plain `resume` also counts as Continue. Rounds that piled up while paused are never counted.

### Cost cap

A work item can carry a cap on what its sessions cost together (manager, worker and sessions started from the plan, at list price). The cap in force is the item's own (`cost_cap_usd` at create, or `POST /v1/work/{id}/cap`) or else the `work_cost_cap_usd` setting; `0` means none. The cost is summed at most every 30 seconds. A cost that is a lower bound (some usage was not priced) is compared as it is and the messages say "at least".

- At **80%** a `checkpoint` (system to owner, notifies) is posted once per cap: `data` `{"checkpoint_kind": "cost_cap", "notify": true, "cap_micros", "cap_usd", "cost_micros", "cost_usd", "lower_bound"}`.
- At **100%** the work is paused (both agents' turns are interrupted; nothing is killed), a `phase` entry "Paused" with `data.cause` "cost_cap" is written and an `approval_request` (system to owner, notifies, once per cap) is raised with the budget contract: `data` `{"kind": "budget", "cost_cap": true, "version": APPROVED_VERSION, "warning": "...", "cap_micros", "cap_usd", "cost_micros", "cost_usd", "lower_bound"}`. `version` is `0` when it is raised before the first handoff.
- **Approve** it with `POST /v1/work/{id}/approve {"version": V, "raise_to": USD}`: the cap becomes `raise_to` (it must be above the current cap, else `400`; absent means 50% more), the work resumes, and the cap is asked again at the new level. **Reject** keeps the cap and the pause; resume anyway, raise the cap with `/cap`, or cancel. Raising the cap with `POST /v1/work/{id}/cap {"usd": N}` while a request is open approves it.

`WorkDetail.cost` carries `cap_micros`, `cap` (`"$5.00"`) and `percent` when a cap is in force.

### refresh_workspace

The manager's tool `refresh_workspace(ref?, piece?, repo?)` checks the worker branch tip (or `ref`, a commit or branch; or with `piece` that piece's branch; with neither, when the work is built by pieces, the integration branch) out into the manager's own scratch tree (in a commission across several projects, the scratch tree of project `repo`, or of the piece's project; the main one by default), detached, after forcing it clean (`git reset --hard`, `clean -fd`), so it can run tests against the worker's committed work. The daemon runs the git commands; the agent never does. It records a `progress` entry (`data.refreshed`, `data.sha`, `data.ref`), takes a new tripwire baseline (a refresh is not reported as a violation) and is refused while the tripwire sees an unreported change in the scratch tree. The tripwire and the refresh share a lock. Uncommitted changes in the worker's tree are not included; the manager reads those with read-only git.

### Owner messages to the worker

You may type into the worker's chat. The message goes to the worker as usual and is mirrored to the manager as a `directive` entry from `owner` with `data.mirrored` true and a body starting "The owner told the worker: ...", delivered with the normal acknowledgement. Only the owner's own chat messages are mirrored, never the daemon's or an agent's.

### Pause, resume and cancel

Pause stops all deliveries and interrupts both agents' turns. Resume (also by approving a cost cap, continuing the loop guard, or `restart`) sends each agent one "resumed" message with the state: the plan version and text hash, and for the manager the autonomy policy and what is open. Repeating a pause or resume does nothing. A paused work item's sessions are never relaunched, and a daemon restart keeps it paused. Cancel and close end the item as in [Ending](#ending): both sessions closed by the normal close path (so a worker worktree with uncommitted work, and any unmerged branch, stay), the manager's scratch tree force-removed, every open item resolved.

| Action | Closed or cancelled | Open item (any phase, paused or not) |
|---|---|---|
| `pause`, `resume` | `409` | `200`, repeating changes nothing |
| `message`, `autonomy`, `cap`, `restart` | `409` | `200` (`restart` of a role with no session: `409`) |
| `approve`, `reject` | `409` | `200` when that version is waiting, else `409` |
| `answer` | `409` | `200` for an open question, `409` when it was answered already |
| `cancel`, `close` | `200` (idempotent) | `200` |

### Recovery

After a restart or a fresh relaunch both agents receive their state in-band (their system prompt is frozen on resume): plan version and hash, phase, and for the manager the autonomy policy and open items; `get_work_state` (including `health`) and `get_plan` (with `hash`) return the full state. A lost conversation is relaunched on the same session id from the plan, a ledger digest and, for the worker, the branch's git summary. Failed relaunches and failed sends back off (2 s doubling to 1 minute, with jitter, so a broken session is not retried every tick); after 4 relaunches or 8 sends in a row the owner gets a `stalled` entry (`data.cause` `send` for sends). A panic while looking after one work item is recovered, logged and written once as a `stalled` entry (`data.cause` "panic"); other work items and the daemon are unaffected. Model switching (`POST /v1/sessions/{id}/model`) is open to the planner, within Claude: it relaunches on its own conversation (the same Claude session, only the model changes) and writes a `model_changed` entry. It is refused with `409` for a Grok model, for a planner whose commission is closed or cancelled or that was closed by hand, and for builders and reviewers, whose models the routing sets; retry, the rate-limit fallback and `restart` still work for all of them.

`GET /v1/work/{id}` carries `health`: `{"rounds": N, "restarts": N, "send_failures": N, "panics": N, "last_reconcile_at": "..."}`. `rounds` is the loop guard's count (persistent); the others count since the daemon started. `guild work show` prints it.

## Not built yet

A context-compaction hook: after a compaction an agent relies on `get_work_state` and `get_plan`.
