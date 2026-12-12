---
name: release-master
description: >-
  Bump the agentctl version, build the Mac app bundle, publish a GitHub release
  zip, update the Homebrew cask (version and sha256), commit and push to origin
  master. Use when the user asks to version bump, release, ship, commit and push
  to master, or bump brew.
---

# Release agentctl

Run only when the user explicitly asks to version bump, release, commit, and/or push. Do not release on your own after unrelated edits.

## What ships

agentctl is distributed as one Homebrew **cask** (the repository is the tap `nickreck/agentctl`). There is no formula; a formula and a cask with the same name collide.

The cask installs `Agentctl.app`. The bundle holds:

| Path in the bundle | What it is |
|--------------------|------------|
| `Contents/MacOS/Agentctl` | the SwiftUI app |
| `Contents/MacOS/agentctl-cli` | the Go binary (CLI, daemon, `agentctl mcp`). The name differs from `Agentctl` because the volume is case-insensitive |
| `Contents/Frameworks/libonnxruntime.dylib` | the ONNX runtime for the memory embedder, added and signed by `scripts/build-mac-app.sh`. Absent (fetch failed or `AGENTCTL_NO_ONNX=1`) means memory falls back to hash embeddings |

The cask links `Contents/MacOS/agentctl-cli` onto PATH with `binary "...", target: "agentctl"`, so `agentctl` in a terminal is the bundled CLI. Users upgrade with `brew upgrade --cask nickreck/agentctl/agentctl` (`agentctl update` runs it, then restarts the daemon).

The app is ad-hoc signed and not notarized (no Developer ID). Brew-installed apps get `com.apple.quarantine`, so the cask clears it for Agentctl.app in `postflight_steps` (`run "/usr/bin/xattr", args: ["-dr", "com.apple.quarantine", "{{appdir}}/Agentctl.app"]`) and prints a caveat. Current Homebrew rejects legacy `postflight do` blocks in `brew style` and requires `postflight_steps`; relative args are not resolved against `base:` (only the command is), so use the `{{appdir}}` template in args. `brew style` must be run on the file path (`brew style Casks/agentctl.rb`); running it by token autocorrects the tap clone under `/opt/homebrew/Library/Taps`, not the repo.

## Version files (keep in sync)

| File | What to change |
|------|----------------|
| `internal/version/version.go` | `var Version = "x.y.z"` |
| `cmd/agentctl/main.go` | `var version = "x.y.z"` (overrides the above at start-up) |
| `Casks/agentctl.rb` | `version "x.y.z"` (and `sha256`, see below) |
| `scripts/build-mac-app.sh` | `CFBundleShortVersionString` and `CFBundleVersion` in the Info.plist heredoc |

CI fails a PR that changes code without raising `internal/version/version.go`, and fails when these files disagree.

## Choose the version

1. If the user names a version, use it.
2. Otherwise read the current version from `internal/version/version.go`, then:
   - **Patch** (`z+1`): fixes, small tweaks, docs-only.
   - **Minor** (`y+1`, `z=0`): new features or noticeable UX changes.
   - **Major** (`x+1`): breaking changes (rare for this repo).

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
- `go run ./cmd/agentctl api-schema | diff -u api/openapi.json -` is clean (regenerate `api/openapi.json` when routes or types changed).
- Update `README.md` / `docs/` when behavior changed; skip if the user asked for a version-only bump.

## Build the release zip and compute the cask checksum

```bash
V=x.y.z
scripts/build-mac-app.sh                      # writes dist/Agentctl.app (ad-hoc signed)
test -x dist/Agentctl.app/Contents/MacOS/agentctl-cli
# The script also fetches and signs libonnxruntime.dylib into Contents/Frameworks
# (scripts/fetch-onnxruntime.sh). For a release, make a failed fetch fatal:
#   AGENTCTL_REQUIRE_ONNX=1 scripts/build-mac-app.sh
test -f dist/Agentctl.app/Contents/Frameworks/libonnxruntime.dylib
ditto -c -k --sequesterRsrc --keepParent dist/Agentctl.app "dist/Agentctl-$V.zip"
SHA=$(shasum -a 256 "dist/Agentctl-$V.zip" | awk '{print $1}')
sed -i '' -E "s/^  sha256 \".*\"/  sha256 \"$SHA\"/" Casks/agentctl.rb
sed -i '' -E "s/^  version \".*\"/  version \"$V\"/" Casks/agentctl.rb
```

The cask `url` is `https://github.com/nickreck/agentctl/releases/download/v#{version}/Agentctl-#{version}.zip`, so the zip must be uploaded under exactly that name. Until the first real release the checked-in `sha256` is all zeros (a placeholder); never leave a placeholder in a commit that is tagged as a release.

## Commit

Follow repository git safety rules:

- Never change `git config`, skip hooks, or force-push `master`.
- Stage only what belongs in the release; `git add` relevant paths or `-A` when the user intends a full ship.
- Message via HEREDOC; summarize **why** in 1-2 sentences, mention the version in the subject when appropriate (`<Subject> (x.y.z).`).

## Push, tag, publish the release

```bash
git push origin master
git tag "v$V" && git push origin "v$V"
gh release create "v$V" "dist/Agentctl-$V.zip" --title "agentctl $V" --notes "<changes>"
```

Commit the cask change (with the real `sha256`) together with the version bump, and upload the zip before anyone runs `brew upgrade`. Protected `master` may block the first push: retry the **same** command with smart-mode approval, never `--force` unless the user explicitly asks.

## Verify the install path

```bash
brew update --force   # plain `brew update` can skip the pull right after a push
brew upgrade --cask nickreck/agentctl/agentctl   # or brew install --cask on a clean machine
agentctl version                                  # prints "agentctl x.y.z"
```

If `agentctl version` is old, the cask `binary` link or the zip is stale: check that `command -v agentctl` resolves into `/Applications/Agentctl.app/Contents/MacOS/agentctl-cli`.

## Report back

Tell the user:

- New version number
- Commit hash and one-line subject
- Release URL and the `sha256` written into the cask
- Confirm push reached `origin/master`
