# Contributing to Guild

Guild is a guild of AI craftsmen, and it is built the same way it works: plan before you build, keep each piece small, have the work reviewed, and test what you make. If that sounds like how you like to work, join the guild. You are welcome here, whether you fix a typo in the docs or build a feature.

The app, the code, the command (`guild`) and the data folder (`~/.guild`) all use the name Guild.

To report a security problem, don't open an issue: follow [SECURITY.md](SECURITY.md).

## Pick something to work on

1. Open the [issues](https://github.com/nickreck/Guild/issues) and look for one that is small and clear. Docs fixes, error messages and tests are good first pieces.
2. Say you are taking it, in a comment, so two people do not build the same thing.
3. If you have an idea that is bigger than an issue, open an issue first and describe the problem. It is easier to agree on the plan before the code exists.

Before you change an area you do not know, read its page in the [docs](docs/README.md). [Development](docs/development.md) has the layout of the repository.

## Build and test

Go (1.26 or later):

```bash
go build ./...
go test ./internal/analytics/   # the packages you changed
gofmt -l .                      # must print nothing
```

Run `go test` on the packages you changed. Unit tests use a mock of the store (`internal/store/storetest`) and never open a database; the tests that need a real SQLite database are in files tagged `//go:build integration`, so run `go test -tags integration ./internal/daemon/` (for example) when you change code they cover. After changing the store's methods, run `go generate ./internal/store` to refresh the interface and the mock. CI runs `go test ./...` and `go test -tags integration` in separate jobs. Don't run the full `-race` suite as a routine check, because it takes a long time. Use `-race -shuffle=on` on one package when you are chasing a flaky or concurrency bug.

Mac app (needs a full Xcode):

```bash
export DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer
cd apps/mac
swift build && swift test
```

If you change API types, regenerate the contract with `go run ./cmd/guild api-schema > api/openapi.json`. CI fails when the checked-in file differs.

Use `GUILD_HOME=/tmp/ac` when you run a development daemon, so it does not touch your real data. [Development](docs/development.md) has the rest.

## Tests must be isolated

A test builds what it needs and cleans up after itself. In short:

- Use `t.TempDir()` for files, `t.Setenv()` for environment (including `HOME`, `PATH` and `GUILD_HOME`) and `t.Cleanup()` for anything it starts.
- Never touch the real `~/.guild`, `~/.claude`, `~/.grok` or the network, and don't share a file, port or socket between tests.
- Reset any package-level state a test fills, at the start and in cleanup.
- Never wait with a fixed sleep. Poll for the condition with a generous deadline.
- Don't use `t.Parallel()` in a test that sets environment variables or touches a process-wide resource.

The full rules are in [CLAUDE.md](CLAUDE.md#tests).

## Branches and pull requests

1. Never work on `master`. Make a branch for your change.
2. Commit each logical change as soon as it builds and its tests pass. Say what changed and why.
3. Open a **draft** pull request. Give it a meaningful body: what changed and why, how you checked it, and what you did not check. Keep the body up to date as you push more work, so it always describes the whole PR. The pull request template sets out these sections for you.
4. Give it exactly one release label, as soon as you open it: `major` (breaking), `minor` (new feature), `patch` (fix or small change) or `no-release` (CI, docs, nothing to ship). The `Release label` check fails without one, and the label decides the version bump on merge. When unsure, use `patch` for fixes and `minor` for features.
5. Every PR gets a preview build. We recommend trying it. [Releasing](docs/releasing.md) explains PR previews.
6. Keep the PR a draft while the work continues. When the work is done and every CI check on the draft PR has passed, mark it ready for review with `gh pr ready`. If a check is still running, wait. If one fails, fix it. Never merge it yourself.
7. Every change must pass all unit tests. Run the tests of the packages you changed before you commit (`swift build && swift test` in `apps/mac` when you change the Mac app). CI runs the full suites, and a PR is never marked ready while a check is failing or pending.
8. Update every doc your change makes out of date: README.md, this file, every page under `docs/`, the route summaries in `internal/daemon/openapi.go` (regenerate `api/openapi.json`) and the help text in the Mac app.
9. Update every GIF in `assets/` whose screens your change alters, following "Recording the GIF walkthroughs" in [docs/development.md](docs/development.md).
10. In the PR body, list the docs and GIFs you updated, or say none were affected. Say what to check in the preview build, as an engineer and, for UI changes, as a domain expert.
11. If you took screenshots of a UI change, put them in the PR body as images, as described in "Screenshots in pull requests" in [docs/development.md](docs/development.md).

Don't commit secrets or local settings such as `.env` or `.claude/settings.local.json`.

## One view, two audiences

The Mac app has one view. Commissions and errands are listed together and started from the same New menu. There is no second view to keep in step.

The `audience` setting changes how much technical detail a person sees. An **engineer** (the default) sees key hints everywhere. A **domain expert** sees none, but every key still works. So, when you change the UI:

- Show a key hint only through the shared helpers (`model.tip`, the hint bar, the palette's hint column). Don't print keys in your own strings.
- Keep wording plain enough for a domain expert. Technical detail belongs where engineers look for it.
- In the PR body, say what to check in the preview build as an engineer and as a domain expert.

## How review works here

Every piece of work is reviewed before it counts, and that includes yours. A reviewer will read the diff and ask whether it does what the PR says, whether it is tested, and whether it stays inside its scope. Fixes you are asked for are a normal part of the craft, not a verdict on you.

## Questions

Open an issue on [GitHub](https://github.com/nickreck/Guild/issues). Welcome to the guild.
