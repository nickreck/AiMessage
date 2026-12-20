# Contributing to Guild

Guild is a guild of AI craftsmen, and it is built the same way it works: plan before you build, keep each piece small, have the work inspected, and test what you make. If that sounds like how you like to work, join the guild. You are welcome here, whether you fix a typo in the docs or build a feature.

The app is called Guild. The code, the command and the data folder are still named `aimessage`, so you will see that name in paths and commands.

## Pick something to work on

1. Open the [issues](https://github.com/nickreck/AiMessage/issues) and look for one that is small and clear. Docs fixes, error messages and tests are good first pieces.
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

Run `go test` on the packages you changed. CI runs `go test ./...`. Don't run the full `-race` suite as a routine check, because it takes a long time. Use `-race -shuffle=on` on one package when you are chasing a flaky or concurrency bug.

Mac app (needs a full Xcode):

```bash
export DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer
cd apps/mac
swift build && swift test
```

If you change API types, regenerate the contract with `go run ./cmd/aimessage api-schema > api/openapi.json`. CI fails when the checked-in file differs.

Use `AIMESSAGE_HOME=/tmp/ac` when you run a development daemon, so it does not touch your real data. [Development](docs/development.md) has the rest.

## Tests must be isolated

A test builds what it needs and cleans up after itself. In short:

- Use `t.TempDir()` for files, `t.Setenv()` for environment (including `HOME`, `PATH` and `AIMESSAGE_HOME`) and `t.Cleanup()` for anything it starts.
- Never touch the real `~/.aimessage`, `~/.claude`, `~/.grok` or the network, and don't share a file, port or socket between tests.
- Reset any package-level state a test fills, at the start and in cleanup.
- Never wait with a fixed sleep. Poll for the condition with a generous deadline.
- Don't use `t.Parallel()` in a test that sets environment variables or touches a process-wide resource.

The full rules are in [CLAUDE.md](CLAUDE.md#tests).

## Branches and pull requests

1. Never work on `master`. Make a branch for your change.
2. Commit each logical change as soon as it builds and its tests pass. Say what changed and why.
3. Open a **draft** pull request. Give it a meaningful body: what changed and why, how you checked it, and what you did not check. Keep the body up to date as you push more work, so it always describes the whole PR.
4. Give it exactly one release label, as soon as you open it: `major` (breaking), `minor` (new feature), `patch` (fix or small change) or `no-release` (CI, docs, nothing to ship). The `Release label` check fails without one, and the label decides the version bump on merge. When unsure, use `patch` for fixes and `minor` for features.
5. Every PR gets a preview build. Try it before you ask for review. [Releasing](docs/releasing.md) explains PR previews.
6. Keep the PR a draft while the work continues, and mark it ready for review when you are done.

Don't commit secrets or local settings such as `.env` or `.claude/settings.local.json`.

## One view, two audiences

The Mac app has one view. Commissions and errands are listed together and started from the same New menu. There is no second view to keep in step.

The `audience` setting changes how much technical detail a person sees. An **engineer** (the default) sees key hints everywhere. A **domain expert** sees none, but every key still works. So, when you change the UI:

- Show a key hint only through the shared helpers (`model.tip`, the hint bar, the palette's hint column). Don't print keys in your own strings.
- Keep wording plain enough for a domain expert. Technical detail belongs where engineers look for it.
- Check the change as both an engineer and a domain expert in the preview build, and say in the PR body which you checked.

## How review works here

Every piece of work is inspected before it counts, and that includes yours. An inspector will read the diff and ask whether it does what the PR says, whether it is tested, and whether it stays inside its scope. Fixes you are asked for are a normal part of the craft, not a verdict on you.

## Questions

Open an issue on [GitHub](https://github.com/nickreck/AiMessage/issues). Welcome to the guild.
