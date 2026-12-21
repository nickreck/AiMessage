# Development

## Layout

| Path | Contents |
| --- | --- |
| `cmd/guild` | The `main` package. `version` here is overridable at link time |
| `internal/cli` | Command line, one shots, shell, attach, help text |
| `internal/daemon` | HTTP API over the Unix socket, route table, OpenAPI generator, usage and history loops, daemon notifications and log setup |
| `internal/logfile` | Size-capped rotating log writer behind `~/.guild/logs/daemon.log` |
| `internal/sessions` | Session manager: launch, status, retry, model change, restore |
| `internal/engine` | PTY process wrapper |
| `internal/agents` | Finding Claude and Grok, building their command lines |
| `internal/hooks` | The `guild hook` command and per-session hook settings |
| `internal/store`, `internal/config` | SQLite app database; the settings document |
| `internal/memory` | Memory graph, MCP server, search, ingest, embeddings, projects, wire |
| `internal/analytics`, `internal/usage` | Reports and history import; spend and budgets |
| `internal/ship`, `internal/github`, `internal/gitx`, `internal/issues` | Git, `gh`, pull requests, issue reports |
| `internal/ipc`, `internal/frames`, `internal/client`, `internal/events` | Socket, attach frames, daemon client, event bus |
| `apps/mac` | SwiftUI app: `Guild` (UI) and `AgentKit` (client, JSON, logic), with tests |
| `api/openapi.json` | Checked-in API contract |
| `scripts` | `build-mac-app.sh`, `smoke-test.sh`, `install-preview.sh`, `check-versions.sh`, `bump-version.sh`, `release-decide.sh`, `fetch-onnxruntime.sh` |
| `Casks/guild.rb` | The Homebrew cask |

## Build and test

```bash
gofmt -l .                       # must print nothing
go vet ./...
go test ./...
CGO_ENABLED=0 go build ./...     # must build without cgo
go run ./cmd/guild --help
```

Go 1.26 or later. Use `GUILD_HOME=/tmp/ac` (short path) when you run a development daemon so it does not touch your real data.

The Mac app needs a full Xcode, so point the build at it:

```bash
export DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer
swift build --package-path apps/mac
swift test --package-path apps/mac
```

The Swift integration tests build the Go CLI and run a real daemon in a temporary short-path home, so they need `go` on your path (or in `/opt/homebrew/bin` or `/usr/local/go/bin`); they skip when `go` is missing.

## Contract drift test

`ContractDriftTests` checks that every `/v1` call the app makes exists in `api/openapi.json` with the right method and fields, and fails if the app source mentions a path the test does not know. It needs no daemon:

```bash
swift test --package-path apps/mac --filter ContractDriftTests
```

## Regenerating the OpenAPI file

`api/openapi.json` is generated from `internal/daemon/server.go` (the route table) and `internal/daemon/openapi.go` (schemas and summaries). After changing routes or request and response types:

```bash
go run ./cmd/guild api-schema > api/openapi.json
go run ./cmd/guild api-schema | diff -u api/openapi.json -   # clean
```

## Building the app bundle

```bash
scripts/build-mac-app.sh        # writes dist/Guild.app, ad-hoc signed
```

The script builds the Swift app in release mode, builds the Go binary, and assembles `Contents/MacOS/Guild` (app) and `Contents/MacOS/guild-cli` (the CLI; the name differs because the volume is case-insensitive). It then fetches the ONNX Runtime into `Contents/Frameworks` and signs it. Environment:

| Variable | Effect |
| --- | --- |
| `VERSION` | Version stamped into the CLI (`-ldflags -X main.version`) and the plist; default: `internal/version/version.go`. A suffix (`1.2.3-pr7.45`) stays in the CLI; the plist short version drops it |
| `BUNDLE_VERSION`, `BUILD_NUMBER` | Override `CFBundleShortVersionString` and `CFBundleVersion` |
| `GUILD_PREVIEW=1` | Build `dist/Guild Preview.app`: bundle id `.preview`, data in `~/.guild-preview` |
| `GUILD_CLI_BIN` | Use this prebuilt CLI binary instead of running `go build` |
| `GUILD_NO_ONNX=1` | Skip bundling ONNX Runtime; memory uses hash embeddings unless a runtime is installed |
| `GUILD_REQUIRE_ONNX=1` | Make a failed ONNX fetch fatal (use for releases) |
| `GUILD_CACHE` | Cache folder for the downloaded runtime, default `~/.cache/guild` |

