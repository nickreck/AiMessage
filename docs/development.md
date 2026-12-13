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
| `scripts` | `build-mac-app.sh`, `fetch-onnxruntime.sh` |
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
| `AGENTCTL_CLI_BIN` | Use this prebuilt CLI binary instead of running `go build` |
| `AGENTCTL_NO_ONNX=1` | Skip bundling ONNX Runtime; memory uses hash embeddings unless a runtime is installed |
| `AGENTCTL_REQUIRE_ONNX=1` | Make a failed ONNX fetch fatal (use for releases) |
| `AGENTCTL_CACHE` | Cache folder for the downloaded runtime, default `~/.cache/agentctl` |

## Help text and docs

The command list lives in the `helpText` constant in `internal/cli/cli.go`; [Command line](command-line.md) embeds it. When you change one, change the other. A change in behavior should update the matching guide in this folder.

## CI

`.github/workflows/ci.yml` runs on pull requests and on pushes to `master`:

| Job | Checks |
| --- | --- |
| `go` | `gofmt`, `go vet`, `go test ./...`, build with `CGO_ENABLED=0`, OpenAPI drift |
| `vuln` | `govulncheck` |
| `mac` | `swift build`, `swift test` (includes the contract test), then builds the bundle, verifies the signature and runs `agentctl-cli version` |
| `version` | The version in `internal/version/version.go`, `cmd/agentctl/main.go` and the plist in `scripts/build-mac-app.sh` must agree, and `Casks/agentctl.rb` must not be ahead of them (the release workflow writes the cask). On a pull request, any change under `cmd`, `internal`, `apps`, `scripts`, `go.mod`, `go.sum` or `Casks` other than tests must raise the version in `internal/version/version.go`, and it must not go down |

Docs-only changes need no bump. The `release.yml` workflow publishes releases after CI passes on `master`; see [Releasing](releasing.md).
