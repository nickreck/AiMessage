# agentctl

## Commits and pull requests

- Commit every change you make as soon as it is done and verified (build and tests pass), one commit per logical change, with a message that says what changed and why.
- Push every commit to the branch's draft pull request right after committing. If the branch has no PR, open one as a draft (`gh pr create --draft`) with a title and description that say what the work is. Never work on `master` directly: if the current branch is `master`, or its PR is already merged or closed, create a new branch first and open the draft from that.
- Give every PR a meaningful body: what changed and why, how it was checked, and what was not checked. Never leave a placeholder. Update the body (`gh pr edit --body-file`) whenever you push more work, so it always describes the whole PR.
- Keep the PR a draft while work continues. Mark it ready for review (`gh pr ready`) only when the user asks, which they do after trying the PR's preview build (see docs/releasing.md, "PR previews"). Never mark it ready on your own, and never merge it.
- Don't commit secrets or local settings (.env, .claude/settings.local.json).
- Subagents follow this too: when an agent finishes a change, it commits and pushes it.

## Building

- Go: `go build ./... && go test ./...` from the repo root; keep `gofmt -l .` clean.
- Mac app: `export DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer` first, then `swift build && swift test` in `apps/mac`.
- After changing API types, regenerate `api/openapi.json` with `go run ./cmd/agentctl api-schema`.
