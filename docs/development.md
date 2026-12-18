# Development

## Layout

| Path | Contents |
| --- | --- |
| `cmd/aimessage` | The `main` package. `version` here is overridable at link time |
| `internal/cli` | Command line, one shots, shell, attach, help text |
| `internal/daemon` | HTTP API over the Unix socket, route table, OpenAPI generator, usage and history loops, daemon notifications and log setup |
| `internal/logfile` | Size-capped rotating log writer behind `~/.aimessage/logs/daemon.log` |
| `internal/sessions` | Session manager: launch, status, retry, model change, restore |
| `internal/engine` | PTY process wrapper |
| `internal/agents` | Finding Claude and Grok, building their command lines |
| `internal/hooks` | The `aimessage hook` command and per-session hook settings |
| `internal/store`, `internal/config` | SQLite app database; the settings document |
| `internal/memory` | Memory graph, MCP server, search, ingest, embeddings, projects, wire |
| `internal/analytics`, `internal/usage` | Reports and history import; spend and budgets |
| `internal/ship`, `internal/github`, `internal/gitx`, `internal/issues` | Git, `gh`, pull requests, issue reports |
| `internal/ipc`, `internal/frames`, `internal/client`, `internal/events` | Socket, attach frames, daemon client, event bus |
| `apps/mac` | SwiftUI app: `AiMessage` (UI) and `AgentKit` (client, JSON, logic), with tests |
| `api/openapi.json` | Checked-in API contract |
| `scripts` | `build-mac-app.sh`, `smoke-test.sh`, `install-preview.sh`, `check-versions.sh`, `bump-version.sh`, `release-decide.sh`, `fetch-onnxruntime.sh` |
| `Casks/aimessage.rb` | The Homebrew cask |

## Build and test

```bash
gofmt -l .                       # must print nothing
go vet ./...
go test ./...
CGO_ENABLED=0 go build ./...     # must build without cgo
go run ./cmd/aimessage --help
```

