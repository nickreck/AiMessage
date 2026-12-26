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
| `internal/work`, `internal/factory`, `internal/rubrics`, `internal/skills` | Structured work (commissions): ledger, plan graph, routing, rubrics, skill library |
| `internal/analytics`, `internal/usage` | Reports and history import; spend and budgets |
| `internal/ship`, `internal/github`, `internal/gitx`, `internal/issues` | Git, `gh`, pull requests, issue reports |
| `cloudapi/wire`, `cloudapi/ghauth`, `cloudapi/cloudtest` | The public contract the cloud service builds on: its JSON wire types, the GitHub sign-in and access checks, and the fakes its tests and the client's tests share. Public so a service outside this repo can import them |
| `internal/ipc`, `internal/frames`, `internal/client`, `internal/events` | Socket, attach frames, daemon client, event bus |
| `apps/mac` | SwiftUI app: `Guild` (UI) and `AgentKit` (client, JSON, logic), with tests |
| `api/openapi.json` | Checked-in API contract |
| `scripts` | `build-mac-app.sh`, `smoke-test.sh`, `install-preview.sh`, `demo-env.sh`, `check-versions.sh`, `bump-version.sh`, `release-decide.sh`, `fetch-onnxruntime.sh`, and `record/` for the GIF walkthroughs |
| `Casks/guild.rb` | The Homebrew cask |

## Build and test

```bash
gofmt -l .                       # must print nothing
go vet ./...
go test ./...                     # unit tests: no database
go test -tags integration ./... # tests that use a real SQLite database
CGO_ENABLED=0 go build ./...     # must build without cgo
go run ./cmd/guild --help
```

Go 1.26 or later. Use `GUILD_HOME=/tmp/ac` (short path) when you run a development daemon so it does not touch your real data. Do the same when you run a built `Guild` binary: it shares the daemon of any other Guild app on the same home, and quitting it stops that daemon.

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
| `GUILD_CLOUD_DOMAIN` | Host of the Guild cloud (optional `:port`) stamped into the CLI as `https://<host>`; default: the address in `internal/config`. A malformed value stops the build (exit 2) |
| `GUILD_CLI_BIN` | Use this prebuilt CLI binary instead of running `go build` |
| `GUILD_NO_ONNX=1` | Skip bundling ONNX Runtime; memory uses hash embeddings unless a runtime is installed |
| `GUILD_REQUIRE_ONNX=1` | Make a failed ONNX fetch fatal (use for releases) |
| `GUILD_CACHE` | Cache folder for the downloaded runtime, default `~/.cache/guild` |

A build talks to the cloud stamped into it, and the cloud sign-in lives in the login Keychain, which every build shares. A test build that must not reach the real cloud is built with a host that answers nothing:

```bash
GUILD_CLOUD_DOMAIN=127.0.0.1:9 scripts/build-mac-app.sh
```

## Smoke test

```bash
scripts/smoke-test.sh                          # dist/Guild.app
scripts/smoke-test.sh "dist/Guild Preview.app"
EXPECT_VERSION=1.2.3 SMOKE_GUI=0 scripts/smoke-test.sh dist/Guild.app
```

`EXPECT_VERSION` and `EXPECT_CLOUD_URL` make it fail unless the daemon reports exactly that version and cloud address (`GET /v1/cloud`); CI sets both.

It runs the bundle's own `guild-cli daemon` against a throwaway short-path `GUILD_HOME` (a stub `claude`, hash embeddings, as in `DaemonFixture`), waits for health, calls `/v1/health`, `/v1/models`, `/v1/repos`, `/v1/sessions`, `/v1/settings` and `/v1/sessions/preflight` (no repo), runs `guild-cli doctor`, stops the daemon, then launches the GUI binary for 10 seconds (`SMOKE_GUI_SECONDS`), checks it is still running and started its daemon, and kills it. `SMOKE_GUI=0` skips the GUI (no window server). Your real `~/.guild` is never used.

## Previews

`GUILD_PREVIEW=1 VERSION=1.2.3-prN.1 scripts/build-mac-app.sh` builds the same preview CI makes for a pull request. Install a PR's CI build with `scripts/install-preview.sh <PR>`, or a local zip with `--zip <path>` (`--dest <dir>` to avoid `/Applications`); see [Releasing](releasing.md#pr-previews).

## Trying structured work in a preview build

Agents wrote and tested the structured work features without ever seeing the Mac app on a screen, and without a logged-in `claude` in their sandboxes. Install the PR's preview build ([Releasing](releasing.md#pr-previews)) and check these by eye. Use a tiny throwaway repo and Haiku at low effort for the real runs, and a scrubbed environment so your own memory and settings do not leak in.

