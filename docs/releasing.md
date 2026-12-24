# Releasing

Releases are automated. This page is the source for the release steps; [Development](development.md) covers CI. Follow them if anything else in the repo ever differs.

## What ships

One Homebrew cask. The repository is the tap `nickreck/Guild`; there is no formula, because a formula and a cask with the same name collide. The cask installs `Guild.app` and links `Contents/MacOS/guild-cli` as `guild`. The bundle holds the SwiftUI app, the Go CLI and daemon, and `libonnxruntime.dylib` in `Contents/Frameworks`.

## Version files

Two spots hold the version; `scripts/check-versions.sh` fails when they disagree (CI, the release workflow and `release-decide.sh` all call it). `scripts/bump-version.sh <x.y.z|patch|minor|major>` rewrites both.

| File | Field |
| --- | --- |
| `internal/version/version.go` | `var Version` |
| `cmd/guild/main.go` | `var version` |

The Info.plist has no version of its own: `scripts/build-mac-app.sh` stamps it, and the Go binary (`-ldflags -X main.version`), from the `VERSION` environment variable (default: `version.go`). That is what lets CI build the bundle for the next version before the bump commit exists. The same way, CI stamps the cloud address (`-X github.com/nickreck/guild/internal/config.cloudURL`) from the repo variable `GUILD_CLOUD_DOMAIN`, which holds a host; an empty variable keeps the default in `internal/config`.

You normally do not edit them: the release workflow bumps the version itself (below). Never edit `version` or `sha256` in `Casks/guild.rb`. The release workflow writes them in the release commit, after the cask is validated. The cask may trail the code; CI fails if it is ahead of `internal/version/version.go`.

## Automatic version bumps

Push to `master`. When CI succeeds, `.github/workflows/release.yml` runs `scripts/release-decide.sh` against the latest `origin/master`:

- Tag `vX.Y.Z` for the current version does not exist yet (you bumped by hand): release that version as is. Manual bumps still work.
- The tag exists: bump by the **release label** of the PRs merged since that tag: `major`, `minor` or `patch` (biggest wins; lower parts reset to 0). **Every PR must carry exactly one of `major`, `minor`, `patch` or `no-release`**; the `Release label` check (`.github/workflows/pr-label.yml`) fails a PR without one.
- Skip the release (no bump, no tag) when every PR since the tag is labelled `no-release`, or only touches `docs/**`, `*.md`, `.cursor/**` or `Casks/**`. The run's summary says why.
- The decision only picks the version; nothing is committed yet. The release job applies the bump, reuses the bundle CI built, then makes **one** commit, `Release X.Y.Z [skip ci]`, by `github-actions[bot]`, holding the version files and the cask `version` and `sha256`. The tag points at that commit. If `master` moved past the base commit in the meantime, the release is abandoned and the newer push releases both.
- Runs share the `release` concurrency group, and the script re-fetches `master` and re-reads the version each time, so two quick pushes cannot bump from the same base. If a newer non-bot commit is already on `master`, the older run skips and the newer push releases both.

Run the bump locally with `scripts/bump-version.sh minor` if you want to choose the version in your own commit.

## How a release happens

The bundle is built once, in CI.

1. On a push to `master`, the `bundle` job in `ci.yml` first runs `DRY_RUN=1 scripts/release-decide.sh`: the same decision and next version as below, with no commit or push.
2. The `bundle` job (the Go checks run in the parallel Linux `test` job; this job runs the Swift tests first, which PRs skip when no Swift or API file changed) builds `Guild.app` with that version and `GUILD_REQUIRE_ONNX=1`, runs `scripts/smoke-test.sh` on it, and uploads the artifact `release-bundle` (`Guild-X.Y.Z.zip`, its `.sha256`, and the commit and version it was built from).
3. When CI succeeds, `.github/workflows/release.yml` decides again against the latest `master` and either skips or goes on.
4. It runs on Linux and builds nothing. It downloads `release-bundle` from the triggering CI run (a manual `workflow_dispatch` run looks up the successful CI run for the latest `master` commit) and checks that the checksum, the plist version and the bundle's files match the version being released, and that nothing but the version files, the cask and docs changed since CI built it. If any check fails, or there is no such artifact (master moved, no successful CI run, an expired artifact), the release fails with an error: let CI run on the latest `master` (or re-run it), then re-run the release.
5. Commits the version bump and the cask to `master` as one `Release X.Y.Z [skip ci]` commit.
6. Tags `vX.Y.Z` at that commit, publishes the GitHub release with the zip and checks that the download URL serves the zip the cask hashes.

