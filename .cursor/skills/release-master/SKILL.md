---
name: release-master
description: >-
  Release AiMessage: push to origin master; CI bumps the version, builds the Mac
  app, publishes the GitHub release and updates the Homebrew cask. Use when the
  user asks to version bump, release, ship, commit and push to master, or bump
  brew.
---

# Release AiMessage

Run only when the user explicitly asks to version bump, release, commit, and/or push. Do not release on your own after unrelated edits.

## What ships

AiMessage is distributed as one Homebrew **cask** (the repository is the tap `nickreck/AiMessage`). There is no formula; a formula and a cask with the same name collide.

The cask installs `AiMessage.app`. The bundle holds:

| Path in the bundle | What it is |
|--------------------|------------|
| `Contents/MacOS/AiMessage` | the SwiftUI app |
| `Contents/MacOS/aimessage-cli` | the Go binary (CLI, daemon, `aimessage mcp`). The name differs from `AiMessage` because the volume is case-insensitive |
| `Contents/Frameworks/libonnxruntime.dylib` | the ONNX runtime for the memory embedder, added and signed by `scripts/build-mac-app.sh`. Absent (fetch failed or `AIMESSAGE_NO_ONNX=1`) means memory falls back to hash embeddings |

The cask links `Contents/MacOS/aimessage-cli` onto PATH with `binary "...", target: "aimessage"`, so `aimessage` in a terminal is the bundled CLI. Users upgrade with `brew upgrade --cask nickreck/aimessage/aimessage` (`aimessage update` runs it, then restarts the daemon).

The app is ad-hoc signed and not notarized (no Developer ID). Brew-installed apps get `com.apple.quarantine`, so the cask clears it for AiMessage.app in `postflight_steps` (`run "/usr/bin/xattr", args: ["-dr", "com.apple.quarantine", "{{appdir}}/AiMessage.app"]`) and prints a caveat. Current Homebrew rejects legacy `postflight do` blocks in `brew style` and requires `postflight_steps`; relative args are not resolved against `base:` (only the command is), so use the `{{appdir}}` template in args. `brew style` must be run on the file path (`brew style Casks/aimessage.rb`); running it by token autocorrects the tap clone under `/opt/homebrew/Library/Taps`, not the repo.

## Version files (CI bumps them)

| File | What changes |
|------|----------------|
| `internal/version/version.go` | `var Version = "x.y.z"` |
| `cmd/aimessage/main.go` | `var version = "x.y.z"` (overrides the above at start-up) |

The Info.plist is not a spot: `scripts/build-mac-app.sh` stamps it (and the CLI via `-ldflags`) from `VERSION`, so CI can build the bundle before the release commit exists.

`scripts/bump-version.sh <x.y.z|patch|minor|major>` rewrites both spots. `scripts/check-versions.sh` (used by CI and the release workflow) fails when they disagree.

**Do not bump by hand by default.** On a push to `master` the release workflow (`scripts/release-decide.sh`) reads the current version:

- Tag `v<current>` does not exist: releases it as is (a manual bump still works).
- Tag exists: bumps the patch version. The release workflow commits the bump and the cask together as one `Release X.Y.Z [skip ci]` commit by `github-actions[bot]`, and tags that commit.
- Put `[minor]` or `[major]` in any commit message since the last tag to bump minor or major instead (major wins).
- Put `[no release]` in a commit message to avoid a release. A push is skipped when every commit since the last tag has it, or only touches `docs/**`, `*.md`, `.cursor/**` or `Casks/**`.

**Never edit `version` or `sha256` in `Casks/aimessage.rb`.** The release workflow writes them in the release commit, after validating a `brew install`. The cask may trail the code; CI fails if it is ahead of `internal/version/version.go`.

## Choose the version

Default to the automatic patch bump. If the change is a feature or noticeable UX change, put `[minor]` in the commit message; for a breaking change put `[major]`. If the user names an exact version, run `scripts/bump-version.sh x.y.z` and commit it (the tag does not exist yet, so it is released as is).

## Pre-flight

In parallel:

```bash
git status
git diff
git log -3 --oneline
```

Before commit:

- Exclude secrets (`.env`, credentials).
- `gofmt -l .` is empty, `go vet ./...`, `go test ./...`, and `swift test --package-path apps/mac`.
- `go run ./cmd/aimessage api-schema | diff -u api/openapi.json -` is clean (regenerate `api/openapi.json` when routes or types changed).
- Update `README.md` / `docs/` when behavior changed; skip if the user asked for a version-only bump.

