# Releasing

Releases are automated. The authoritative steps are in [`.cursor/skills/release-master/SKILL.md`](../.cursor/skills/release-master/SKILL.md) and [Development](development.md); follow those if this page ever differs.

## What ships

One Homebrew cask. The repository is the tap `nickreck/agentctl`; there is no formula, because a formula and a cask with the same name collide. The cask installs `Agentctl.app` and links `Contents/MacOS/agentctl-cli` as `agentctl`. The bundle holds the SwiftUI app, the Go CLI and daemon, and `libonnxruntime.dylib` in `Contents/Frameworks`.

## Version files

Bump these three together. CI fails when they disagree.

| File | Field |
| --- | --- |
| `internal/version/version.go` | `var Version` |
| `cmd/agentctl/main.go` | `var version` |
| `scripts/build-mac-app.sh` | `CFBundleShortVersionString` and `CFBundleVersion` |

Never edit `version` or `sha256` in `Casks/agentctl.rb`. The release workflow writes them after the release is published and the cask is validated. The cask may trail the code; CI fails if it is ahead of `internal/version/version.go`.

A pull request that changes code must raise the version in `internal/version/version.go`; patch for fixes, minor for features.

## How a release happens

When CI succeeds on a push to `master` (or `release.yml` is run manually on `master`), `.github/workflows/release.yml`:

1. Checks that the three version files agree and are `x.y.z`.
2. Builds the bundle with `AGENTCTL_REQUIRE_ONNX=1`, smoke tests it, and zips it as `Agentctl-X.Y.Z.zip`.
3. Tags `vX.Y.Z` at the CI-tested commit and publishes the GitHub release with the zip.
4. Validates the cask by installing it with Homebrew from a temporary tap.
5. Commits the new cask `version` and `sha256` to `master` as `github-actions[bot]` (`[skip ci]`).

Re-running is safe. A leftover draft is deleted, an already published version only reconciles the cask, and a tag at a different commit fails instead of being moved. Re-run with `gh run rerun` or `gh workflow run release.yml --ref master`.

## Verify

```bash
brew update --force && brew upgrade --cask nickreck/agentctl/agentctl
agentctl version
```

Releases are done only when asked. See [Development](development.md) for CI.
