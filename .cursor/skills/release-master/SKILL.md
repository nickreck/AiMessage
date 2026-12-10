---
name: release-master
description: >-
  Bump agentctl version, commit all release-worthy changes, and push to
  origin master (Homebrew formula included). Use when the user asks to version
  bump, release, ship, commit and push to master, or bump brew.
---

# Release on master

Run only when the user explicitly asks to version bump, commit, and/or push. Do not release on your own after unrelated edits.

## Version files (keep in sync)

| File | What to change |
|------|----------------|
| `cmd/agentctl/main.go` | `var version = "x.y.z"` |
| `Formula/agentctl.rb` | `version "x.y.z"` |

The formula build passes `-X main.version=#{version}`; the test runs `agentctl version` against that string.

## Choose the version

1. If the user names a version (e.g. `0.3.0`), use it.
2. Otherwise read the current version from `main.go`, then:
   - **Patch** (`z+1`): fixes, small tweaks, docs-only.
   - **Minor** (`y+1`, `z=0`): new features or noticeable UX changes.
   - **Major** (`x+1`): breaking changes (rare for this repo).

Match recent commit tone, e.g. `Bump release version to 0.3.0 for Homebrew.` as a dedicated commit only when the user wants version-only; usually fold the version into the feature commit subject: `… (0.3.0).`

## Pre-flight

In parallel:

```bash
git status
git diff
git log -3 --oneline
```

Before commit:

- Exclude secrets (`.env`, credentials).
- If Go code changed: `go vet ./...` and `go test ./...`.
- Update `README.md` / `docs/` when behavior changed; skip if the user asked for a version-only bump.

## Commit

Follow repository git safety rules:

- Never change `git config`, skip hooks, or force-push `master`.
- Stage only what belongs in the release; `git add` relevant paths or `-A` when the user intends a full ship.
- Message via HEREDOC; summarize **why** in 1–2 sentences (feature/fix), mention version in subject when appropriate.

Example:

```bash
git add -A
git commit -m "$(cat <<'EOF'
Improve model discovery, create flow, and themed tmux sessions (0.3.0).

Discover models from grok models and claude --help, show them in one grouped dropdown without a default agent step, capture live agent panes in the UI, and style tmux to match the terminal.
EOF
)"
git status
```

## Push to master

```bash
git push origin master
```

Protected `master` may block the first push. Retry the **same** command with smart-mode approval (`request_smart_mode_approval: true` and the exact block reason). Do not use `--force` unless the user explicitly requests it.

## Report back

Tell the user:

- New version number
- Commit hash and one-line subject
- Confirm push reached `origin/master`

Optional reminder from the formula caveats: after push, locals can run `brew upgrade --fetch nickreck/agentctl/agentctl`.