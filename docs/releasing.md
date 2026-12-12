# Releasing

This page summarizes the process. The authoritative steps are in [`.cursor/skills/release-master/SKILL.md`](../.cursor/skills/release-master/SKILL.md); follow that file if the two ever differ.

## What ships

One Homebrew cask. The repository is the tap `nickreck/agentctl`; there is no formula, because a formula and a cask with the same name collide. The cask installs `Agentctl.app` and links `Contents/MacOS/agentctl-cli` as `agentctl`. The bundle holds the SwiftUI app, the Go CLI and daemon, and (when the fetch succeeded) `libonnxruntime.dylib` in `Contents/Frameworks`.

## Version files

These four must agree, and CI fails when they do not:

| File | Field |
| --- | --- |
| `internal/version/version.go` | `var Version` |
| `cmd/agentctl/main.go` | `var version` |
| `Casks/agentctl.rb` | `version` (and `sha256`) |
| `scripts/build-mac-app.sh` | `CFBundleShortVersionString` and `CFBundleVersion` |

A pull request that changes code must raise the version in `internal/version/version.go`; patch for fixes, minor for features.

## Steps

1. Choose the version and update the four files.
2. Run `gofmt -l .`, `go vet ./...`, `go test ./...`, `swift test --package-path apps/mac`, and check `go run ./cmd/agentctl api-schema | diff -u api/openapi.json -`.
3. Build with `AGENTCTL_REQUIRE_ONNX=1 scripts/build-mac-app.sh`, confirm the ONNX runtime is in `Contents/Frameworks`, and zip it with `ditto -c -k --sequesterRsrc --keepParent dist/Agentctl.app dist/Agentctl-X.Y.Z.zip`.
4. Put the zip's `shasum -a 256` into the cask. The checked-in checksum is all zeros until the first real release; never tag a release with the placeholder.
5. Commit, push `master`, tag `vX.Y.Z`, and create the GitHub release with the zip uploaded as `Agentctl-X.Y.Z.zip` (the cask downloads exactly that name) before anyone runs `brew upgrade`.
6. Verify: `brew upgrade --cask nickreck/agentctl/agentctl` then `agentctl version`.

Releases are done only when asked. See [Development](development.md) for CI.