## Smoke test

```bash
scripts/smoke-test.sh                          # dist/Guild.app
scripts/smoke-test.sh "dist/Guild Preview.app"
EXPECT_VERSION=1.2.3 SMOKE_GUI=0 scripts/smoke-test.sh dist/Guild.app
```

It runs the bundle's own `guild-cli daemon` against a throwaway short-path `GUILD_HOME` (a stub `claude`, hash embeddings, as in `DaemonFixture`), waits for health, calls `/v1/health`, `/v1/models`, `/v1/repos`, `/v1/sessions`, `/v1/settings` and `/v1/sessions/preflight` (no repo), runs `guild-cli doctor`, stops the daemon, then launches the GUI binary for 10 seconds (`SMOKE_GUI_SECONDS`), checks it is still running and started its daemon, and kills it. `SMOKE_GUI=0` skips the GUI (no window server). Your real `~/.guild` is never used.

## Previews

`GUILD_PREVIEW=1 VERSION=1.2.3-prN.1 scripts/build-mac-app.sh` builds the same preview CI makes for a pull request. Install a PR's CI build with `scripts/install-preview.sh <PR>`, or a local zip with `--zip <path>` (`--dest <dir>` to avoid `/Applications`); see [Releasing](releasing.md#pr-previews).

## Trying structured work in a preview build

Agents wrote and tested the structured work features without ever seeing the Mac app on a screen, and without a logged-in `claude` in their sandboxes. Install the PR's preview build ([Releasing](releasing.md#pr-previews)) and check these by eye. Use a tiny throwaway repo and Haiku at low effort for the real runs, and a scrubbed environment so your own memory and settings do not leak in.