- [ ] **Autonomy slider (Settings).** It has nine positions, the thumb snaps, arrow keys and `h` / `l` move it with the keyboard focus on it, and the three lists under it change with each stop.
- [ ] **How involved (a commission's settings).** More, Commission settings… opens a sheet with the same control as the New commission form, as an engineer (six dials, Reset while custom) and as a domain expert (Preset menu or Fine-tune), and Related work below it. Each change applies at once and survives reopening the sheet; a closed or cancelled commission shows it dimmed, changes nothing and has no Related work.
- [ ] **Keyboard focus.** After each sheet closes (the start box, To-dos, a budget change) the work page list takes `j` and `k` again, and `;` labels the new controls. On the work page, typing an answer in a decision card is never taken for a list key.
- [ ] **Quick errand.** Open Quick errand from the New menu, paste a screenshot with `cmd+v`, drop a file, drop a screen recording (its stills appear), then start it: a background errand that has the images shows on the work page. A third question from the agent is refused.
- [ ] **Notifications and badge.** A question, an approval request, a stall and a violation each raise one system notification with the right wording and move the dock badge; a manager or worker session raises none of its own.
- [ ] **The list.** See the work page checklist below; `j` / `k`, `gt` / `gT` and `cmd+1` to `cmd+9` walk the rows in order.
- [ ] **Sheet layouts.** The start box (Commission and Errand), the To-dos sheet with a request link line, and the request page (one page) at a narrow (820pt) and a wide window: nothing clipped or overlapping, long titles truncate.
- [ ] **A real round trip.** Create work on a tiny repo at Balanced. The manager posts checkpoints, asks one question, you answer it, it submits the plan, you approve, the worker starts, builds, consults the manager at least once (force one by naming an ambiguity in the objective), reports done, and the manager completes with a final report.
- [ ] **Consult wait.** While the builder waits on a consult, the request page shows it, in the section for what needs you, under "The builder is waiting on the master", not under Decisions; a slow answer arrives as a message, not twice.
- [ ] **Read-only refusal.** Ask the manager (in its chat) to edit a file and to run `git commit`: both are refused, the owner's checkout is unchanged, and a violation notice appears only if the tripwire found a change.
- [ ] **Restart mid-work.** Quit the app and the daemon during planning and again during implementation, then reopen: the work item, plan, feed and open questions are back, the agents resume, and no message is delivered twice.
- [ ] **Side by side.** Open the master and builder side by side from the request menu (Open session): both chats are readable, pasting an image goes to the focused composer only, the toolbar split button flips to one at a time and back, and opening any other session leaves the pair.
- [ ] **To-do link.** Press `w` on a to-do, start the commission from the box, see the "Request: ..." line on the to-do and open the work page from it; close the work and the to-do is done; cancel another work and its to-do stays open.
- [ ] **Analytics.** The Costs and Agents tabs show the commission with the master and builders summed, and Explore groups by work item and by role.
- [ ] **Loop guard.** Set `work_loop_rounds` to 2 (`guild config set work_loop_rounds 2`), and make the worker and manager go back and forth without a code change (an ambiguous objective, with the worker told to keep asking). The work pauses, the page shows "The manager and the worker are going back and forth" with its last rounds, and the loop question under Decisions offers Continue, Redirect (typed under "Something else") and Cancel the work; each one does what it says, and answering the same question twice shows the daemon's message.
- [ ] **Cost cap.** Create work with a tiny cap (for example `0.05` in the start box, or Budget… in the request menu). At 80% a checkpoint and a notification arrive; at 100% the work pauses and the approval card shows cap and spend with "Raise the budget to $" prefilled at a half more; Approve with a higher number resumes and the agents card bar moves, a number at or below the cap is refused in the field, Reject keeps the pause.
- [ ] **Refresh workspace.** After the worker commits, the manager's `refresh_workspace` shows "Manager refreshed its checkout to <sha>" in the feed, with no violation notice.
- [ ] **Owner message to the worker.** Type into the worker's chat: the worker gets it, the manager is told ("You told the worker, and the manager was told" in the feed), and the composer's hint says so.

## Trying the work page in a preview build

The work page, the start box and the request page are mostly checked by unit tests and by eye. Check these in the PR's preview build.

- [ ] **One view.** The window has one view: commissions and errands are listed together on the work page, and the New menu on the page and in the bar, and File, offer New Commission…, New Errand…, New Errand in Background…, Quick Errand…, Mend a PR…, Attach Bug… and Compare Claude and Grok…. Each one works, also by its key.
- [ ] **Needs me.** A commission with a decision open, an errand waiting for you and an errand that finished ("Ready for review") are listed under Needs me and counted once on the Dock icon. Merge an errand's pull request: within a few minutes it moves under Earlier as "Merged" and opens read-only with Reopen.
- [ ] **The start box.** With nothing open it shows "What do you want built?", the project chip, the Commission or Errand choice, the model chip (with How much care for a commission), How involved and Budget in dollars. Paste and drop of screenshots and a screen recording work, Add a project takes a folder or a web address, and `cmd+return` starts. A budget warning from the daemon asks before it starts anyway.
- [ ] **Quick errand.** The panel takes a problem, attachments, a project and a model, and starts a background errand that shows on the work page.
- [ ] **Mend a PR.** The list shows each open pull request with its state; mending one works on its own branch and never force-pushes, merges or opens a new pull request.
- [ ] **One page.** No tabs; the overview (header, progress band, Needs you, Deliverable, The work, Spend, the Agents, Activity, Questions and Bugs buttons) fits about one screen at 820pt; a click on a card or row opens its full view in the panel on the right, which replaces the chat and closes with Esc or a click on the dimmed page; `alt+cmd+]` / `alt+cmd+[` jump between cards; check as an engineer and as a domain expert (no key hints).
- [ ] **Request page.** The progress band under the header reads like the work list ("Building · 2 of 4 pieces") and its stages read Planning, Waiting for your approval, Ready, Building, Reviewing, Delivered; paused and cancelled look different. Below it, in order: what needs you (only when something does), Deliverable (with the Summary once delivered), The work (What you asked for, the Plan with its version and status, a row per piece and the review of the whole change; no agent rows), Spend, and the Agents, Activity, Questions and Bugs buttons with their counts. Agents opens a list with the master first and every other agent once, each with its pieces; a click opens that agent's panel (All agents goes back).
- [ ] **Pieces.** A request with a plan graph lists one compact row per piece in The work, with its title, a status pill and its builder in friendly words. A click opens the piece in the side panel with "Estimated $a to $b · spent $c", its review, and its Details open: the criteria, where it may work and the ledger entries about the piece, and under it "Agents on this piece" with its builder and reviewer, each with Open session. The Master's row opens a panel with Change model (not on a closed commission) and Open session.
- [ ] **Piece decisions.** A blocked piece, a failed piece, a merge clash and a failed pull request each appear under Decisions with a plain title and buttons that act (Try again, Skip it…), not a typed answer.
- [ ] **Deliverable and budget.** The Deliverable card shows the pull request's state, its checks tally and the next step, and is absent while planning; each pull request is its own row (naming its project when there are several), and a click opens only that pull request (checks, Next step, folded Description and Mend) in the side panel; the summary row opens the report and, after a failure to open a pull request, a Try again button. The Spend card shows the one-line spend and the budget bar; its side panel shows "Spent $x of your $y budget. Expected cost to build and review: likely $c, $a to $b." (while planning: "Planning is likely to cost …") and warns when the high estimate is above the budget.
- [ ] **Settings.** Projects lists the repositories. There is no Routing tab. Under Rubrics, Estimating cost and time lists Sensitive paths (a pattern and a fact each, Add a path, Back to Guild's list asks first, Save is enabled only after a change); under Picking builders and reviewers, Try it (kind, files, the true facts, Try it) names the builder and its thinking, who reviews it and the cost range, says which script chose, lists any script that was left out and, with no routing script on or no builder able to run, says nobody would build it. Every row has a switch; Show Guild's own rubrics lists the ones that ship (they cannot be edited, only copied, and switching one off changes the result of Try it). Check as an engineer and as a domain expert.
- [ ] **Words.** No menu, empty state, toast or notification in the main UI says session, worker, manager, worktree, branch or a model id. Notifications read "Needs your decision", "Plan ready for your approval" and "Delivered".

## Help text and docs

The command list lives in the `helpText` constant in `internal/cli/cli.go`; [Command line](command-line.md) embeds it. When you change one, change the other. A change in behavior should update the matching guide in this folder.

## Screenshots in pull requests

Screenshots taken for a pull request (for example with the snapshot hook, `GUILD_SNAPSHOT_DIR`, in a Preview build) go into its body as images, so the owner sees them without building anything. They live on the `pr-screenshots` branch, one folder per PR, so they never enter a PR's diff or `master`:

```bash
git fetch origin pr-screenshots
git worktree add --detach /tmp/shots FETCH_HEAD
mkdir -p /tmp/shots/pr-<N> && cp <pictures>.png /tmp/shots/pr-<N>/
git -C /tmp/shots add pr-<N> && git -C /tmp/shots commit -m "Screenshots for PR #<N>"
git -C /tmp/shots push origin HEAD:pr-screenshots
sha=$(git -C /tmp/shots rev-parse HEAD) && git worktree remove /tmp/shots
```

Then embed them in the body with `https://raw.githubusercontent.com/nickreck/Guild/$sha/pr-<N>/<name>.png`. Use the full id: the repository uses SHA-256 object ids (64 hex characters), and a 40-character prefix gives a 404. A table with an Engineer and a Domain expert column and `<img ... width="380">` keeps a tall page readable. Describe in words what each picture shows as well. Name the files after the audience and the page (`engineer-request.png`, `domain-expert-request-inspect-piece.png`).

## Recording the GIF walkthroughs

The GIFs in `assets/` show the app as it is today. When a change alters a screen that a GIF shows, record that GIF again in the same pull request.

| GIF | Shows | Embedded in |
| --- | --- | --- |
| `work.gif` | The work page (Needs me first, the cards and their progress rings), its filters and list view, the three ways to start (New commission, Quick errand, Mend a PR), and a plan approved from its notification | README, [Tour](tour.md) |
| `commission.gif` | A commission from the request to the plan approval, then its progress, agents and spend on the request page | README, [Tour](tour.md), [Structured work](work.md), the landing page |
| `errand.gif` | The Quick errand panel, then the errand's chat while the agent works | [Tour](tour.md), [Sessions](sessions.md), the landing page |
| `analytics.gif` | Every Analytics tab, from Overview to Explore | [Tour](tour.md), [Analytics](analytics.md), the landing page |
| `audience.gif` | Settings, General: switching from Engineer to Domain expert hides every key hint | [Tour](tour.md), [Settings](settings.md) |

There is no GIF of the Deliverables section: the demo repositories are local only, and no demo may create a GitHub repository, push or open a pull request. Don't film the rubric settings.

### What it may cost

Real agents run for `commission.gif` and `errand.gif`; `work.gif` and `analytics.gif` are recorded after them, so their cards and numbers are real. Use Haiku for every agent, a budget of $1 per commission (set before it starts; Guild's own budget pauses a commission that reaches it), at most 3 commissions and 3 errands, and tiny tasks: at most $3 in all.

Guild reports spend in two places that can disagree: `guild usage` and the All spend tile on the Analytics Overview. Note both and judge the $3 limit by the higher one. The December 2026 recording used 2 commissions and 2 errands: $0.14 by `guild usage`, while the All spend tile showed $0.87. That gap is a known discrepancy, reported separately. Say the totals in the pull request.

### Keeping demo agents off your machine

A demo agent works in a throwaway folder, but its shell is still your Mac. When the first recording asked for a JavaScript test and `node` was missing, the builder ran `brew install node` into the real Homebrew. So:

- Give the agents a PATH with only `claude` and the system tools. `scripts/demo-env.sh real` does this, and writes shell profiles in the demo HOME, because a login shell gets `/opt/homebrew/bin` back from `path_helper`.
- End every demo prompt with "Do not install anything. Do not use a package manager. Do not push or open pull requests."
- Pick tasks that need no tools: Markdown or plain text edits.

### Setting up

1. Build the app from your branch: `scripts/build-mac-app.sh` (`GUILD_NO_ONNX=1` is fine).
2. Start the demo: `scripts/demo-env.sh up "$PWD/dist/Guild.app"`. It makes its own HOME and `GUILD_HOME` under `/tmp/ac-demo`, three small local repositories and three stand-in errands, and prints the environment to use. Your real `~/.guild`, `~/.claude` and `~/.grok` are never used. The stand-in `claude` is enough for `audience.gif`.
3. For real agents, sign in once inside the demo: `HOME=/tmp/ac-demo/home claude auth login`. This is a separate login stored in the demo folder; never copy credentials or API keys into it. Then run `scripts/demo-env.sh real "$PWD/dist/Guild.app"`. It restarts the demo daemon on the real `claude`, sets Haiku for every agent and a $1 budget per commission, and restricts the agents' PATH (see above).
4. Open the app in the environment the last command printed (paste its `export` line), with `dist/Guild.app/Contents/MacOS/Guild &`. Run the recording tools from another shell: that PATH has no `screencapture`. Make the app's window 1180 by 740 points, so the text stays readable at 880 pixels wide. The Quick errand panel keeps its own model choice; set it to Haiku before the first errand.

The terminal you record from needs Screen Recording and Accessibility (System Settings, Privacy & Security). If `screencapture` or the clicks fail with a permission error, grant them and restart the terminal; never record in your real environment instead.

### Recording

The helpers are in `scripts/record/`. Build the two Swift tools once:

```bash
swiftc -O scripts/record/winid.swift -o /tmp/winid    # winid PID: window id, x, y, width, height
swiftc -O scripts/record/click.swift -o /tmp/click    # click X Y [right] | click X Y scroll LINES
```

1. Find the window: `/tmp/winid <app pid>` prints each window of the process, largest first.
2. Start the capture: `scripts/record/capture.sh <window id> frames/work &` screenshots one window about three times a second. Pass `x,y,w,h` instead of a window id to capture a screen rectangle, which also catches sheets and the Settings window on top of the app.
3. Drive the app. Keys go through System Events (`osascript -e 'tell application "System Events" to key code 43 using {command down}'`), after making the demo process frontmost by its pid, never by name: your real Guild may be running too. Clicks go through `/tmp/click` at screen points (a screenshot pixel divided by 2, plus the window origin). Wait 2 seconds after a sheet opens before typing, or the text is lost. Never click a menu item blind; a missed menu click can hit Quit.
4. Stop the capture (`kill %1`). Look at the frames and move out any that show something you don't want in the GIF.
5. Make the GIF: `python3 scripts/record/make-gif.py assets/work.gif frames/work [more folders]`. It needs Pillow. It plays the folders in order, merges near-identical frames, holds a still frame at most 2.5 seconds, scales to 880 pixels wide and uses 128 colours. Keep each GIF under 2 MB.

### Afterwards

Cancel the demo commissions (`guild work cancel` in the printed environment), then run `scripts/demo-env.sh down`. It stops the daemon, signs the demo `claude` out, stops the demo's agents and deletes `/tmp/ac-demo`. Check that no demo process is left (`pgrep -fl ac-demo`).

`down` deletes only a folder that `up` made (it has `h/` and `home/code/`), and `DEMO_DIR` must be an absolute path other than `/`; anything else exits 2 and touches nothing. After changing `scripts/demo-env.sh` or `scripts/record/demo-path.sh`, run its test, which needs neither the app nor a login:

```bash
scripts/record/test-demo-env.sh
```

It runs `demo-env.sh` with stand-ins for `rm` and `pkill`, checks that `down` refuses a folder without the demo markers (and keeps it), a relative path, `/` and an empty `DEMO_DIR`, that it still takes a real demo env down, and that the agents' PATH finds no `brew`, `npm` or `node`, also in login shells.

## CI

`.github/workflows/ci.yml` runs on pull requests and on pushes to `master`:

| Job | Runs on | What |
| --- | --- | --- |
| `version` | ubuntu | `scripts/check-versions.sh --cask`: `version.go` and `main.go` agree, and the cask is not ahead |
| `cask` | ubuntu | `brew style` on `Casks/guild.rb` from inside a temporary tap |
| `vuln` | ubuntu | `govulncheck` |
| `changes` | ubuntu | Decides whether a PR touched Swift or API files, for the Swift tests in `bundle` |
| `test` | ubuntu | `gofmt`, OpenAPI drift, `go vet`, build with `CGO_ENABLED=0`, mocks are current (`go generate ./internal/store`), then `go test` (unit tests) |
| `build-darwin` | ubuntu, in parallel with `test` | `go vet` and build for darwin/arm64 |
| `integration` | ubuntu, three groups (daemon, work, rest) in parallel | `go test -tags integration`: the tests that need a real SQLite database |
| `bundle` | macos-latest, in parallel with `test` | On a push, `release-decide.sh` plans the version (no commit). Runs `swift test` (includes the contract test; on a PR only if `apps/mac/`, `api/` or `ci.yml` changed, decided by the `changes` job; always on `master`), then builds the bundle once (with ONNX), verifies it and runs `scripts/smoke-test.sh`. On `master` it uploads `release-bundle`; on a PR it builds the preview and uploads `Guild-Preview-pr<N>` |
| `preview-comment` | ubuntu, same-repo PRs, after `bundle` | Posts or updates the sticky preview comment (`pull-requests: write`) |

Go modules (setup-go), SwiftPM's `.build` (keyed on `Package.resolved`) and the ONNX download are cached. Pull requests do not bump the version. The `release.yml` workflow bumps it, then publishes the release (on ubuntu, without building anything) using the bundle CI built, after CI passes on `master`; see [Releasing](releasing.md).
