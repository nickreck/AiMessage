# Events

Guild's hook command is what an agent calls to report what it is doing. `guild hook EVENT` reads the agent's JSON from stdin, never prints an error to the agent, and exits 0 when the daemon is not running.

## Hook events

| Event | Sent by | What it does |
|---|---|---|
| `working`, `waiting`, `approval` | Claude and Grok hooks | Sets the session's state. |
| `prompt` | `UserPromptSubmit` | Marks the session working and recalls memory. |
| `stop` | Claude `Stop` | Marks the session waiting, runs memory capture, then the **tokens enricher**. |
| `session-end` | Claude `SessionEnd` | Runs the **tokens enricher**. |
| `cursor-stop`, `cursor-response` | Cursor `stop` and `afterAgentResponse` | Runs the **tokens enricher** on that generation's token counts. |
| `session-start`, `context`, `capture` | memory | See [Memory](memory.md). |

Claude's hook settings are written for each session by Guild. For Cursor, point its `stop` and `afterAgentResponse` hooks at `guild hook cursor-stop` and `guild hook cursor-response`, with `GUILD_SESSION` set if the generation belongs to a Guild session.

## Token enrichment

The tokens enricher adds real token usage and a list-price cost to a finished turn. It prints nothing, waits at most 8 seconds, and sends nothing when there is no real usage. Its errors go to `~/.guild/logs/hooks.log`, never to the agent.

| Field | Meaning |
|---|---|
| `method` | `claude-transcript-v1` or `cursor-native-v2` |
| `scope` | `session_total` (Claude: everything the session has used so far) or `turn` (Cursor: one generation) |
| `input_tokens`, `output_tokens`, `cache_read_tokens`, `cache_creation_tokens` | Real counts. Cache creation is split into `cache_creation_5m_tokens` and `cache_creation_1h_tokens` |
| `cost_usd` | The list-price estimate. Absent when nothing was priced; never `0` by guesswork |
| `reported_cost_usd` | A cost the source reported itself, kept apart from the estimate |
| `model` | The most recent model |
| `unpriced_models` | Models counted in tokens but without a price; `cost_usd` is then a lower bound |
| `plan`, `basis`, `tier` | How it was priced: `api` or `cursor-teams`, the price source, and `standard`, `long-context` or `+token-rate` |
| `max_mode`, `context_window` | Cursor's own flags, when it sends them |

**Claude** totals the session's transcript and its sub-agent transcripts, pricing each message with its own model. The Claude enrichment refreshes the daemon's transcript read; it is not stored as a second row, because every message is already recorded once. **Cursor** is stored as one usage row per generation, keyed by `generation_id`.

The daemon revalidates what a hook sends (ids, ranges) and prices it again itself, so a hook cannot set a cost. See [Models and budget](models-and-budget.md) for where the numbers come from and the limits on what is read.

## Daemon events

`GET /v1/events` streams session changes to the Mac app and `guild`. See [API](api.md).

A `work` event, `{"id": WORK_ID}`, is published on every change to a [structured work item](work.md): refetch `GET /v1/work/{id}` and the ledger entries after your last cursor. Events can be dropped for a slow client, so a client also refetches when the stream reconnects. A new question, approval request (a plan, a plan revision or a budget approval to start the worker), stall, violation or completion also raises a `notify` event with `kind: "work"` and `entry` naming the ledger entry kind. A worker's consults, answers and idle notices are ledger entries and raise only the `work` event.

A `bugs` event is published when a [bug report](api.md#route-groups) is filed or changes (its triage, link or status): refetch `GET /v1/bugs`.

A `links` event, `{"id": LINK_ID, "from": ID, "to": ID}`, is published when a [link between work items](links.md) is added, kept or removed (`from` and `to` are the two items' ids): refetch `GET /v1/links?item=ID` for either end. When an end is a commission, a `work` event for it follows, so its page reloads.

A `cloud` event is a [cloud sync](cloud-sync.md) change. Its presence form, `{"repo": "owner/repo", "presence": "changed"}`, says who else is looking at that repo's commissions and sessions changed: refetch `GET /v1/cloud/presence`. It is published only when that list changes, and when the repo's feed closes, which empties it. The other forms are `{"repo", "kind", "id"}` for a mirrored record, `{"repo", "command", "status"}` for a command's result and `{"status": "changed"}` for the sign-in and the repos synced.

A `chat` event is one change to a chat session's conversation: `session` (the session id), `seq`, `epoch` and `type`, which is `message` (a message was added or changed; replace it by id), `status` (working or idle; the end of a turn carries the running `totals`), `permission` (a tool call or a question waits for an answer), `resolved` (that request was answered or withdrawn), `info` (the agent's model or permission mode), `commands` (the agent's slash commands; the list replaces the one before), `totals` (cost and tokens so far, while a turn runs), `progress` (how far the agent is through its own task list: `done`, `total` and `current`; absent when the list is now empty) or `exit`. A client fetches `GET /v1/sessions/{id}/chat` for the whole conversation first and applies events with a higher `seq`; a missing number, or a different `epoch` (the agent was restarted), means fetch it again.
