# agentctl

## Commits and pull requests

- Commit every change you make as soon as it is done and verified (build and tests pass), one commit per logical change, with a message that says what changed and why.
- Push every commit to the branch's draft pull request right after committing. If the branch has no PR, open one as a draft (`gh pr create --draft`) with a title and description that say what the work is. Never work on `master` directly: if the current branch is `master`, or its PR is already merged or closed, create a new branch first and open the draft from that.
- Every PR must carry exactly one release label, set when you open it (`gh pr create --label patch`, or `gh pr edit N --add-label patch`): `major` (breaking), `minor` (new feature), `patch` (fix or small change) or `no-release` (CI, docs, nothing to ship). The `Release label` check fails without one, and the label decides the version bump on merge. If you open a PR without it, add it immediately. When unsure, `patch` for fixes and `minor` for features; the user may change it.
- Keep the PR a draft while work continues. Mark it ready for review (`gh pr ready`) only when the user asks, which they do after trying the PR's preview build (see docs/releasing.md, "PR previews"). Never mark it ready on your own, and never merge it.
- Don't commit secrets or local settings (.env, .claude/settings.local.json).
- Subagents follow this too: when an agent finishes a change, it commits and pushes it.

## Building

- Go: `go build ./... && go test ./...` from the repo root; keep `gofmt -l .` clean.
- Mac app: `export DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer` first, then `swift build && swift test` in `apps/mac`.
- After changing API types, regenerate `api/openapi.json` with `go run ./cmd/agentctl api-schema`.