Go 1.26 or later. Use `AIMESSAGE_HOME=/tmp/ac` (short path) when you run a development daemon so it does not touch your real data.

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
go run ./cmd/aimessage api-schema > api/openapi.json
go run ./cmd/aimessage api-schema | diff -u api/openapi.json -   # clean
```

## Building the app bundle

```bash
scripts/build-mac-app.sh        # writes dist/AiMessage.app, ad-hoc signed
```

The script builds the Swift app in release mode, builds the Go binary, and assembles `Contents/MacOS/AiMessage` (app) and `Contents/MacOS/aimessage-cli` (the CLI; the name differs because the volume is case-insensitive). It then fetches the ONNX Runtime into `Contents/Frameworks` and signs it. Environment:

| Variable | Effect |
| --- | --- |
| `VERSION` | Version stamped into the CLI (`-ldflags -X main.version`) and the plist; default: `internal/version/version.go`. A suffix (`1.2.3-pr7.45`) stays in the CLI; the plist short version drops it |
| `BUNDLE_VERSION`, `BUILD_NUMBER` | Override `CFBundleShortVersionString` and `CFBundleVersion` |
| `AIMESSAGE_PREVIEW=1` | Build `dist/AiMessage Preview.app`: bundle id `.preview`, data in `~/.aimessage-preview` |
| `AIMESSAGE_CLI_BIN` | Use this prebuilt CLI binary instead of running `go build` |
| `AIMESSAGE_NO_ONNX=1` | Skip bundling ONNX Runtime; memory uses hash embeddings unless a runtime is installed |
| `AIMESSAGE_REQUIRE_ONNX=1` | Make a failed ONNX fetch fatal (use for releases) |
| `AIMESSAGE_CACHE` | Cache folder for the downloaded runtime, default `~/.cache/aimessage` |

## Smoke test

```bash
scripts/smoke-test.sh                          # dist/AiMessage.app
scripts/smoke-test.sh "dist/AiMessage Preview.app"
EXPECT_VERSION=1.2.3 SMOKE_GUI=0 scripts/smoke-test.sh dist/AiMessage.app
```

It runs the bundle's own `aimessage-cli daemon` against a throwaway short-path `AIMESSAGE_HOME` (a stub `claude`, hash embeddings, as in `DaemonFixture`), waits for health, calls `/v1/health`, `/v1/models`, `/v1/repos`, `/v1/sessions`, `/v1/settings` and `/v1/sessions/preflight` (no repo), runs `aimessage-cli doctor`, stops the daemon, then launches the GUI binary for 10 seconds (`SMOKE_GUI_SECONDS`), checks it is still running and started its daemon, and kills it. `SMOKE_GUI=0` skips the GUI (no window server). Your real `~/.aimessage` is never used.

## Previews

`AIMESSAGE_PREVIEW=1 VERSION=1.2.3-prN.1 scripts/build-mac-app.sh` builds the same preview CI makes for a pull request. Install a PR's CI build with `scripts/install-preview.sh <PR>`, or a local zip with `--zip <path>` (`--dest <dir>` to avoid `/Applications`); see [Releasing](releasing.md#pr-previews).

## Trying structured work in a preview build

Agents wrote and tested the structured work features without ever seeing the Mac app on a screen, and without a logged-in `claude` in their sandboxes. Install the PR's preview build ([Releasing](releasing.md#pr-previews)) and check these by eye. Use a tiny throwaway repo and Haiku at low effort for the real runs, and a scrubbed environment so your own memory and settings do not leak in.

- [ ] **Autonomy slider.** It has five detents, the thumb snaps, arrow keys and `h` / `l` move it with the keyboard focus on it, the three lists under it change with each stop, and in a work page the change applies at once and survives reopening the page.
- [ ] **Keyboard focus.** After each sheet closes (Plan Work, Quick, To-dos, Plan as work) the sidebar list takes `j` and `k` again, and `;` labels the new controls.
- [ ] **Quick panel.** Paste a screenshot with `cmd+v`, drop a file, drop a screen recording (its stills appear), then Return starts a background session that has the images. A third question from the agent is refused.
- [ ] **Notifications and badge.** A question, an approval request, a stall and a violation each raise one system notification with the right wording and move the dock badge; a manager or worker session raises none of its own.
- [ ] **Sidebar.** A work row shows its phase and needs-you badge, its manager and worker nest under it with the right indentation, they are absent from the flat list, `j` / `k`, `cmd+[` / `cmd+]` and `cmd+1` to `cmd+9` walk them in order, and closing a session offers to close the work.
- [ ] **Sheet layouts.** Plan Work at all five steps, the To-dos sheet with a work link line, and the work page at a narrow and a wide window: nothing clipped or overlapping, long titles truncate.
- [ ] **A real round trip.** Create work on a tiny repo at Balanced. The manager posts checkpoints, asks one question, you answer it, it submits the plan, you approve, the worker starts, builds, consults the manager at least once (force one by naming an ambiguity in the objective), reports done, and the manager completes with a final report.
- [ ] **Consult wait.** While the worker waits on a consult, the work page shows it under "Worker is waiting on the manager", not under Needs you; a slow answer arrives as a message, not twice.
- [ ] **Read-only refusal.** Ask the manager (in its chat) to edit a file and to run `git commit`: both are refused, the owner's checkout is unchanged, and a violation notice appears only if the tripwire found a change.
- [ ] **Restart mid-work.** Quit the app and the daemon during planning and again during implementation, then reopen: the work item, plan, feed and open questions are back, the agents resume, and no message is delivered twice.
- [ ] **Side by side.** Open Manager and Worker Side by Side from the Session menu, the work menu and a row's context menu: both chats are readable, pasting an image goes to the focused composer only, the toolbar split button flips to one at a time and back, and opening any other session leaves the pair.
- [ ] **To-do link.** Press `w` on a to-do, finish Plan Work, see the "Work: ..." line on the to-do and open the work page from it; close the work and the to-do is done; cancel another work and its to-do stays open.
- [ ] **Analytics.** The Tokens and Workflow tabs show the work item with the manager and worker summed, and Explore groups by Work item and by Session role.
- [ ] **Loop guard.** Set `work_loop_rounds` to 2 (Settings, General, Work), and make the worker and manager go back and forth without a code change (an ambiguous objective, with the worker told to keep asking). The work pauses, the page shows "The manager and the worker are going back and forth" with its last rounds, and the loop question under Needs you offers Continue, Redirect (typed under "Something else") and Cancel the work; each one does what it says, and answering the same question twice shows the daemon's message.
- [ ] **Cost cap.** Create work with a tiny cap (for example `0.05` in the agents step, or Cost Cap... in the work menu). At 80% a checkpoint and a notification arrive; at 100% the work pauses and the approval card shows cap and spend with "Raise cap to $" prefilled at a half more; Approve with a higher number resumes and the agents card bar moves, a number at or below the cap is refused in the field, Reject keeps the pause.
- [ ] **Refresh workspace.** After the worker commits, the manager's `refresh_workspace` shows "Manager refreshed its checkout to <sha>" in the feed, with no violation notice.
- [ ] **Owner message to the worker.** Type into the worker's chat: the worker gets it, the manager is told ("You told the worker, and the manager was told" in the feed), and the composer's hint says so.
- [ ] **Details.** The collapsed Details disclosure on the work page lists rounds, restarts, send failures, panics and the last check.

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
| `bundle` | macos-latest, in parallel with `test` | On a push, `release-decide.sh` plans the version (no commit). Builds the bundle once (with ONNX), verifies it and runs `scripts/smoke-test.sh`. On `master` it uploads `release-bundle`; on a PR it builds the preview and uploads `AiMessage-Preview-pr<N>` |
| `preview-comment` | ubuntu, same-repo PRs, after `bundle` | Posts or updates the sticky preview comment (`pull-requests: write`) |

Go modules (setup-go), SwiftPM's `.build` (keyed on `Package.resolved`) and the ONNX download are cached. Pull requests do not bump the version. The `release.yml` workflow bumps it, then publishes the release using the bundle CI built, after CI passes on `master`; see [Releasing](releasing.md).