Re-running is safe. A leftover draft is deleted, an already published version only reconciles the cask, and a tag that is not on `master` fails instead of being moved. Re-running after a finished release only reconciles (nothing to publish or commit). Re-run with `gh run rerun` or `gh workflow run release.yml --ref master`.

## PR previews

On a pull request the same `bundle` job builds an installable preview instead: **Guild Preview.app**, version `X.Y.Z-pr<N>.<run number>` (the plist short version stays `X.Y.Z`, the build number is the run number), uploaded as the artifact `Guild-Preview-pr<N>` for 14 days. It has its own bundle id (`com.nickreck.guild.preview`) and its own data folder, `~/.guild-preview`, set by an `GuildHome` key in its Info.plist that the app exports as `GUILD_HOME` for itself and its daemon. A PR's database migrations never touch `~/.guild`, and its daemon uses `~/.guild-preview/daemon/daemon.sock`, not the installed app's. A same-repo PR also gets one sticky comment (found by a hidden marker) with the version, commit, run link and install command. Fork PRs have a read-only token and skip the comment; the artifact is on the run page.

```bash
scripts/install-preview.sh 123              # latest preview of PR 123 -> /Applications, opens it
scripts/install-preview.sh --uninstall      # quit and remove it (--purge also deletes ~/.guild-preview)
```

It needs `gh` signed in. The preview never installs global hooks: `setup`, `memory wire` and `update` from its CLI skip `~/.claude` and `~/.grok`. Its sessions get per-session hook settings, and the installed app's global hooks reach the preview's daemon through the `GUILD_HOME` its sessions inherit. If an older preview left its own hooks there, installing or uninstalling a preview points them back at the installed app (or removes them when there is none).

## Verify

```bash
brew update --force && brew upgrade --cask nickreck/guild/guild
guild version
```

Releases are done only when asked. See [Development](development.md) for CI.

## Pushing to master (GitHub App)

`master` is protected by the "main" ruleset (no deletion, no force push, pull request required). The release workflow pushes the `Release X.Y.Z [skip ci]` commit (version files and cask) through a GitHub App (ID 6200310, client ID `Iv23liRJvDpNLEYhmX3p`, which is public and set in the workflows) that is on the ruleset's bypass list; the built-in `GITHUB_TOKEN` cannot bypass it. The `decide` and `release` jobs mint a token with `actions/create-github-app-token` from the app's client ID and the repo secret `RELEASE_APP_PRIVATE_KEY` and pass it to `actions/checkout`, so `git push` authenticates as the app. The commits are still authored as `github-actions[bot]` (`release-decide.sh` identifies bot commits by that name). The same token is exported as `GH_TOKEN`, so the `gh` calls that create, upload and publish the release also run as the app; only `download-artifact` keeps `github.token` (it needs `actions: read` on the run). The PR preview comment in `ci.yml` is posted as the app too, falling back to `github.token` when the app can't mint a token (secrets missing, as on Dependabot PRs, or the app lacks **Pull requests: Read and write**). The commit message carries `[skip ci]`, so the app's push does not start CI (and so no Release run follows).

To rotate the key: in the app's settings generate a new private key, run `gh secret set RELEASE_APP_PRIVATE_KEY --repo nickreck/Guild < new-key.pem`, then delete the old key in the app's settings and the .pem file locally. If the secrets are missing the workflow fails early with a message naming them.