- [ ] **Autonomy slider (Settings).** It has five detents, the thumb snaps, arrow keys and `h` / `l` move it with the keyboard focus on it, and the three lists under it change with each stop.
- [ ] **How involved (a commission's page).** The same control as the New commission form, as an engineer (six dials, Reset while custom) and as a domain expert (Preset menu or Fine-tune). Each change applies at once and survives reopening the page; a closed or cancelled commission shows it dimmed and changes nothing.
- [ ] **Keyboard focus.** After each sheet closes (New request, To-dos, Make a request) the sidebar list takes `j` and `k` again, and `;` labels the new controls. On Home, typing an answer in a decision card is never taken for a list key.
- [ ] **Fast lane.** In New request switch on Fast lane (the involvement, planner and budget parts disappear), paste a screenshot with `cmd+v`, drop a file, drop a screen recording (its stills appear), then `cmd+return` starts a background session that has the images and shows under In progress on Home and in the sidebar. A third question from the agent is refused.
- [ ] **Notifications and badge.** A question, an approval request, a stall and a violation each raise one system notification with the right wording and move the dock badge; a manager or worker session raises none of its own.
- [ ] **Sidebar.** See the v2 shell checklist below; the requests are rows grouped by stage and `j` / `k`, `cmd+[` / `cmd+]` and `cmd+1` to `cmd+9` walk them in order.
- [ ] **Sheet layouts.** The New request sheet (planned and fast lane), the To-dos sheet with a request link line, and the request page at a narrow and a wide window: nothing clipped or overlapping, long titles truncate.
- [ ] **A real round trip.** Create work on a tiny repo at Balanced. The manager posts checkpoints, asks one question, you answer it, it submits the plan, you approve, the worker starts, builds, consults the manager at least once (force one by naming an ambiguity in the objective), reports done, and the manager completes with a final report.
- [ ] **Consult wait.** While the builder waits on a consult, the request page shows it under "The builder is waiting on the planner", not under Decisions; a slow answer arrives as a message, not twice.
- [ ] **Read-only refusal.** Ask the manager (in its chat) to edit a file and to run `git commit`: both are refused, the owner's checkout is unchanged, and a violation notice appears only if the tripwire found a change.
- [ ] **Restart mid-work.** Quit the app and the daemon during planning and again during implementation, then reopen: the work item, plan, feed and open questions are back, the agents resume, and no message is delivered twice.
- [ ] **Side by side.** Open the planner and builder side by side from the request menu (Open session): both chats are readable, pasting an image goes to the focused composer only, the toolbar split button flips to one at a time and back, and opening any other session leaves the pair.
- [ ] **To-do link.** Press `w` on a to-do, finish New request, see the "Request: ..." line on the to-do and open the work page from it; close the work and the to-do is done; cancel another work and its to-do stays open.
- [ ] **Analytics.** The Tokens and Workflow tabs show the work item with the manager and worker summed, and Explore groups by Work item and by Session role.
- [ ] **Loop guard.** Set `work_loop_rounds` to 2 (Settings, General, Requests), and make the worker and manager go back and forth without a code change (an ambiguous objective, with the worker told to keep asking). The work pauses, the page shows "The manager and the worker are going back and forth" with its last rounds, and the loop question under Needs you offers Continue, Redirect (typed under "Something else") and Cancel the work; each one does what it says, and answering the same question twice shows the daemon's message.
- [ ] **Cost cap.** Create work with a tiny cap (for example `0.05` in the agents step, or Cost Cap... in the work menu). At 80% a checkpoint and a notification arrive; at 100% the work pauses and the approval card shows cap and spend with "Raise cap to $" prefilled at a half more; Approve with a higher number resumes and the agents card bar moves, a number at or below the cap is refused in the field, Reject keeps the pause.
- [ ] **Refresh workspace.** After the worker commits, the manager's `refresh_workspace` shows "Manager refreshed its checkout to <sha>" in the feed, with no violation notice.
- [ ] **Owner message to the worker.** Type into the worker's chat: the worker gets it, the manager is told ("You told the worker, and the manager was told" in the feed), and the composer's hint says so.
- [ ] **Details.** The collapsed Details disclosure on the work page lists rounds, restarts, send failures, panics and the last check.

## Trying the v2 shell in a preview build

Agents built the business shell (the sidebar, Home, New request, the request page, Projects, Spend, Under the hood) with build and unit tests only. None of it has been seen on a screen. Check these by eye in the PR's preview build.

- [ ] **One view.** The window has one view: nothing in the window header, View menu, palette or Settings (or `shift+cmd+u`) changes it. The New menu on the work page and in the bar, and File, New, offer New job…, New task…, New task in background…, Quick task… and Compare Claude and Grok…, and each one works, also by its key (`shift+cmd+j`, `n`, `N`, `a`, `v`). With nothing open the start box shows. The Go, Task and Reports menus and the toolbar's More menu are there, and no two menu items share a shortcut. The hint bar shows. After upgrading from a build with two views (either one chosen), the app opens in the one view.
- [ ] **Tasks are Done when merged.** A task that finishes moves to Needs me as "Ready for review" (counted once, on the page and on the Dock icon), not to Done. Merge its pull request: within a few minutes it moves to Done as "Merged" and opens read-only with Reopen; Reopen brings it back as an open task. A task closed by hand shows as "Closed".
- [ ] **To-dos.** Every open to-do has Run as task and Plan as job… (row buttons and right-click). Return runs it as a task and the sheet stays open; `w` opens New job filled in from it.
- [ ] **Sidebar.** Home, Needs you (badge = open decisions across requests), Requests in groups (In progress, Waiting for you, Delivered, Closed), Projects, Spend. Each request row shows title, stage, project, spend and, with a plan graph, "n of m pieces". `j` / `k`, `gg` / `G`, `cmd+1` to `cmd+9`, `cmd+[` and `cmd+]` walk every row in that order, and the page on the right follows the highlight; Return opens a request so its message box takes typing.
- [ ] **Home.** The three lanes with real requests in each state. A decision answers in place (question, plan approval, budget raise) and the request leaves the lane. In-progress cards show the stage indicator, "$x of $budget" with a bar, the planner's name and the latest activity. Delivered cards show deliverable links, spend and duration. With no requests, the empty state shows one New request button.
- [ ] **New request.** The sheet at normal and small window sizes: the objective box, paste and drop of screenshots and a recording, the project picker with Add a project (folder, web address), the slider with its three lists, the planner picker (Claude models only, cost hint), the budget field, the Fast lane switch hiding the slider, planner and budget. `cmd+return` starts. A budget warning from the daemon asks before it starts. The next launch remembers the last choices.
- [ ] **Request page.** Stages read Planning, Waiting for your approval, Ready, Building, Reviewing, Delivered; paused and cancelled look different. Decisions, the plan summary with Full plan (versions and comparison), Spend, Deliverable, Activity in plain sentences (no "ledger", "consult", "worker"), Agents folded by default with "Planner: ..." and "Builder: ..." friendly model names and Open session.
- [ ] **Projects and Spend.** Projects lists repos with counts and spend, expands to its requests, and adds a project. Spend shows this month against budget prominently, the per-request list, and Open full analytics.
- [ ] **Pieces board.** A request with a plan graph shows a Pieces card under the Plan: one row per piece with its title, kind, grade chip, builder in friendly words ("Sonnet 4.5, careful", "(your choice)" after an override), a status pill (Waiting on <names>, Ready to build, Building, Reviewing, Merged, Blocked, Failed, Skipped), "Estimated $a to $b · spent $c" and "Needs X and Y first". Rows stay readable at the narrowest window. Change builder lists the considered builders with their cost (ones that cannot run say why) and the choice sticks; Try again and Skip... appear only on a failed or blocked piece, and Skip asks first and names what goes ahead without it. A request without a graph shows no card and still reads "n of m pieces" in the header.
- [ ] **Piece decisions.** A blocked piece, a failed piece, a merge clash and a failed pull request each appear under Decisions (and on Home and Needs you) with a plain title such as "No builder can take "X" right now. What now?", and buttons that act (Try again, Skip it...) instead of a typed answer. No "POST", branch or id shows.
- [ ] **Deliverable and budget.** The Deliverable card lists the pull request (number, title, state in words) and, after a pull request failure, a Try again button that opens it. Spend shows "Spent $x of your $y budget. Expected cost to build and review: likely $c, $a to $b." (while planning: "Planning is likely to cost …") and warns when the high estimate is above the budget.
- [ ] **Rubrics, sensitive paths and Try it.** Settings has no Routing tab. Under Rubrics, Estimating cost and time lists Sensitive paths (a pattern and a fact each, Add a path, Back to Guild's list asks first, Save is enabled only after a change); under Picking builders and reviewers, Try it (kind, files, the true facts, Try it) names the builder and its thinking, who reviews it and the cost range, says which script chose, lists any script that was left out and, with no routing script on or no builder able to run, says nobody would build it. Every row has a switch; Show Guild's own rubrics lists the ones that ship (they cannot be edited, only copied, and switching one off changes the result of Try it). Check as an engineer and as a domain expert.
- [ ] **Words.** No menu, empty state, toast or notification in the main UI says session, worker, manager, worktree, branch or a model id. Notifications read "Needs your decision", "Plan ready for your approval" and "Delivered".

## Help text and docs

The command list lives in the `helpText` constant in `internal/cli/cli.go`; [Command line](command-line.md) embeds it. When you change one, change the other. A change in behavior should update the matching guide in this folder.

## CI

`.github/workflows/ci.yml` runs on pull requests and on pushes to `master`:

| Job | Runs on | What |
| --- | --- | --- |
| `version` | ubuntu | `scripts/check-versions.sh --cask`: `version.go` and `main.go` agree, and the cask is not ahead |
| `vuln` | ubuntu | `govulncheck` |
| `test` | ubuntu | `gofmt`, OpenAPI drift, `go vet`, build with `CGO_ENABLED=0`, a darwin vet and build, then `go test` |
| `swift-test` | macos-latest | `swift test` (includes the contract test). On a PR it runs only if `apps/mac/`, `api/` or `ci.yml` changed (decided by the `changes` job); always on `master` |
| `bundle` | macos-latest, in parallel with `test` | On a push, `release-decide.sh` plans the version (no commit). Builds the bundle once (with ONNX), verifies it and runs `scripts/smoke-test.sh`. On `master` it uploads `release-bundle`; on a PR it builds the preview and uploads `Guild-Preview-pr<N>` |
| `preview-comment` | ubuntu, same-repo PRs, after `bundle` | Posts or updates the sticky preview comment (`pull-requests: write`) |

Go modules (setup-go), SwiftPM's `.build` (keyed on `Package.resolved`) and the ONNX download are cached. Pull requests do not bump the version. The `release.yml` workflow bumps it, then publishes the release using the bundle CI built, after CI passes on `master`; see [Releasing](releasing.md).
