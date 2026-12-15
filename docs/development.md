# Development

## Layout

| Path | Contents |
| --- | --- |
| `cmd/agentctl` | The `main` package. `version` here is overridable at link time |
| `internal/cli` | Command line, one shots, shell, attach, help text |
| `internal/daemon` | HTTP API over the Unix socket, route table, OpenAPI generator, usage and history loops, daemon notifications and log setup |
| `internal/logfile` | Size-capped rotating log writer behind `~/.agentctl/logs/daemon.log` |
| `internal/sessions` | Session manager: launch, status, retry, model change, restore |
| `internal/engine` | PTY process wrapper |
| `internal/agents` | Finding Claude and Grok, building their command lines |
| `internal/hooks` | The `agentctl hook` command and per-session hook settings |
| `internal/store`, `internal/config` | SQLite app database; the settings document |
| `internal/memory` | Memory graph, MCP server, search, ingest, embeddings, projects, wire |
| `internal/analytics`, `internal/usage` | Reports and history import; spend and budgets |
| `internal/ship`, `internal/github`, `internal/gitx`, `internal/issues` | Git, `gh`, pull requests, issue reports |
| `internal/ipc`, `internal/frames`, `internal/client`, `internal/events` | Socket, attach frames, daemon client, event bus |
| `apps/mac` | SwiftUI app: `Agentctl` (UI) and `AgentKit` (client, JSON, logic), with tests |
| `api/openapi.json` | Checked-in API contract |
| `scripts` | `build-mac-app.sh`, `smoke-test.sh`, `install-preview.sh`, `check-versions.sh`, `bump-version.sh`, `release-decide.sh`, `fetch-onnxruntime.sh` |
| `Casks/agentctl.rb` | The Homebrew cask |

## Build and test

```bash
gofmt -l .                       # must print nothing
go vet ./...
go test ./...
CGO_ENABLED=0 go build ./...     # must build without cgo
go run ./cmd/agentctl --help
```

Go 1.26 or later. Use `AGENTCTL_HOME=/tmp/ac` (short path) when you run a development daemon so it does not touch your real data.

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
go run ./cmd/agentctl api-schema > api/openapi.json
go run ./cmd/agentctl api-schema | diff -u api/openapi.json -   # clean
```

## Building the app bundle

```bash
scripts/build-mac-app.sh        # writes dist/Agentctl.app, ad-hoc signed
```

The script builds the Swift app in release mode, builds the Go binary, and assembles `Contents/MacOS/Agentctl` (app) and `Contents/MacOS/agentctl-cli` (the CLI; the name differs because the volume is case-insensitive). It then fetches the ONNX Runtime into `Contents/Frameworks` and signs it. Environment:

| Variable | Effect |
| --- | --- |
| `VERSION` | Version stamped into the CLI (`-ldflags -X main.version`) and the plist; default: `internal/version/version.go`. A suffix (`1.2.3-pr7.45`) stays in the CLI; the plist short version drops it |
| `BUNDLE_VERSION`, `BUILD_NUMBER` | Override `CFBundleShortVersionString` and `CFBundleVersion` |
| `AGENTCTL_PREVIEW=1` | Build `dist/Agentctl Preview.app`: bundle id `.preview`, data in `~/.agentctl-preview` |
| `AGENTCTL_CLI_BIN` | Use this prebuilt CLI binary instead of running `go build` |
| `AGENTCTL_NO_ONNX=1` | Skip bundling ONNX Runtime; memory uses hash embeddings unless a runtime is installed |
| `AGENTCTL_REQUIRE_ONNX=1` | Make a failed ONNX fetch fatal (use for releases) |
| `AGENTCTL_CACHE` | Cache folder for the downloaded runtime, default `~/.cache/agentctl` |

## Smoke test

```bash
scripts/smoke-test.sh                          # dist/Agentctl.app
scripts/smoke-test.sh "dist/Agentctl Preview.app"
EXPECT_VERSION=1.2.3 SMOKE_GUI=0 scripts/smoke-test.sh dist/Agentctl.app
```

It runs the bundle's own `agentctl-cli daemon` against a throwaway short-path `AGENTCTL_HOME` (a stub `claude`, hash embeddings, as in `DaemonFixture`), waits for health, calls `/v1/health`, `/v1/models`, `/v1/repos`, `/v1/sessions`, `/v1/settings` and `/v1/sessions/preflight` (no repo), runs `agentctl-cli doctor`, stops the daemon, then launches the GUI binary for 10 seconds (`SMOKE_GUI_SECONDS`), checks it is still running and started its daemon, and kills it. `SMOKE_GUI=0` skips the GUI (no window server). Your real `~/.agentctl` is never used.

## Previews

`AGENTCTL_PREVIEW=1 VERSION=1.2.3-prN.1 scripts/build-mac-app.sh` builds the same preview CI makes for a pull request. Install a PR's CI build with `scripts/install-preview.sh <PR>`, or a local zip with `--zip <path>` (`--dest <dir>` to avoid `/Applications`); see [Releasing](releasing.md#pr-previews).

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
| `bundle` | macos-latest, in parallel with `test` | On a push, `release-decide.sh` plans the version (no commit). Builds the bundle once (with ONNX), verifies it and runs `scripts/smoke-test.sh`. On `master` it uploads `release-bundle`; on a PR it builds the preview and uploads `Agentctl-Preview-pr<N>` |
| `preview-comment` | ubuntu, same-repo PRs, after `bundle` | Posts or updates the sticky preview comment (`pull-requests: write`) |

Go modules (setup-go), SwiftPM's `.build` (keyed on `Package.resolved`) and the ONNX download are cached. Pull requests do not bump the version. The `release.yml` workflow bumps it, then publishes the release using the bundle CI built, after CI passes on `master`; see [Releasing](releasing.md).
