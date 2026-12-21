# Analytics

Analytics answers "where did my time go, what did it cost, and what did it produce?" from four sources: activity Guild recorded live, history it imports from before Guild (including the tokens, tools and edits in Claude Code transcripts), the commits, pull requests and to-dos Guild tracks, and meetings you import. Anything it collects can be sliced by anything else with [Explore](#explore).

```bash
guild analytics [--day|--week|--month|--quarter|--year] [-p|--previous N] [--from DATE --to DATE]
                   [--view time|activity|sessions|trends|all] [--repo NAME] [--idle MINUTES]
                   [--no-history] [--refresh] [--detail] [--csv|--json]
guild analytics import
guild analytics explore [DATASET] --by DIM[,DIM] --measure M[,M] [--where DIM=A,B] ...
guild analytics schema [DATASET]
guild analytics report [--day|--week|--month|--quarter|--year] [-p N] [--csv|--json]
guild analytics delivery [--day|--week|--month|--quarter|--year] [-p N] [--csv|--json]
guild timesheet            # same as analytics --view time
```

## Flags

| Flag | Meaning |
| --- | --- |
| `--day`, `--week`, `--month`, `--quarter`, `--year` | Window. Default is the current month. A week starts on Monday; quarters and years are calendar ones, in local time. `--period PERIOD` says the same |
| `-p`, `--previous N` | Go N windows back (`--week -p 1` is last week) |
| `--from`, `--to` | Exact days, `YYYY-MM-DD`. `--to` is inclusive; `--from` alone is that one day. They override the window |
| `--view` | `time` (alias `hours`), `activity`, `sessions`, `trends` or `all` (default) |
| `--repo NAME` | Only this repo |
| `--idle MINUTES` | Idle threshold for this report. Default is the `timesheet_idle_min` setting |
| `--no-history` | Leave out imported history; use only the live log |
| `--refresh` | Import history before building the report |
| `--detail` | List every session, branch and pull request instead of the top 10 to 15 |
| `--csv` | Print only the Hours table as CSV |
| `--json` | Print the whole report as JSON |

`--csv` and `--json` cannot be combined. `timesheet` takes the same flags.

## What is measured

Time is counted per minute in three ways that overlap, because you can watch while the agent works. A minute is counted as the longest of the three.

- **Typing**: you sent input to a session.
- **Watching**: the session was on screen in the app.
- **Agents**: the session was in the `working` status.

Live recording needs `activity_log` on (the default). Pauses of up to `idle` minutes between active minutes in the same repo and day are counted as work in the Hours table, so a coffee refill does not split a stretch.

## Views

- **Hours** (`time`): a table with one row per repo and one column per day, as `H:MM:SS`. This is the CSV.
- **Activity**: totals for typing, watching, agents and meetings; per repo; per agent with tokens and spend (`unavailable` when unpriced, see [Models and budget](models-and-budget.md)); the top branches and pull requests; your prompt count and the agent's tool call count for the window; and how much work overlapped meetings.
- **Sessions**: each session with repo, tool, and its typing, watching and agent time, largest first.
- **Trends**: per day, then busy hours of the day and days of the week as bars.

In the Mac app (`t`) the same data is in tabs: Overview, Time, Repos, Branches, Pull requests, Agents, Sessions, Trends and Spend, for a day, week or month.

## Explore

`analytics explore` answers any question the other views do not. Pick a dataset (the rows), group by any dimensions, and choose the measures to add up. The Mac app's Explore tab does the same with pickers and charts.

```bash
guild analytics schema                       # every dataset, dimension and measure
guild analytics explore activity --by model --measure cost,output_tokens --month
guild analytics explore activity --by tool_name --measure tool_calls,tool_error_rate --sort -tool_calls
guild analytics explore activity --by day,agent --measure cost --where repo=api --csv
guild analytics explore sessions --by repo --measure sessions,waiting_sec,cost_per_session
guild analytics explore prs --by labels --measure prs,avg_time_to_merge_sec,merge_rate
```

`--by` takes any number of dimensions, `--where DIM=A,B` keeps only those values and `--where DIM!=A` drops them (repeat it to combine), `--sort KEY` or `--sort -KEY` orders by a measure or dimension in the table, and `--limit N` caps the groups. An empty dimension value is `(none)`. The window flags are the same as above. `--csv` and `--json` print the table for other tools.

| Dataset | One row is | Dimensions beyond day, week, month, hour and weekday | Measures include |
| --- | --- | --- | --- |
| `activity` | A minute of one session, split by model, tool and effort | repo, category, branch, pr, session, work, role, agent, model, tool_name, effort, entrypoint, subagent, source, permission_mode, tier | typed, watched and agent time; prompts and their length; replies, turns; tool calls, errors and refusals; input, output, cache read, cache write and thinking tokens; spend; web searches; lines written and replaced; your commits; and ratios such as cache hit rate, tool error rate and spend per prompt |
| `sessions` | A session started in the window | repo, branch, session, work, role, agent, model, effort, status, state, pr_state, has_pr | lifetime and time spent working, waiting on you and waiting for approval; prompts; tokens, spend, tool calls; commits and lines; pull requests, merged, comments and failing CI; model fallbacks |
| `commits` | A commit on a session branch | repo, branch, session, agent, author | commits, lines added and removed, files, average size |
| `prs` | A pull request recorded against a session | repo, session, agent, state, draft, review, ci, author, base, labels | size, commits, comments, failing checks, time to merge, merge rate |
| `todos` | A to-do created in the window | repo, priority, state, tag, has_session | to-dos, done, time to finish |
| `meetings` | An imported meeting | repo, category, kind, title | meetings, time, average length |
| `memory` | One time memory was consulted: a hook's recall, or a search, graph lookup or save by an agent | repo, session, kind, source (hook or agent), event, result, query | lookups, recalls, agent searches, saves, items returned, lookups that found nothing, tokens handed to the agent, hit rate, saves per search |

Notes on the numbers:

- Tokens, tool calls, prompts, thinking and edits come from Claude Code transcripts, so they cover every conversation in your known repos, not only ones Guild started, and need history on. A message is counted once, although Claude Code writes one transcript line per content block.
- Spend is priced per message. A rate in `~/.guild/pricing.json` wins; for any model without one, Guild works out the rates (input, output, cache read, five-minute and one-hour cache writes) from the totals and costs Claude Code records in its own transcripts, which fit a price exactly. Spend worked out that way is listed in a note, and agrees with Claude Code's own figures to within a fraction of a percent. A model with neither is counted in tokens and listed in a note instead of costing nothing. Budgets still use only `pricing.json`.
- Sub-agents (the Agent tool) keep their own transcripts, which are read too; group by `subagent` to see how much of your tokens and spend they take.
- Lines written and replaced are estimated from the Edit, MultiEdit and Write tool calls (the new text's lines and the old text's lines). They are not a diff.
- Time per model is the model that produced the most output in that minute; minutes with no transcript show `(none)`.
- `work` and `role` split activity and sessions by [structured work](work.md). `work` is the work item's title and a short id, so a work item's manager and worker add up under it, and the Tokens and Workflow tabs in the Mac app list spend and time per work item. `role` is `manager`, `worker`, `quick` or `ordinary` for every other session. Both read `(none)` for a transcript Guild never started.
- Session time spent working, waiting and waiting for approval comes from the status changes Guild logs from now on, so older sessions show zero for it. Commit size and a pull request's time to merge, size and labels fill in the next time a session's activity refreshes.

## Business report

For a business reader rather than a developer: units are requests, dollars and hours, and there are no tokens, sessions, models or branches in it. The Mac app shows it as the Report; `guild analytics report [--day|--week|--month|--quarter|--year] [-p N]` prints a short summary (`--json` the whole report, `--csv` the request list).

`GET /v1/analytics/business?period=day|week|month|quarter|year&page=N[&format=csv]` (default `month`; page 0 is the current window, 1 the one before; quarters and years are calendar ones, in local time). Every number comes with `previous`, the same figure for the window before. `format=csv` returns the `requests` list as `text/csv` with the same columns as the JSON rows. The response is described in [`api/openapi.json`](https://github.com/nickreck/Guild/blob/master/api/openapi.json); the parts are:

- `headline`: requests `delivered`, `cancelled` and `in_progress` (open at the end of the window), `spend_usd`, `cost_per_delivered_usd` (what the requests delivered in the window cost over their whole life, divided by how many), `avg_lead_time_sec`, `owner_sec` (your time), `agent_sec`, `agent_hours_per_owner_hour` and `waiting_on_you_sec` (open questions plus approvals waiting for you).
- `budget`: this calendar month's spend on requests, projected linearly to month end, and the month budget (the total of the `monthly_budget` setting, `null` when none is set).
- `spend_by_project`, `spend_by_type` and `spend_by_stage`. Stages are planning (the master's session), building (builders), checking (reviewers) and redoing work. Redoing work is what builders and reviewers spent after a piece's first attempt (a retry or an escalation) and on fix rounds after a review asked for changes; it comes out of building and checking, so the four add up to the total. `rework` gives its dollars and share of the spend.
- `time_by_type`: for the requests delivered in the window, average lead time and where it went. Lead time is split so that each moment is in exactly one stage, in this priority: waiting on you (an open owner question), awaiting approval (an approval request not yet answered), checking (a review running, or the request being verified), building, planning. The parts add up to the lead time. This is `StageTimeline` in `internal/analytics`.
- `weekly` (Monday weeks inside the window), `predictability` and `notes`. Predictability: how many delivered requests had an estimate and whether their spend landed within it, over it or under it; `first_try_pct` is the share of accepted pieces with no rejection, retry or escalation; `merged_pct` the share of delivered pull requests that are merged.
- `requests`: every request that was created, delivered or cancelled in the window or was in progress during it. Spend, your time and agent time on a row are over the whole life of the request, and so can be larger than its share of the window. `state` is `delivered`, `cancelled` or `in_progress`.

Your time is the typed and viewed time on the request's sessions (master, builders, reviewers) plus the time its page was on screen in the Mac app (the app sends `work_ids` to `POST /v1/viewing` for that). Within a minute it is the larger of typed and viewed across those, never more than 60 seconds.

A request's type is chosen by the master when it completes the work (`complete_work`, see [the factory](factory.md#request-type)). Work that ended without one (cancelled, or older than the tag) is guessed in the report from its piece kinds and shown with `type_source` `guessed`; the guess is not stored. Open untagged work reads "Not tagged yet". Time by stage is only known for requests run since the request log recorded phases.

The `requests` dataset in Explore has one row per request, with the project, type, who chose the type, state and shape as dimensions, and the report's numbers (inside the window) as measures, so any figure in the report can be traced:

```bash
guild analytics explore requests --by type --measure requests,delivered,spend,rework_spend,avg_lead_time_sec --month
```

### Delivery report

The same Report sheet has a second view for a project manager: "Delivery" (the default) next to "Costs" (the report above). It says what is in flight and whether it is on track, what is stuck and on whom, when things will land, where requests wait, how much the scope changes and how reliable delivery is, in plain words (requests and errands; no tokens, sessions, models or branches). `guild analytics delivery [--day|--week|--month|--quarter|--year] [-p N]` prints a summary (`--json` the whole report, `--csv` the in-flight list).

`GET /v1/analytics/delivery?period=day|week|month|quarter|year&page=N[&format=csv]` takes the same window as the business report and reuses its request facts and `StageTimeline`. Empty lists are `[]`. The parts:

- `now` is as of now, not tied to the window. `in_flight` has one row per open request: `stage` (`planning`, `awaiting_approval`, `building`, `checking` or `waiting_on_you`, with `stage_label` in words), `age_sec`, `tasks_total` and `tasks_done` (merged or skipped), `expected_finish_p50` and `expected_finish_p85` and `health` with `health_reasons`. `waiting_on_you` is `{count, oldest_sec, items: [{id, title, project, kind: approval|question, since, wait_sec}]}`. `projects` has per project the open, blocked, at-risk and waiting counts, requests delivered in the window, their average time to finish and the worst health of its open requests.
- Expected finish is now plus what is left of the p50 and p85 time to finish (created to delivered) of delivered requests of the same type, or of all types when the type has fewer than 3, less the request's age and never earlier than now, as local `YYYY-MM-DD` dates. Both are `null` with fewer than 3 delivered requests to learn from. Percentiles are nearest-rank.
- Health: `blocked` when an errand is blocked or failed, or an open owner question is of kind `piece_blocked`, `piece_failed`, `merge_conflict` or `pr_failed`. Otherwise `at_risk` when the oldest approval or question has waited more than 24 hours, a `stalled` entry was written in the last 24 hours, the request is older than the p85 of similar requests, or its spend is above its estimate's high end. Otherwise `on_track`. `health_reasons` says why in plain sentences.
- `headline` (each with `previous`): `started`, `finished`, `throughput_per_week`, `cycle_time_p50_sec`, `cycle_time_p85_sec`, `avg_approval_response_sec` and `avg_answer_response_sec` (for approvals and questions asked in the window and since answered), `plan_changes_after_approval` (requests in the window whose plan was revised after its first approval), `first_try_pct` and `delivered_not_merged` (requests delivered in the window whose pull request is not merged).
- `flow.weekly` is requests started and finished per Monday week; `flow.wip_daily` is how many requests were in each stage at the end of each day (planning, waiting on you, building, checking, from `StageTimeline`).
- `cycle_by_type`: delivered count, p50 and p85 time to finish per type. `bottlenecks`: for requests delivered in the window, each stage's average time and share of the time to finish (planning, waiting for your approval, building, checking, waiting on your answers); `blocked_task_sec` is the time errands sat blocked on an open `piece_blocked` question.
- `scope_quality`: average errands per request, errands added after approval (errands in the latest plan that were not in the plan version first approved), review rounds per errand, and the window's merge conflicts, failed errands, escalated errands and plan revisions (version 2 onwards).

## Forecast accuracy

How close are Guild's forecasts, and are they getting better? Guild makes three kinds: the **time to finish** of an open request (the Delivery tab's expected finish dates), the **cost of a request** and the **cost of a task** (the estimate the plan was approved with). Guild writes each one down when it is made, and when the real outcome is known it scores them with [evalkit](https://github.com/nickreck/Guild/tree/master/evalkit), a small standalone Python engine in this repository that does the arithmetic. Numbers are always scored by code, never by a model.

### What is captured, and when

Every forecast is a row in `~/.guild/eval/eval.db`, a database of its own (not `guild.db`) that refuses updates and deletes: a forecast is what was said at the time and is never rewritten. A row has the request (and task), the target (`remaining_sec`, `request_cost_usd`, `piece_cost_usd`), the predictor and its version, when it was made, the event that triggered it, a point value, a range or P50 and P85, and the inputs it used.

- **Finish forecasts.** After every event in an open request's ledger (a phase change, an approval asked or given, a question asked or answered, a task started, merged or failed, a review, the plan graded) Guild records one forecast per predictor, as the request stands then. Repeating the capture for the same event adds nothing. Two predictors run:
  - `delivery.expected_finish` version 1 is what the Delivery tab shows: the P50 and P85 of how long delivered requests took, less the request's age, never below zero. Its forecast says "how much is left", which is the date shown.
  - `delivery.remaining` version 2 runs in shadow: it is captured and scored but is not shown on the Delivery tab. It knows the stage the request has reached (planning, awaiting approval, building, late in building, integrating) and compares the request with delivered requests that were at the same stage, counting only the time that was left from there.
- **Cost forecasts.** These are read from the ledger, where every estimate Guild made was written down with its low, base and high: the `routing` entry of each task, the `plan_graded` entry (the request's total), and the `piece_started` and `piece_escalated` entries. At start the daemon reads the ledger of every request, closed ones too, so estimates made before this feature are scored as well. Estimates made before the base was recorded have a point value only where it can be derived exactly from the range, never otherwise.

### Recorded and reconstructed

A **recorded** forecast was made by Guild at the time. A **reconstructed** forecast was computed later by a [backtest](#backtests) from the history as it stood then. They are different things and are never mixed for the same predictor: the report scores only recorded forecasts (or, with `run`, the forecasts of one backtest). Time forecasts did not exist before this feature, so for older requests only a backtest can say what a forecast would have been; a request that started before capture began has no recorded finish forecast, and the report counts it.

### One vote per request

A request with hundreds of forecast updates must not outweigh one with two. Every number counts each request once: its forecasts share one vote. A request still in progress is **pending**, not a failure: its actual is not known, so its forecasts are not scored, except that a quantile already passed is a **known miss** (a P50 of "3 days left" made 5 days ago for a request that is still open has been missed whatever happens next). Cancelled requests are left out of every number and only counted, because nothing was delivered to compare with. A request with some work that has no price is left out of the cost numbers and counted.

The cohort of a period is the requests delivered in it plus the requests open at its end. The actual of a finish forecast is the time from the forecast to the delivery. The actual cost of a request is the priced spend of its sessions up to delivery, split into planning, building, redoing work and checking; spend after delivery is shown apart and is not part of the actual. The actual cost of a task is the spend of its builders up to the merge.

Cost is scored for the estimate in force when the plan was approved (requests) or the task started (tasks). Later revisions are kept and shown by stage, not in the headline numbers. Finish forecasts are scored at every event.

### The metrics, and how to read them

Errors are predicted minus actual, so **positive is too high**: for a finish forecast, too far in the future; for a cost forecast, too expensive. Segment tables and differences between groups are **correlations, not causes**: a type of work that is harder to predict may simply be rarer.

| Metric | Meaning |
| --- | --- |
| bias | The average error. Positive: forecasts run high (pessimistic). Negative: they run low (optimistic). |
| MAE | The typical miss in the target's unit (seconds, dollars), ignoring direction. |
| RMSE | Like MAE but large misses weigh more. Much larger than MAE means a few bad misses. |
| percentage error | MAE as a share of the actual, left out for actuals below a floor (one minute; fifty cents) because a small actual makes any miss look enormous. The median (mdape) is steadier than the mean. |
| typical ratio | The geometric mean of forecast over actual. The headline for cost: the CLI says "requests came in at 1.4x the estimate" when the ratio is about 0.71 (the estimate was low). 1.0 is unbiased. |
| range coverage | How often the real cost landed inside the stated low to high range. The range is meant to hold most outcomes. Shown with at least 10 requests. |
| range width | The average width of the range, in dollars. Wide ranges are easier to hit. |
| calibration | Whether a P50 held for half of the requests and a P85 for 85 in 100. Shown with its 95% interval (Wilson) and only with at least 10 requests, because few requests give a wide, unreliable interval. A P85 that holds 60 times in 100 is optimistic. |
| pinball loss | How far a stated quantile was from the actual, weighted so that an optimistic P85 costs more than a pessimistic one. Lower is better. Compare predictors with it. |
| comparison | A predictor against another on the same requests: for how many requests it was better, worse or the same (lower error is better) and a sign test. It is evidence only when there are enough requests; fewer than 10 are flagged. |

Any group of fewer than 10 requests is marked low-sample and its calibration and coverage are left out. With a small history of delivered requests many numbers will be flagged for a while.

The report breaks the numbers down by the stage the request was at when the forecast was made (`horizon`), type of work (the master's tag, or a guess from the task kinds for open requests), grade, number of tasks, size of the actual, model, effort and month made.

### Judging the shadow predictor

The new finish forecast (`delivery.remaining@2`) is paired with the current one (`delivery.expected_finish@1`) for each request and each event, and compared on the absolute error and on the pinball loss of the P50 and P85. Consider promoting it when, over a few months of requests, it is better for clearly more requests than it is worse (the comparison is not flagged low-sample and its sign test is small), its calibration is no worse than the current forecast's, and the stage table shows it is not winning only at one stage. A better average from a few large requests is not enough. Promoting it is a code change; the Delivery tab keeps showing version 1 until then.

### Backtests

`guild analytics backtest` replays history: for every request created in a window, at its creation and after every event, it runs the predictors on the history **as it stood then**: only ledger entries and spend dated up to that moment, only requests delivered by then, pieces rebuilt from the plan entries of that moment, and never the fields that change over time (the request's final type, phase, or task rows). The forecasts are saved as reconstructed under a run whose id comes from the parameters and the rows read, so the same backtest over the same history is the same run and writes nothing new. `--predictor factory.estimate.current_table` also re-prices the estimate of every task with today's token table, answering "would the table I have now have done better?". The report of that backtest (`guild analytics forecasts --run ID`) shows the re-priced estimates beside the estimates recorded for the same tasks and compares them task by task: the re-priced ones use today's prices and table, and the recorded ones are what Guild said at the time. Only tasks are re-priced, so the cost of a request has no such comparison.

A backtest answers "what would this forecast have said, and how close would it have come" for a change to the forecasting code. Its limits: history is small (20 to 100 delivered requests), so the first requests have nothing to learn from; it replays the ledger, so anything the ledger did not record is not in it; and a reconstructed forecast is a computation, not what Guild said. Score a backtest with `guild analytics forecasts --run ID`.

### Reading it

- `guild analytics forecasts [--day|--week|--month|--quarter|--year] [-p N] [--run ID] [--csv|--json]` prints plain sentences with the number of requests behind each, for example "Cost: requests came in at 1.4x the estimate (12 requests). 7 of 12 landed inside the range." `--json` is the whole report; `--csv` is one row per scored forecast with the columns `work_id, piece_id, target, predictor, predictor_version, made_at, trigger, horizon, point, low, high, p50, p85, status, actual, error` (`status` is `final` or `pending`; `actual` and `error` are empty while pending).
- `guild analytics backtest [--from DATE --to DATE] [--predictor NAME ...]` runs a backtest; `--list` lists them and `--run ID` shows one.
- `GET /v1/analytics/forecasts`, `GET /v1/eval/forecasts`, `POST /v1/eval/backtests`, `GET /v1/eval/backtests` and `GET /v1/eval/backtests/{id}` are in the [API](api.md). The Mac app shows the report in Analytics, Forecasts.

The report carries, for each target and window, evalkit's report (every metric above, per predictor, per segment) and each predictor's overall numbers for the window before; `cost_gap` (the mean estimate against the mean actual, with the actual split by stage); and `counts` of the requests that are finished, in progress, cancelled, without a forecast and without a price.

### Python and `evalkit_command`

The arithmetic runs in a Python process, one per target and window (a fraction of a second each), so the report needs **python3 3.9 or newer** on the machine. On macOS `/usr/bin/python3` comes with the Command Line Tools (`xcode-select --install`). Guild carries evalkit inside its binary, unpacks it once per version under `~/.guild/eval/evalkit/` and runs `python3 -m evalkit`; the standard library is all it needs. Without python3 (or when it is too old, or the run takes more than a minute, or fails) the report answers with a plain sentence saying so, while capture, the Delivery tab and everything else keep working; `guild doctor` shows whether python3 was found. To use an evalkit you installed yourself, set `evalkit_command` in [settings](settings.md) to its command line, for example `guild config set evalkit_command "/opt/venv/bin/evalkit"`.

## Commission events

Every commission (see [Work](work.md)) leaves one time-ordered stream of events: what the master, the builders and the reviewers did, what you were asked and how you answered, and every work tool call an agent made. It is meant to be exported and fed to predictive analytics or an eval engine, so it is generous and its format is stable. Nothing is written twice: the stream is read from the ledger, the session history, the tool-call log and the usage rows, and a deleted session keeps its model and role because the ledger records them.

Read it with `GET /v1/work/events` (every commission, paged), `GET /v1/work/{id}/events` (one commission, whole) and `GET /v1/work/summaries` (one row per commission), or `guild work events` and `guild work summaries` ([Command line](command-line.md)). `since` is RFC3339 or a duration such as `30d`. `limit` is 1 to 5000 (default 1000); `next_cursor` is opaque, empty on the last page, and goes back as `cursor`. Message text is left out unless you ask for it (`text=1`, `--text`).

### JobEvent

| Field | Meaning |
| --- | --- |
| `schema_version` | `1` |
| `id` | Stable: `ledger:<id>`, `session:<session>:<n>`, `tool:<id>` or `usage:<key>` |
| `work_id`, `at` | The commission and when it happened (UTC, millisecond) |
| `kind`, `source` | What happened (below); `ledger`, `session`, `tool_call` or `usage` |
| `actor_role` | `manager` (the master), `worker`, `reviewer`, `owner` or `system` |
| `session_id`, `piece_id`, `plan_version`, `round` | Where it belongs, when known |
| `model`, `effort` | Of the session; from the ledger first, then the session row |
| `duration_ms` | On the closing event of a pair (below); 0 when it does not apply |
| `cost_micros`, `input_tokens`, `output_tokens`, `cache_read_tokens`, `cache_write_tokens` | On `usage` events |
| `ok` | `true` or `false` on tool calls, `null` otherwise |
| `title`, `body`, `attrs` | A short line; the text (only with `text=1`); everything else the entry carried |

### Kinds

- **Ledger** (`source: ledger`): the ledger kinds of [Work](work.md#the-ledger) as they are, among them `phase`, `session_started`, `model_changed`, `session_relaunched`, `owner_question`, `owner_answer`, `approval_request`, `approval`, `consult`, `consult_answer`, `consult_held`, `directive`, `piece_started`, `piece_done`, `piece_merged`, `piece_failed`, `piece_escalated`, `review_requested`, `review_started`, `review` and `deliverable`.
  The cost estimate is in the `attrs` of four of them, in micro-dollars: `est_low_micros`, `est_base_micros` and `est_high_micros` on `routing`, `piece_started` and `piece_escalated`, and `estimate_low_micros`, `estimate_base_micros` and `estimate_high_micros` on `plan_graded`. See [Work](work.md#the-ledger).
- **Session** (`source: session`): `session.prompt`, `session.status` and the other session history kinds, with `attrs.from`, `attrs.to` and `attrs.detail`.
- **`tool_call`**: one per work tool call an agent made, allowed or refused: `attrs.name`, `attrs.args_bytes` (the size of the arguments, never their contents) and `attrs.error`. An agent's own Read, Bash and Edit calls are not events; they are counted per session in the summary.
- **`usage`**: one per priced usage row of a commission's sessions, with `attrs.tool`, `attrs.scope` and `attrs.cost_source`.

### How durations are paired

A duration is written on the event that closes the pair:

| Opens | Closes (carries `duration_ms`) |
| --- | --- |
| `owner_question` | `owner_answer` |
| `approval_request` | `approval` |
| `consult` | `consult_answer` |
| `review_requested` | `review`, matched by piece and round |
| `piece_started` | `piece_done` or `piece_failed` |
| `phase` | the next `phase` |
| `session.prompt` | the next `session.status` that is not `working` |
| `tool_call` | itself: its own duration (for `consult_manager`, the wait for the answer) |

### Pricing

Spend in the stream and in the summaries is the stored cost of a usage row when it has one, then the price table, then the built-in catalog. The business report is unchanged.

### JobSummary

One row per commission, oldest first: `work_id`, `title`, `repo`, `shape`, `type`, `autonomy`, `review_rounds_setting`, `created_at`, `ended_at`, `final_phase`; the times `lead_time_sec` and its stages `planning_sec`, `awaiting_approval_sec`, `building_sec`, `checking_sec`, `waiting_on_you_sec` (they add up to the lead time); `plan_versions`, `plan_grade`, `pieces`, `est_low_usd`, `est_high_usd`, `spend_usd`, `rework_spend_usd`; the counts `review_rounds_total`, `review_rounds_max_per_piece`, `reviews_changes_requested`, `consults`, `consults_held`, `directives_to_builders`, `owner_questions`, `owner_answers`, `median_owner_wait_sec`, `approvals`, `rejections`, `escalations`, `merge_conflicts`, `relaunches`, `tool_calls`, `tool_call_errors`, `agent_turns` (prompts sent to a session); and `models_by_role`, `input_tokens` and `output_tokens`.

### Stability

Within `schema_version` 1 fields are only ever added. Removing or renaming a field, or changing what it means, is `schema_version` 2. Event kinds and `attrs` keys can be added too, so read what you know and ignore the rest.

### Commission steps in Explore

The Explore dataset **Commission steps** has one row per event. Group by `job`, `project`, `kind`, `role`, `model`, `effort`, `piece`, `source` or `ok`; measures include `steps`, `duration_sec`, `cost`, `input_tokens`, `output_tokens`, `tool_calls`, `tool_errors`, `review_rounds`, `consults` and `relaunches`.

## What is collected

Everything is stored on your machine in the daemon's database.

| Data | From | Detail |
| --- | --- | --- |
| Time | Live use, transcripts, git | Per minute: typing, watching, agent working |
| Tokens and spend | Transcripts, Grok snapshots | Per minute, model and effort: input, output, cache read and write, thinking, service tier, web searches |
| Tool use | Transcripts | Per tool name: calls, errors, refusals, lines written and replaced |
| Conversation shape | Transcripts | Prompts and their length, replies, turns and their duration, thinking time, compactions, API errors, entry point, permission mode, sub-agent work |
| Session lifecycle | Guild | Created, every status change, prompts sent, close, reopen, exit, model fallback |
| Commits | git | Author, time, lines and files changed |
| Pull requests | GitHub | State, draft, review decision, CI and failing checks, comments, size, author, labels, created, merged and closed times |
| To-dos | Guild | Created, finished, priority, tags, linked session |
| Meetings | Your import | Time, repo, category, out of office |
| Memory use | Guild | Every recall a hook injected and every memory tool call: kind, session, repo, the prompt or query (first 200 characters), how many items came back and which ids |

Message text, code and file paths are never stored: transcripts are read for counts, names and lengths only.

## History import

Before Guild existed you still used the agents. The daemon reads that history at start and every 30 minutes, and `analytics import` or `--refresh` does it on demand. It is incremental and idempotent: a file is read only from where the last run stopped, and a minute is never counted twice.

| Source | Where | Counted as |
| --- | --- | --- |
| Claude Code | `~/.claude/projects/*/*.jsonl` and each session's `subagents/*.jsonl` | Your typed prompts, reading time and agent activity, plus tokens, tool calls, edits and errors |
| Grok | `~/.grok/sessions/*/prompt_history.jsonl` | Your prompts and the reading time after them |
| Git | `git log --all` of each repo you added, for commits by the repo's `user.email` | One minute of typing per commit |

Rules:

- Each line is read for its time, folder, branch, session id, model, token usage, tool names, error flags and the length of what you typed or an edit wrote. What a message or file says is never stored.
- Only repos in your saved list count (added with `repo add` or `repo clone`), including their linked worktrees and Guild's own worktrees. Folders found through `repos_dir` alone are not imported until added.
- A prompt counts as one minute typing, the next 10 minutes as reading, and agent lines as agent minutes with gaps of up to 3 minutes bridged. Each counted minute is a flat 60 seconds because the sources have no finer clock.
- A minute the live log already saw in a repo is never replaced by history; the history still contributes its prompt and tool-call counts.
- A commit is dropped when an agent was active in the repo within 10 minutes, because the agent probably made it.
- A conversation that Guild ran is attached to its Guild session. Others appear as history-only sessions.
- `--no-history` leaves all of this out. When history contributed, the report says how much.

Cursor history and memory history are not imported.

## Meetings

Import meetings from a JSON file, a list of objects (or `{"meetings":[...]}`) with `title`, `start` and `end` as RFC 3339 times, and optionally `id`, `repo`, `kind` (`meeting`, the default, or `ooo`) and `category`:

```json
[{"title": "Planning", "start": "2026-12-14T10:00:00-05:00", "end": "2026-12-14T10:30:00-05:00", "repo": "api", "category": "Pricing (1006802)"},
 {"title": "Out of office", "kind": "ooo", "start": "2026-12-15T09:00:00-05:00", "end": "2026-12-15T17:00:00-05:00"}]
```

```bash
guild meetings import meetings.json
guild meetings ls [--json]
guild meetings clear
```

A meeting is counted once, as the meeting, for exactly the seconds it covers. Your typing or watching inside it is counted as overlap and removed from repo hours; agent time is not touched. A meeting with a `repo` is attributed to it; without one it appears under `(meetings)`. Importing the same `id` again updates it. A meeting without an `id` gets a stable one made from its start, end and title (title compared without case or surrounding spaces), so importing the same file again replaces those meetings instead of duplicating them. A repo change on re-import updates the existing meeting.

### Out of office

A block with `"kind": "ooo"` is its own category, `Out of office`. If you worked during it, that still counts as work, and only the unworked rest of the block is out of office. A meeting inside it counts as the meeting. The report gives `overview.out_of_office_sec` and `overview.worked_out_of_office_sec`, a per-day `time[].ooo_sec`, and an `(out of office)` row in the Hours CSV. Out of office is left out when you filter by `--repo`.

### Timesheet categories

`categories` in the JSON (and the "timesheet category" table in the Activity view) groups time by category: `{category, work_sec, meeting_sec, ooo_sec, total_sec}`, largest first. Map repos to categories with the `timesheet_categories` setting:

```bash
guild config set timesheet_categories.my-repo "Pricing (1006802)"
```

A repo with no entry is its own category. A meeting uses its own `category`, else its repo's category, else `Meetings (no category)`. A repo's work excludes its meeting time, which is counted under the meeting's category.

## Known gaps

Cursor and memory history are not imported: Guild runs only Claude Code and Grok, so history comes from Claude Code transcripts, Grok prompt logs and git, and only for repos you added with `repo add` or `repo clone`.
