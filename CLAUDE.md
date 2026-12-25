# Guild

The app is called Guild, and so are the code, the command (`guild`) and the data folder (`~/.guild`).

## Commits and pull requests

- Commit every change you make as soon as it is done and verified (build and tests pass), one commit per logical change, with a message that says what changed and why.
- Push every commit to the branch's draft pull request right after committing. If the branch has no PR, open one as a draft (`gh pr create --draft`) with a title and description that say what the work is. Never work on `master` directly: if the current branch is `master`, or its PR is already merged or closed, create a new branch first and open the draft from that.
- Every PR must ALWAYS carry exactly one release label, set the moment you open it and re-checked on every push (`gh pr view --json labels`) (`gh pr create --label patch`, or `gh pr edit N --add-label patch`): `major` (breaking), `minor` (new feature), `patch` (fix or small change) or `no-release` (CI, docs, nothing to ship). The `Release label` check fails without one, and the label decides the version bump on merge. If you open a PR without it, add it immediately. When unsure, `patch` for fixes and `minor` for features; the user may change it.
- Give every PR a meaningful body: what changed and why, how it was checked, and what was not checked. Never leave a placeholder. Update the body (`gh pr edit --body-file`) whenever you push more work, so it always describes the whole PR.
- Keep the PR a draft while work continues. When the work is done and every CI check on the draft PR has passed (`gh pr checks <N>`; a pending check means wait, a failing one means fix), mark it ready with `gh pr ready`. Never merge it. Say in the PR body what the owner may want to check in the preview build (docs/releasing.md, "PR previews"), as an engineer and, for UI changes, as a domain expert.
- Every change must pass all unit tests. Before committing, run the tests of what you changed (see Tests and Building). CI runs the full suites, and a PR is never marked ready while any check is failing or pending.
- Every change updates the docs and GIFs it affects (see Docs and walkthroughs), and the PR body lists them, or says none were affected.
- Every screenshot you take for a PR (snapshot-hook pictures of a UI change, as engineer and as domain expert) goes into the PR body, embedded as images, next to a description in words. Push the pictures to the `pr-screenshots` branch under `pr-<N>/`, never to the PR branch, and link them by the full commit id (the repo uses SHA-256 ids, 64 hex characters); docs/development.md, "Screenshots in pull requests", has the steps. If you took none, say so.
- Don't commit secrets or local settings (.env, .claude/settings.local.json).
- Subagents follow this too: when an agent finishes a change, it commits and pushes it.

## Docs and walkthroughs

Every change updates every doc it makes out of date:

- README.md, CONTRIBUTING.md and every page under `docs/`.
- The route summaries in `internal/daemon/openapi.go`, with `api/openapi.json` regenerated.
- The help text in the Mac app (tooltips, empty states, captions, settings descriptions).
- Every GIF in `assets/` whose screens the change alters. Record GIFs with the procedure in docs/development.md, "Recording the GIF walkthroughs".

The PR body lists the docs and GIFs you updated, or says none were affected.

## Memory

- Before any non-trivial work, call `memory_search` yourself with the task (the hook-injected recall is picked from the prompt text alone and can miss things). Say which entry ids you relied on. Search again when the work moves to a new area, before deciding something a past decision may cover.
- Save decisions, lessons and preferences with the `record_*` tools when they come up. The Analytics > Memory tab shows how often agents search against how often they save, so a session that only saves is visible.

## Tests

Every test must be isolated: no shared state, no dependence on order, no race conditions, and nothing left behind.

- A test builds everything it needs and removes it afterwards. Use `t.TempDir()` for files, `t.Setenv()` for environment (including `HOME`, `PATH` and `GUILD_HOME`), and `t.Cleanup()` for anything else it starts: stop daemons, servers and child processes, close databases and subscriptions.
- Unit tests never open SQLite. A test file without a build tag is a unit test: it gets a mock of the store (`internal/store/storetest`, generated from `store.API` by `go generate ./internal/store`; `storetest.HoldWork` makes one hold a work item in memory) and sets only the `...Func` fields it needs. Every test builds its own mock, so none shares state. A test that needs a real database (a store, memory or cloud-service test, or a flow through the daemon harness) lives in a file tagged `//go:build integration`; run those with `go test -tags integration <pkg>`. CI runs them as their own `integration` jobs. `TestUnitTestsOpenNoDatabase` fails if an untagged file calls `store.Open`, `memory.Open` or `sql.Open`. When you touch a test that needs only a little of the store, move it onto the mock.
- Never touch the real `~/.guild`, `~/.claude`, `~/.grok` or the network, and don't share a file, port or socket between tests.
- Process-wide state is shared state. A package-level cache or variable a test can fill must be reset at the start of every test that depends on it, and again in cleanup. After changing `PATH` or the binary paths, call `agents.ForgetCached()`, as the daemon tests do through `isolateAgents`. Don't add new package-level mutable state without a reset function tests can call.
- Don't assume timing. Never read a log or state once right after an async change, and never use a fixed `time.Sleep` to wait for something to happen: poll for the condition with a generous deadline (15s or more, since it costs nothing when the test passes). A short window is fine only for asserting that something does not happen.
- Don't use `t.Parallel()` in a test that sets environment variables or touches a process-wide resource.
- The `internal/daemon` tests run as up to 8 parallel processes (twice the CPU count) (`internal/daemon/shard_test.go`), because they set process-wide environment and cannot use `t.Parallel()`. `GUILD_TEST_SHARDS=1` turns that off; a `-run`, `-list`, `-bench` or profile run is never split.
- Don't run the full `-race` suite (`go test -race -shuffle=on -count=2 ./...`) as a routine check: it takes over 15 minutes and slows iteration. Before committing, run `go build ./...` and `go test` on the packages you changed, and `go test -tags integration` on them too when you changed anything that touches the store. CI runs `go test ./...` and `go test -tags integration`. Use `-race -shuffle=on` on one package only when chasing a flaky or concurrency bug; a test that fails under it is a bug to fix, not to retry or skip.

## Building

- Go: `go build ./...` and `go test` on the changed packages (for example `go test ./internal/analytics/`); keep `gofmt -l .` clean.
- Mac app: `export DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer` first, then `swift build && swift test` in `apps/mac`.
- Run a built Guild binary only with `GUILD_HOME=$(mktemp -d)` (short path): otherwise it shares the owner's daemon, and quitting it can stop that daemon and close the owner's Guild.
- After changing API types, regenerate `api/openapi.json` with `go run ./cmd/guild api-schema`.

## One view, two audiences

The Mac app has one view. Commissions (a master plans, builders build, reviewers check) and errands (one agent, straight away) are listed together and started from the same New menu. There is no second view to keep in step.

The setting `audience` (asked in the setup wizard, changeable in Settings, General) changes how much technical detail the user sees:

- **Engineer** (the default, also when `audience` is empty): sees the key hints everywhere (hint bar, tooltips, menus, palette, the Keys tab and the keyboard help), and the master raises architecture, testing and design decisions with technical detail.
- **Domain expert**: every key hint is hidden, but every key still works. The master asks only business and domain questions and tells them about technical consequences in plain words.

When you change the UI:

- Show a key hint only through the shared helpers (`model.tip`, the hint bar, the palette's hint column), so a domain expert never sees one. Don't print keys in your own strings.
- Keep wording plain enough for a domain expert; technical detail belongs where engineers look for it.
- In the PR body, say what to check in the preview build as an engineer and as a domain expert.
