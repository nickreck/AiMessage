# Shipping

Shipping turns a session's work into a commit, a pushed branch and a pull request, and can merge it. It needs `git` and an authenticated `gh` (`gh auth login`).

## From the command line

```bash
guild ship SESSION [-m TITLE] [--base BRANCH] [--yes] [--merge [merge|squash|rebase]]
```

| Form | What happens |
| --- | --- |
| `ship SESSION` | The session's agent drafts a title and description from the diff (see `pr_summary`), you see them and confirm, then Guild commits, pushes and opens the pull request |
| `ship SESSION --yes` | Same, but uses the draft without asking (`-y` also works). This is the form for scripts |
| `ship SESSION -m "Title"` | No draft and no question: commit and PR use your title, with an empty body |
| `--base BRANCH` | Open the pull request against this branch instead of the default described below |
| `--merge` | After the pull request is open, merge it. Bare `--merge` squashes; or name `merge`, `squash` or `rebase` |

The steps, in order:

1. `git add -A` and `git commit -m TITLE` in the session's worktree.
2. `git push -u origin BRANCH`.
3. `gh pr create --base BASE --title TITLE --body BODY`. BASE is the first that exists of: `--base` (or the `base` field of `POST /v1/sessions/{id}/ship`, or the Base branch field in the Mac sheet); the session's own base branch (the branch its worktree was created from); the repository's default branch, read from `origin/HEAD` and then from `gh repo view --json defaultBranchRef`; and finally `main` or `master`.
4. The pull request number and URL are saved on the session, and the URL is printed.
5. With `--merge`, `gh pr merge N --squash` (or `--merge`, `--rebase`).

The confirmation needs a terminal. Without one, `ship SESSION` without `-m` or `--yes` stops with an error that says to pass `-m TITLE` or `--yes`; it never silently does nothing. If the AI draft fails, or `pr_summary` is off, the title is the first commit subject on the branch (all subjects become a bulleted body); with no commits yet it is the first line of the diff and the body is the diff itself.

Look at the changes first with `guild diff SESSION`.

An errand across [several projects](sessions.md#errands-across-projects) has a worktree and a branch in each. Ship, ship text, merge and attaching or detaching a pull request (`POST /v1/sessions/{id}/ship`, `ship/text`, `merge` and `pr`) take `repo` to act in an extra project; without it they act in the main one. The command line ships the main project only.

## In the Mac app

Ship (`p`) opens a sheet with Commit, Push and Open PR switches, a title, a body, a Base branch field (empty uses the session's base branch, then the repository default) and a Draft with AI button. Merge appears once a pull request exists, with a method of merge, squash or rebase. The session row links to its pull request. Drafting only happens when you press the button. With `pr_summary` off the button fills the title and body from the branch's commits instead of asking the agent.

Editor and lazygit helper terminals in the session's worktree are in the Errand menu if you want to review or stage by hand.

## Issue reports

```bash
guild issue [--bug|--feature] TITLE [-m BODY | --template] [--image FILE]...
```

Files a GitHub issue with `gh issue create` in the repo named by the `issue_repo` setting (default `nickreck/Guild`).

- The label is `bug` or `enhancement`. The title is not prefixed. `issue` and `bug` default to a bug; `feedback` defaults to a feature; `--feature` or `--idea` selects a feature.
- A body is required: `-m`, typed at the prompt (finish with an empty line), or `--template` for a skeleton.
- At a terminal you are asked to confirm before it is filed.
- The body ends with an environment block: Guild version, OS, `git` and `gh` locations, and each agent's path and sign-in state, with your home folder replaced by `~`.

### Images

`--image FILE` can be repeated, up to 5 images of at most 10 MB each, PNG, JPEG, GIF or WebP (checked by content, not file name; SVG is refused). The Mac app's issue sheet can paste or choose images too.

Images are only uploaded when you pass them. Each one is copied under `~/.guild/issues/`, then uploaded under a random name as an asset of a prerelease named `feedback-attachments` in the issue repo (created on first use), and embedded in the issue as a screenshot. Do not delete that release. If the upload fails, the issue is still filed, it lists the saved local paths instead, and a warning is printed.

See also [Command line](command-line.md).
