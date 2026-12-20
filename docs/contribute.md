# Join the guild

Guild is a guild of AI craftsmen, and it is built the same way it works: plan before you build, keep each piece small, have the work inspected, and test what you make. If that is how you like to work, you are welcome here, whether you fix a typo in these docs or build a feature.

The full guide is [CONTRIBUTING.md](https://github.com/nickreck/AiMessage/blob/master/CONTRIBUTING.md). This page is the short version.

## The craft

- **Plan first.** For anything bigger than an issue, open an issue and describe the problem before you write code. It is easier to agree on a plan than to rework a pull request.
- **Small pieces.** One logical change per commit, and a pull request that stays inside what it says it does.
- **Tested.** New or changed behaviour comes with tests, and every test is isolated: it builds what it needs and leaves nothing behind.
- **Plain words.** The app has one view for two audiences, engineers and domain experts. Keep wording plain, and show key hints only through the shared helpers.

## Your first piece

1. Open the [issues](https://github.com/nickreck/AiMessage/issues) and pick one that is small and clear. Docs fixes, error messages and tests are good first pieces.
2. Say in a comment that you are taking it, so two people do not build the same thing.
3. Read the page about that area in these docs, and [Development](development.md) for the layout of the repository.

## Build and test

```bash
go build ./...
go test ./internal/analytics/   # the packages you changed
gofmt -l .                      # must print nothing
```

For the Mac app, with a full Xcode:

```bash
export DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer
cd apps/mac
swift build && swift test
```

Run a development daemon with `AIMESSAGE_HOME=/tmp/ac` so it never touches your real data. Changes to these docs are checked too: `go test ./internal/docsite` fails on a broken link or a page missing from the sidebar.

## How review works here

1. Work on a branch, never on `master`.
2. Open a **draft** pull request with a body that says what changed and why, how you checked it, and what you did not check.
3. Give it exactly one release label: `major`, `minor`, `patch` or `no-release`. The label decides the version bump when it merges.
4. Every pull request gets a preview build. Try it before you ask for review; [Releasing](releasing.md) explains how.
5. A reviewer reads the diff and asks whether it does what the pull request says, whether it is tested and whether it stays in scope. Fixes you are asked for are a normal part of the craft, not a verdict on you.

Every piece of work is inspected before it counts here, the same as every piece a job builds.

## Improve these docs

Every page on this site has an **Edit this page on GitHub** link at the bottom. The pages are the markdown files in the repository's `docs` folder, so a fix is one small pull request. Two rules keep the site building: links stay inside `docs` (link to the rest of the repository with its full GitHub address), and new pages are added to the sidebar in `docs/_data/nav.yml`.

## Questions

Open an issue on [GitHub](https://github.com/nickreck/AiMessage/issues). Welcome to the guild.
