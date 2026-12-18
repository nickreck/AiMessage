# The factory: grading, slicing and routing

AiMessage v2 treats a request as a small software factory. A **planner** (a read-only Claude agent, the manager of [structured work](work.md)) investigates and writes the plan, then **grades** it and **slices** it into pieces. Plain code, with no model and no network, then **routes** each piece to the cheapest builder that fits it. You see an estimated cost range before you approve.

This page is the reference for that part: the pipeline, the rubric, the grading formula, the tier derivation, the routing rule, escalation, the configuration, the API and the ledger entries. It covers the graph, grading, routing, estimates and a selectable planner, and the [execution engine](#execution-parallel-builders): parallel builders, one per piece, merged into one integration branch and delivered as one pull request.

## The pipeline

intake, plan, **grade**, **slice**, **route**, build, verify, deliver.

1. The planner investigates and keeps a versioned plan, as in [structured work](work.md).
2. When the plan is stable it calls the manager tool `submit_plan_graph` with the **plan graph**: pieces with the rubric sub-scores below.
3. Code validates the graph (it returns every problem at once), grades every piece and the plan, routes every piece, stores the graph against the plan version and writes the ledger. The planner never picks models.
4. The planner calls `submit_plan`. The approval request carries the estimated cost range and the plan grade.

A graph is optional: with no graph the worker runs on the `work_worker_model` and `work_worker_effort` settings as before.

## Pieces

Each piece of the graph has:

| Field | Meaning |
|---|---|
| `id`, `title` | A short unique id other pieces use in `depends_on`; a one-line title. |
| `kind` | `ui`, `backend`, `refactor`, `test`, `docs`, `investigation`, `infra` or `other`. |
| `scope` | The paths the piece may touch: path prefixes or globs (`internal/store/**`, `apps/mac/Sources/AiMessage/Rail.swift`). |
| `acceptance` | Criteria the builder can verify itself. At least one. |
| `depends_on` | Ids of pieces that must be merged first. Must be a DAG. |
| `risk` | `low`, `medium` or `high`. |
| `est_context` | `small`, `medium` or `large`: how much the builder must read. |
| `breadth`, `ambiguity`, `risk_score`, `novelty`, `verifiability` | The rubric sub-scores, 1 to 5. |
| `grade` | Optional: the planner's own holistic grade, 1 to 5. |
| `rationale` | Optional one-liner: why these scores. |

### Validation

`submit_plan_graph` rejects the graph, stores nothing and returns every problem when:

- there are no pieces, or more than 40;
- an id is empty, has a space or comma, or is used twice;
- a title is empty, or `kind`, `risk` or `est_context` is not one of the values above;
- `acceptance` is empty or has an empty criterion;
- `scope` is empty (only an `investigation` may touch no paths) or has an empty entry;
- a sub-score is missing or outside 1 to 5, or `grade` is outside 1 to 5;
- a dependency names an unknown piece, the piece itself, or the same piece twice, or the dependencies form a cycle (the cycle is named);
- two pieces **not ordered by dependency** (neither depends on the other, directly or through others) have overlapping scopes.

Scope overlap: a path whose last part is not a file name or a wildcard covers its whole subtree, so `internal/store` is `internal/store/**`. `*` matches within one folder, `**` across folders. A file name (a last part with an extension) is that file only. Two entries overlap when some path can match both; when both have wildcards in the same position the check errs toward overlap. An empty entry, `.` and `**` are the whole repository.

## The rubric

Score each piece 1 to 5 on five sub-scores. A higher score always means harder or riskier; for verifiability, 5 means hard to verify.

| Sub-score | 1 | 3 | 5 |
|---|---|---|---|
| `breadth` | One function or one file | Several packages or one vertical slice | Cuts across most of the system |
| `ambiguity` | Fully specified: you could give the builder the exact edits | The approach is clear but details need judgement | The goal itself is unclear or contested |
| `risk_score` | Trivially reversible, nothing depends on it | Shared behaviour many callers rely on | Security, data loss, billing or something that cannot be rolled back |
| `novelty` | Copy an existing pattern almost exactly | Combines existing patterns in a new way | A new design with no precedent in the repository or its dependencies |
| `verifiability` | An existing automated check proves it | Needs a test harness, fixtures or several scenarios | Hard to verify: only judgement or manual checking can tell |

The planner's prompt spells out all five levels of each (2 and 4 are in between: for example breadth 2 is a few files of one package, 4 is many packages or several layers).

## Grading

The grade of a piece is deterministic:

1. The **mean** is the weighted mean of the five sub-scores. Default weights: breadth 0.25, ambiguity 0.25, risk_score 0.20, novelty 0.15, verifiability 0.15 (`work_routing_weights`; they need not sum to one, they are normalized).
2. The **computed grade** is the mean rounded to the nearest whole number (halves round up), 1 to 5.
3. The planner's holistic `grade` may only **raise** it: the **final grade** is the larger of the two. It can never lower a grade.

The **plan grade** is the highest piece grade, plus one (capped at 5) when the plan has more than 6 pieces or any piece depends on 3 or more others. The reasons are recorded.

## Tier derivation

A piece's **tier** (1 to 5) decides which row of the routing table applies:

- start at the final grade;
- +1 when the kind is `investigation` or `infra`;
- -1 when the kind is `docs` (never below 1);
- +1 when the risk is `high`;
- +1 when `est_context` is `large`;
- clamp to 1 to 5.

Raising the grade never lowers the tier. The steps taken are recorded with the assignment (`tier_steps`).

## The routing table

`work_routing` maps each tier to an ordered list of candidates `{model, effort, kinds?}`. A candidate with `kinds` applies only to pieces of those kinds. The shipped table:

| Tier | Candidates |
|---|---|
| 1 | haiku/low |
| 2 | haiku/medium, sonnet/low |
| 3 | sonnet/medium |
| 4 | sonnet/high, opus/medium |
| 5 | opus/high, fable/medium |

Models are the names the Claude CLI accepts (`haiku`, `sonnet`, `opus`, `fable`, or a full id such as `claude-opus-4-8`). An alias is priced as the newest model of its family in the [pricing catalog](models-and-budget.md); which agent runs a model is found the way sessions find it (the CLIs' own model lists). A table naming a model with no known price is rejected when you save it.

### The routing rule

Routing is a pure function: the same piece, table, availability, prices and budget always give the same assignment (this is property tested).

1. Take the candidates of the piece's tier whose `kinds` (if any) include the piece's kind.
2. A candidate is **eligible** when its tool is installed, it is not rate limited right now (a plan limit window of its tool at 100%, from the limits the agents report), its model has a price, and its **low** estimate fits what the request may still spend under its [cost cap](work.md#cost-cap) (no cap means no limit).
3. Of the eligible candidates, pick the one with the **lowest estimated cost**. Ties go to table order, then model id.
4. When none is eligible the piece is **blocked** with a reason per candidate, and the owner is asked what to do (an `owner_question` with `data.kind` `piece_blocked`).

### Estimates

The estimated cost of a piece is a token estimate times the model's price, with a range: the **low** is 0.6 times and the **high** 2.0 times the estimate.

The token estimate (`work_token_estimates`) is a table by grade: fresh input, output, cache-read tokens and the number of model requests, for a typical piece of that grade. It is scaled by kind (`kind_scale`, for example docs 0.5 and refactor 1.2), the output by effort (`effort_scale`: low 0.7, medium 1, high 1.4, xhigh 1.8, max 2.4) and the input and cache reads by context (`context_scale`: small 0.6, medium 1, large 2.5). The price uses the catalog rates at list price, including the **long-context** rate: it applies when one request's prompt (the usage divided by the number of requests) is above the model's threshold, not the whole run's.

### Worked example

A backend piece with sub-scores that grade it 3, risk `high`, context `medium`:

1. Tier: grade 3, +1 high risk = **tier 4**.
2. Candidates: sonnet/high and opus/medium, both installed and not rate limited.
3. Estimates: sonnet/high about $0.40 to $1.32, opus/medium about $0.67 to $2.24 (the default tokens for a grade 3 backend piece at that effort, at list price).
4. Sonnet is cheaper: the piece is assigned **sonnet/high**, and the reason reads "tier 4 (grade 3, +1 high risk): sonnet/high is the cheapest of 2 eligible candidate(s), estimated $0.40 to $1.32".
5. If sonnet were rate limited, opus/medium would be chosen; if both were, the piece would be blocked.

## Escalation ladder

A piece that fails verification or exceeds its consult limit is re-routed **one tier up** with the reason recorded; after 2 escalations it becomes a decision for the owner (the third try, or a piece already at tier 5, is blocked). Escalation re-runs the routing rule on the higher tier and drops an owner override. The orchestrator calls it ([Escalation](#escalation)).

## Overrides

You can choose the model and effort of a piece yourself: `POST /v1/work/{id}/pieces/{piece}/route {model, effort}` (or `aimessage work route WORK PIECE MODEL [EFFORT]`). The choice is recorded as an `overridden` assignment (a `routing` entry from `owner`) with its estimate, and routing respects it whenever the graph is routed again, even when the planner submits a revised graph. An override is not checked for availability.

## Execution: parallel builders

A work item **with a plan graph** is built by one **builder** session per piece, in parallel where the graph allows, and ends in **one pull request**. A work item **without** a graph keeps the single worker of [structured work](work.md#the-worker) (and `work_worker_model`); so does one whose single worker was already started before the graph existed.

### Piece lifecycle

| Status | Means | Next |
|---|---|---|
| `planned` | Waiting for its dependencies. | `ready` when every dependency is `merged` (or `skipped`). |
| `ready` | Startable. | `building` when the scheduler picks it (or `blocked` if routing finds no builder now). |
| `building` | A builder session works on it, in its own worktree and branch. | `verifying` on `report_done`. |
| `verifying` | The planner checks it against the piece's acceptance criteria; after `accept_piece` its merge is pending. | `merged`; back to `building` when sent back or on a merge conflict. |
| `merged` | In the integration branch (`merged_sha`). | Terminal. |
| `blocked` | Routing found nobody to build it, or its merge conflicted twice. A decision waits for you. | `planned` after `retry` or an override. |
| `failed` | Escalated as far as it goes. A decision waits for you. | `planned` after `retry`. |
| `skipped` | You dropped it. It counts as done for its dependents. | Terminal. |

The work item's phases stay as they were: `implementing` while any piece is being built, `verifying` once every piece is merged (the planner verifies the integrated branch), `done` after `complete_work`. A piece row also keeps `session`, `branch`, `worktree`, `attempts`, `escalations`, `rejections`, `merge_attempts`, `merged_sha`, `started_at`, `finished_at` and `fail_reason`; its cost is derived from the usage of the sessions it has had.

### The integration branch

When the plan is handed off (approved, or auto-approved by the policy) the daemon creates `agent/<slug>-<hex>` from the work's start point in its **own worktree**. Only the daemon writes there, never an agent. Each builder's branch is cut from the integration branch's tip **at the moment its piece starts**, so it already sees everything merged before. The planner reads the integration worktree and every builder's worktree read-only.

### The scheduler

`factory.Next(graph, pieces, limits)` is a pure function that returns the pieces to start now: status `ready`, every dependency done, within `work_max_builders` (default 3, 1 to 8; building and verifying pieces both hold a builder) and within the budget (the remaining cost cap minus the low estimates of the running pieces). The order is grade, highest first, then id. A piece that does not fit the budget is passed over for a cheaper one; if nothing runs and nothing fits the first goes through, so that routing blocks it with a decision instead of the work stalling in silence.

The route of each piece is decided **when it starts** (`factory.Route`, or the owner's override) with the budget as it is then, and written to the ledger as a `routing` entry with `data.live` true. A piece that was escalated keeps the route its escalation chose. A piece no candidate can take becomes `blocked` with an `owner_question` of kind `piece_blocked`.

### Merging

When the planner calls `accept_piece(piece, note)` the daemon, in the integration worktree and one merge at a time per work item, runs `git merge --no-ff` of the piece's branch (what the builder left uncommitted is committed to its branch first) and records `merged_sha`; the pieces that depended on it become `ready`. A branch already contained in the integration branch (a crash after the merge commit) is recognised and recorded without a second merge. A merge that fails is aborted and the worktree is verified clean; a dirty or half-merged integration worktree is reset first and a `progress` entry says what was discarded. History is never rewritten and nothing is force-pushed.

A **conflict** writes a `merge_conflict` entry listing the files and tells the piece's builder to merge the integration branch into its own and resolve; when it reports done again the daemon retries without asking the planner. The second conflict makes the piece `blocked` and raises an `owner_question` of kind `merge_conflict`.

### Escalation

A piece moves one tier up (`factory.Escalate`, at most twice) when the planner sends it back **twice**, when its builder sends more than `work_consult_limit` consults (default 4), or when its builder's session keeps exiting. What the old builder left uncommitted is committed to the piece's branch, the old session is closed by the normal path (and loses its tools), and a **new builder session on the same branch** starts on the higher route with a bootstrap: the piece, the plan, what the branch holds and what the planner said so far. A `piece_escalated` entry records the reason. Past the limit (or at tier 5, or when nothing higher can take it) the piece is `failed` with a `piece_failed` entry and an `owner_question` of kind `piece_failed`. The loop guard and the cost cap work on the whole work item: the guard's fingerprint changes when any builder's tree changes.

### One pull request

When every piece is merged the planner verifies the **integrated** branch (`refresh_workspace` with no arguments checks out the integration tip into its scratch folder), then calls `complete_work(report)`. The daemon then pushes the integration branch and opens **one draft pull request** (title from the work, body from the plan: objective, the pieces with their builders and costs, the acceptance checklist and the report), records a `deliverable` ledger entry (`data.pr_url`, `data.url`, `data.number`), and closes the work. If the push or the pull request fails, an `owner_question` of kind `pr_failed` is raised, the branch and the work stay, and `POST /v1/work/{id}/pr/retry` tries again. `WorkDetail.deliverables` lists it.

### Recovery

Everything is derived from the database and git, and reconcile is idempotent. After a restart builders are resumed (or relaunched fresh from their bootstrap), a piece is claimed with one conditional update so it never starts twice, a merge commit that is already there is recorded rather than repeated, and a dirty integration worktree is reset after being logged. Pausing stops scheduling and merging and interrupts every builder; cancelling closes them, removes the builder and integration worktrees and deletes only branches that hold no commits.

## Configuration

| Setting | Meaning |
|---|---|
| `work_routing` | JSON table of tier (`"1"` to `"5"`) to candidates; `null` uses the shipped table. |
| `work_routing_weights` | JSON `{breadth, ambiguity, risk_score, novelty, verifiability}`; `null` uses the defaults. |
| `work_token_estimates` | JSON `{grade: {"1": {input, output, cache_read, requests}, ...}, kind_scale, effort_scale, context_scale, low_factor, high_factor}`; `null` uses the shipped table. |
| `work_planner_model`, `work_planner_effort` | The planner a new request starts with. When empty, the older `work_manager_model` and `work_manager_effort` apply, so settings written before v2 keep working. The planner is always a Claude chat model. |

See [Settings](settings.md). The routing settings are validated when saved: an unknown tier, a model with no price, a bad effort or kind, a table missing a tier and negative weights are all refused, with every problem listed.

## The planner

`POST /v1/work` takes `planner_model` and `planner_effort` (the older `manager_model` and `manager_effort` still work; the planner fields win). Both default from the settings above. A model that is not a Claude model is a `400`: the planner must be a Claude chat model, because its read-only limits are enforced by Claude Code. `WorkDetail` shows `planner_model` and `planner_effort`.

## API

All routes are in [`api/openapi.json`](../api/openapi.json).

| Route | Does |
|---|---|
| `GET /v1/work/routing` | `{table, weights, estimates, defaults, customized, planner, models, kinds, risks, contexts, efforts}`: what is in force, the shipped defaults, which parts are customized and the models a table can name with price and availability. |
| `POST /v1/work/routing` | `{table?, weights?, estimates?, reset?}`: save (each present part replaces that part) and answer the same reply. `reset` lists parts to return to the defaults (`table`, `weights`, `estimates` or `all`). `400` lists every problem. |
| `POST /v1/work/routing/simulate` | `{kind?, grade? or rubric?, planner_grade?, risk?, context?, budget_usd?}`: route a hypothetical piece (kind defaults to `backend`, risk to `low`, context to `medium`). Answers `{request, grade?, tier, tier_steps, status, model, effort, tool, reason, candidates: [{model, effort, tool, eligible, rejected?, est_low_micros, est_high_micros, chosen?}], est_low_usd, est_high_usd, assignment}`. |
| `GET /v1/work/{id}/graph` | `{graph}`: the newest plan graph with grades and routing, or `{graph: null}`. |
| `POST /v1/work/{id}/pieces/{piece}/route` | `{model, effort?}`: override the route of a piece. Answers a `WorkDetail`. `400` for an unknown model, effort or piece; `409` when there is no graph. |
| `GET /v1/work/{id}` | `WorkDetail` gains `graph`, `plan_grade`, `planner_model`, `planner_effort`, `piece_counts` (`{planned, ready, building, verifying, merged, blocked, failed, skipped}`), `integration` (`{branch, tip, worktree}`; absent before building) and `deliverables` (`[{kind: "pr", url, number, title, state}]`: the integration pull request, and the pull requests of builder or single-worker sessions). |
| `POST /v1/work/{id}/pieces/{piece}/retry` | Run a `failed` or `blocked` piece again from a fresh route on its own branch; withdraws its decisions. `409` otherwise. |
| `POST /v1/work/{id}/pieces/{piece}/skip` | `{confirm: true}`: drop the piece; its dependents go ahead without it. `409` without `confirm` (naming the dependents). |
| `POST /v1/work/{id}/pr/retry` | Try the push and the pull request again after a `pr_failed` decision. `409` unless the work is done, has an integration branch and no pull request. |
| `GET /v1/work` | Each summary gains `pieces_total`, `pieces_done`, `piece_counts`, `cost_micros`, `cost_usd`, `planner_model`, `planner_effort`, `plan_grade` and `deliverables`; `?limit=N` (default 200, 1 to 1000, newest first) alongside `?all=1`. |

`graph` is `{version, plan_version, stale?, plan_grade, plan_grade_reasons?, max_piece_grade, est_low_micros, est_high_micros, est_low_usd, est_high_usd, blocked, created_at, pieces}`. `version` is the plan version the graph belongs to; `stale` is true when the plan has been revised since. Each piece is `{id, title, kind, scope, acceptance, depends_on, risk, est_context, breadth, ambiguity, risk_score, novelty, verifiability, planner_grade?, rationale?, grade, grade_detail: {mean, computed, planner?, final}, tier, status, blocked_reason?, model?, effort?, est_low_micros, est_high_micros, est_low_usd, est_high_usd, overridden?, assignment?}` where `status` is one of the [lifecycle](#piece-lifecycle) statuses and `assignment` is the full routing result (`reason`, `tier_steps`, `considered`, `escalations?`). Each piece also has `session`, `branch`, `worktree`, `attempts`, `escalations`, `rejections`, `merge_attempts`, `cost_micros`, `cost_usd`, `merged_sha`, `fail_reason`, `started_at` and `finished_at`.

## Ledger entries

- **`routing`** (system to owner; from `owner` for an override): one per piece each time a graph is routed. `title` is "Piece api: sonnet/high (tier 4)", `body` the reason. `data`: `{piece, title, version, kind, inputs: {kind, grade, risk, context, planner_grade, computed_grade, mean}, grade, tier, tier_steps, status, model, effort, tool, overridden, est_low_micros, est_high_micros, est_low_usd, est_high_usd, reason, considered: [...], assignment}`; an override adds `previous: {model, effort, overridden}`.
- **`plan_graded`** (system to owner): `title` "Plan graded 4 of 5". `data`: `{version, plan_grade, max_piece_grade, reasons?, estimate_low_usd, estimate_high_usd, estimate_low_micros, estimate_high_micros, pieces, blocked_pieces, hash}`.
- The **`approval_request`** of kind `handoff` gains `data.estimate_low_usd`, `data.estimate_high_usd` (and the `_micros` pair), `data.plan_grade`, `data.pieces` and `data.blocked_pieces` when a graph exists for the plan version, whether it was submitted before or after `submit_plan`; an override refreshes them.
- An **`owner_question`** with `data.kind` `piece_blocked` (`data.piece`, `data.reason`) asks what to do about a piece no candidate can take. It is withdrawn when the piece routes.

- **Piece lifecycle entries**, each with `data.piece`: `piece_started` (`{session, worktree, branch, model, effort, tier, attempt}`; the sessions it lists are what the piece's cost is summed from), `piece_done` (the builder's `{summary, verification, after_conflict}`), `piece_accepted` (`{note}`), `piece_merged` (`{sha, session, branch, integration_branch}`), `piece_failed` (`{reason, escalations, branch}`), `piece_escalated` (`{reason, from_tier, to_tier, model, effort, old_session, escalations}`), `merge_conflict` (`{files, attempt, integration_branch, branch}`) and `deliverable` (`{kind: "pr", url, number, title, state, branch}`; it notifies you). A `routing` entry written when a piece starts has `data.live` and `data.attempt`.
- **`owner_question`** kinds for pieces: `piece_blocked`, `piece_failed`, `merge_conflict` (each with `data.piece`) and `pr_failed`.

Submitting the same graph again, with the same routing, writes nothing. A graph whose pieces are already being built is not replaced (`409`). Entries are keyed by a hash of the graph and its routing, so a restart cannot duplicate them.

## Command line

`aimessage work graph WORK`, `work pieces WORK`, `work piece retry|skip WORK PIECE`, `work pr retry WORK`, `work route WORK PIECE MODEL [EFFORT]`, `work route show` and `work route simulate`; see [Command line](command-line.md).
