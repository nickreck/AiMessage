# agentctl

## Commits

- Commit every change you make as soon as it is done and verified (build and tests pass), one commit per logical change, with a message that says what changed and why.
- Commit only. Do not push unless the user asks for it in this conversation.
- Commit on the current branch. Don't commit secrets or local settings (.env, .claude/settings.local.json).
- Subagents follow this too: when an agent finishes a change, it commits it.

## Building

- Go: `go build ./... && go test ./...` from the repo root; keep `gofmt -l .` clean.
- Mac app: `export DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer` first, then `swift build && swift test` in `apps/mac`.
- After changing API types, regenerate `api/openapi.json` with `go run ./cmd/agentctl api-schema`.
