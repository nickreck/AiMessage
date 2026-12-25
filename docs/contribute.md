# Join the guild

Guild helps organizations govern AI coding, and it is built the same way it works: plan before you build, keep each piece small, have the work reviewed, and test what you make. If that is how you like to work, you are welcome here, whether you fix a typo in these docs or build a feature.

The full guide is [CONTRIBUTING.md](https://github.com/nickreck/Guild/blob/master/CONTRIBUTING.md). This page is the short version.

To report a security problem, don't open an issue: follow [SECURITY.md](https://github.com/nickreck/Guild/blob/master/SECURITY.md).

## The craft

- **Plan first.** For anything bigger than an issue, open an issue and describe the problem before you write code. It is easier to agree on a plan than to rework a pull request.
- **Small pieces.** One logical change per commit, and a pull request that stays inside what it says it does.
- **Tested.** New or changed behaviour comes with tests, and every test is isolated: it builds what it needs and leaves nothing behind.
- **Plain words.** The app has one view for two audiences, engineers and domain experts. Keep wording plain, and show key hints only through the shared helpers.

## Your first piece

1. Open the [issues](https://github.com/nickreck/Guild/issues) and pick one that is small and clear. Docs fixes, error messages and tests are good first pieces.
2. Say in a comment that you are taking it, so two people do not build the same thing.
3. Read the page about that area in these docs, and [Development](development.md) for the layout of the repository.

## Build and test

```bash
go build ./...
go test ./internal/analytics/   # the packages you changed (unit tests, no database)
go test -tags integration ./internal/analytics/   # the same package with its real-database tests
gofmt -l .                      # must print nothing
```

For the Mac app, with a full Xcode:

```bash
export DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer
cd apps/mac
swift build && swift test
```

Run a development daemon with `GUILD_HOME=/tmp/ac` so it never touches your real data. Changes to these docs are checked too: `go test ./internal/docsite` fails on a broken link or a page missing from the sidebar.

## How review works here

1. Work on a branch, never on `master`.
2. Open a **draft** pull request with a body that says what changed and why, how you checked it, and what you did not check. The pull request template sets out these sections, and the issue forms ask for the same kind of detail.
3. Give it exactly one release label: `major`, `minor`, `patch` or `no-release`. The label decides the version bump when it merges.
4. Every pull request gets a preview build. Trying it is recommended; [Releasing](releasing.md) explains how. Say in the body what to check there, as an engineer and, for screens, as a domain expert. Put any screenshots you took in the body as images ([Development](development.md#screenshots-in-pull-requests) explains how).
5. Every change must pass all unit tests. Run the tests of the packages you changed before you commit (`swift build && swift test` in `apps/mac` when you change the Mac app); CI runs the full suites.
6. Update every doc, API summary, help text in the Mac app and GIF walkthrough your change makes out of date, and list them in the body (or say none were affected). [Development](development.md) explains how to record the GIFs.
7. When every CI check on the draft has passed, mark it ready for review with `gh pr ready`. Wait for a pending check and fix a failing one. Never merge it yourself.
8. A reviewer reads the diff and asks whether it does what the pull request says, whether it is tested and whether it stays in scope. Fixes you are asked for are a normal part of the craft, not a verdict on you.

Every piece of work is reviewed before it counts here, the same as every piece a commission builds.

## Improve these docs

Every page on this site has an **Edit this page on GitHub** link at the bottom. The pages are the markdown files in the repository's `docs` folder, so a fix is one small pull request. Two rules keep the site building: links stay inside `docs` (link to the rest of the repository with its full GitHub address), and new pages are added to the sidebar in `docs/_data/nav.yml`.

## Questions

Open an issue on [GitHub](https://github.com/nickreck/Guild/issues). Welcome to the guild.
