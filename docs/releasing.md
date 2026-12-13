# Releasing

Releases are automated. The authoritative steps are in [`.cursor/skills/release-master/SKILL.md`](../.cursor/skills/release-master/SKILL.md) and [Development](development.md); follow those if this page ever differs.

## What ships

One Homebrew cask. The repository is the tap `nickreck/agentctl`; there is no formula, because a formula and a cask with the same name collide. The cask installs `Agentctl.app` and links `Contents/MacOS/agentctl-cli` as `agentctl`. The bundle holds the SwiftUI app, the Go CLI and daemon, and `libonnxruntime.dylib` in `Contents/Frameworks`.

## Version files

Four spots hold the version; CI fails when they disagree. `scripts/bump-version.sh <x.y.z|patch|minor|major>` rewrites all of them.

| File | Field |
| --- | --- |
| `internal/version/version.go` | `var Version` |
| `cmd/agentctl/main.go` | `var version` |
| `scripts/build-mac-app.sh` | `CFBundleShortVersionString` and `CFBundleVersion` |

You normally do not edit them: the release workflow bumps the version itself (below). Never edit `version` or `sha256` in `Casks/agentctl.rb`. The release workflow writes them after the release is published and the cask is validated. The cask may trail the code; CI fails if it is ahead of `internal/version/version.go`.

## Automatic version bumps

Push to `master`. When CI succeeds, `.github/workflows/release.yml` runs `scripts/release-decide.sh` against the latest `origin/master`:

- Tag `vX.Y.Z` for the current version does not exist yet (you bumped by hand): release that version as is. Manual bumps still work.
- The tag exists: bump the **patch** version, or the minor or major version when a commit since that tag has the marker `[minor]` or `[major]` in its message (lower parts reset to 0; major wins).
- Skip the release (no bump, no tag) when every commit since the tag says `[no release]`, or only touches `docs/**`, `*.md`, `.cursor/**` or `Casks/**`. The run's summary says why.
- A bump is committed as `Release X.Y.Z [skip ci]` by `github-actions[bot]` and pushed to `master`, retrying when `master` moved. The tag, build and cask all use that commit, so the tag always points at the commit whose files hold the version.
- Runs share the `release` concurrency group, and the script re-fetches `master` and re-reads the version each time, so two quick pushes cannot bump from the same base. If a newer non-bot commit is already on `master`, the older run skips and the newer push releases both.

Run the bump locally with `scripts/bump-version.sh minor` if you want to choose the version in your own commit.

## How a release happens

When CI succeeds on a push to `master` (or `release.yml` is run manually on `master`), `.github/workflows/release.yml`:

1. Decides the version and bumps it if needed (above), or skips.
2. Checks that the four version spots agree and are `x.y.z`.
3. Builds the bundle with `AGENTCTL_REQUIRE_ONNX=1`, smoke tests it, and zips it as `Agentctl-X.Y.Z.zip`.
4. Tags `vX.Y.Z` at the released commit (the bump commit when there was one) and publishes the GitHub release with the zip.
5. Validates the cask by installing it with Homebrew from a temporary tap.
6. Commits the new cask `version` and `sha256` to `master` as `github-actions[bot]` (`[skip ci]`).

Re-running is safe. A leftover draft is deleted, an already published version only reconciles the cask, and a tag at a different commit fails instead of being moved. Re-running after a finished release finds no code commits since the tag and skips. Re-run with `gh run rerun` or `gh workflow run release.yml --ref master`.

## Verify

```bash
brew update --force && brew upgrade --cask nickreck/agentctl/agentctl
agentctl version
```

Releases are done only when asked. See [Development](development.md) for CI.