## Optional local bundle check

CI builds and smoke tests the release bundle once and the release workflow reuses it; a local build is only a sanity check.

```bash
AIMESSAGE_REQUIRE_ONNX=1 scripts/build-mac-app.sh   # writes dist/AiMessage.app (ad-hoc signed)
scripts/smoke-test.sh dist/AiMessage.app            # daemon endpoints, doctor, GUI launch, in a temp home
test -x dist/AiMessage.app/Contents/MacOS/aimessage-cli
test -f dist/AiMessage.app/Contents/Frameworks/libonnxruntime.dylib
```

The cask `url` is `https://github.com/nickreck/AiMessage/releases/download/v#{version}/AiMessage-#{version}.zip`, so the release asset must be named exactly that.

## Commit

Follow repository git safety rules:

- Never change `git config`, skip hooks, or force-push `master`.
- Stage only what belongs in the release; `git add` relevant paths or `-A` when the user intends a full ship.
- Message via HEREDOC; summarize **why** in 1-2 sentences. Add the `[minor]`, `[major]` or `[no release]` marker when it applies. Do not write those markers in a message unless you mean them: they are matched anywhere in it.

## Push; CI releases

```bash
git push origin master
```

Do not tag or create releases by hand. When CI passes on `master`, `.github/workflows/release.yml` bumps the version if needed (or skips), takes the bundle CI already built for that version (the `release-bundle` artifact; it builds one itself only when the artifact does not match), validates the cask with a brew install, pushes one `Release X.Y.Z [skip ci]` commit (version files and cask) as `github-actions[bot]`, tags it and publishes the release.

Those pushes to `master` go through the GitHub App (ID 6200310, secrets `RELEASE_APP_ID` and `RELEASE_APP_PRIVATE_KEY`), which is on the "main" ruleset's bypass list. Rotate the key by generating a new one in the app settings and running `gh secret set RELEASE_APP_PRIVATE_KEY --repo nickreck/AiMessage < key.pem`; see `docs/releasing.md`.

```bash
gh run list --workflow release.yml -L 3
gh run watch            # pick the release run
git pull --ff-only      # afterwards, to pick up the bot's release commit
```

Re-running is safe: `gh run rerun <id>` or `gh workflow run release.yml --ref master`. Never `--force` push. Protected `master` may block the first push: retry the **same** command with smart-mode approval.

## PR previews

A pull request gets an installable build from CI: **AiMessage Preview.app** with its own data in `~/.aimessage-preview`. The PR gets a sticky comment with the command; install with `scripts/install-preview.sh <PR number>` and remove with `scripts/install-preview.sh --uninstall`. Previews are never released and do not bump the version.

## Manual fallback (CI unavailable)

Only when Actions cannot run. Build with `AIMESSAGE_REQUIRE_ONNX=1 scripts/build-mac-app.sh`, then:

```bash
V=x.y.z
ditto -c -k --sequesterRsrc --keepParent dist/AiMessage.app "dist/AiMessage-$V.zip"
SHA=$(shasum -a 256 "dist/AiMessage-$V.zip" | awk '{print $1}')
sed -i '' -E "s/^  sha256 \".*\"/  sha256 \"$SHA\"/" Casks/aimessage.rb
sed -i '' -E "s/^  version \".*\"/  version \"$V\"/" Casks/aimessage.rb
git push origin master
git tag "v$V" && git push origin "v$V"
gh release create "v$V" "dist/AiMessage-$V.zip" --title "aimessage $V" --notes "<changes>"
```

Upload the zip before anyone runs `brew upgrade`.

## Verify the install path

```bash
brew update --force   # plain `brew update` can skip the pull right after a push
brew upgrade --cask nickreck/aimessage/aimessage   # or brew install --cask on a clean machine
aimessage version                                  # prints "aimessage x.y.z"
```

If `aimessage version` is old, the cask `binary` link or the zip is stale: check that `command -v aimessage` resolves into `/Applications/AiMessage.app/Contents/MacOS/aimessage-cli`.

## Report back

Tell the user:

- New version number (the bot's `Release X.Y.Z` commit, or "skipped" and why)
- Commit hash and one-line subject
- The release workflow run URL and the release URL
- The sha from the bot's release commit (`git pull --ff-only`, then `git log -1 -- Casks/aimessage.rb`)
- Confirm push reached `origin/master`
