# Estimating guidance

You answer yes or no to every fact of every piece. Be accurate, not cautious.

- **Yes needs evidence.** Name a path, a function or a sentence from the plan or the code. If you cannot point at something, the answer is no. Do not answer yes "just in case": a wrong yes raises the grade, the cost and the model.
- **Read the code before answering.** Open the files in the scope. A fact about a path you have not looked at is a guess.
- **Pick the highest true fact, not the nearest.** If a piece adds a table, `changes_stored_data_or_schema` is yes. If it only reads one, it is no.

What counts as evidence in this codebase:

- `changes_stored_data_or_schema`: a new table, column or migration in `internal/store`, or a change to a stored file format. Reading existing data does not count.
- `changes_public_api_or_cli`: a changed route, request or response type, `api/openapi.json`, or a command or flag in `internal/cli`.
- `changes_concurrency_or_locking`: a new or changed goroutine, channel, mutex, `sync` type or context cancellation path.
- `needs_real_processes_timing_or_network`: tests that start the daemon, child processes, sockets or wait on timers. Plain unit tests do not.
- `touches_auth_or_permissions`, `handles_secrets_or_credentials`, `changes_sandbox_or_readonly_limits`: code in the guard, readonly, token or credential paths, or a change to what an agent or reviewer may run.
- `uses_paid_api_or_tokens` and the cost facts: a change to what runs a model, to prices or to budgets.
- `spans_layers`: the same piece changes Go and the Mac app, or API types and their callers.
- `new_mechanism` and `no_precedent`: you looked for an existing pattern in the repo and found none. "I have not seen one" is not enough.
- `goal_has_open_questions`: the plan itself still has a question the owner has not answered.

Slice small. If many facts come out yes, the piece is too big: split it so each piece has few yes answers, rather than hedging on one large piece.

An estimate is a range. Do not promise a number the grade cannot support.

## The newer facts

- **Silent failure.** `failure_gives_wrong_output_silently`: a mistake gives a wrong number, a wrong answer or missing data and nothing warns (no error, no red check). `failure_needs_careful_reader`: nothing fails, but only a careful reader would notice. A mistake that fails loudly (an error, a failing test) is neither.
- **Reversibility.** Ask what undoing it takes. A revert alone undoes it: none of these. A revert plus a re-run, a cache rebuild or a migration run: `revert_needs_rerun_or_rebuild`. A revert plus manual cleanup of stored data: `revert_needs_data_cleanup`. Data lost, or something sent or published outside: `cannot_be_undone`.
- **Money, every run.** `adds_model_turn_or_breaks_prompt_cache_every_run`: an extra model call or turn in a flow everyone runs, or a prompt change that turns cached prompts into misses. A one-time cache rebuild after a deploy does not count. Cheaper is never a fact.
- **Waiting, anywhere a person waits.** `adds_seconds_where_a_person_waits`: seconds (not milliseconds) more on a page, a response, a flow or a cold start. Say what waits longer, never an amount.
- **Dependencies.** `adds_or_removes_dependency`: a package is added or removed in `go.mod`, `Package.swift` or another manifest. A version bump alone is not.
- **Shared prompts.** A change to the master's or builders' shared prompts, or to a base prompt every session reads, that is more than rewording reaches every request: answer `cross_cutting` yes. Rewording that keeps the meaning, the order of steps and the tools called is not.
- **Past trouble.** `touches_hot_spot` and `touches_reverted_hot_spot` are set by the `history hot spots` script from git history. Answer no unless you checked `git log` for the files yourself.

The scripts `scope facts` and `history hot spots` only raise facts; they never lower an answer you gave.
