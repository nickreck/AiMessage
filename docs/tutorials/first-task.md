# Your first errand

A **errand** is the quick way to work: one agent, straight away, in its own branch and worktree. Use it for a small fix or a question where a plan would be more work than the change. In this tutorial you start an errand, talk to the agent, look at what it changed and ship it as a pull request.

You need Guild installed and set up (see [Getting started](../getting-started.md)), a git repository with a GitHub remote, and `gh` signed in (`gh auth login`). The app is called Guild; its command is still `aimessage`.

## 1. Start the errand

From the command line, inside your repository:

```bash
cd ~/work/api
aimessage new "add rate limiting to the upload route"
```

Guild creates a branch named `agent/<words-from-the-prompt>` and a worktree for it under `~/.aimessage/worktrees`, starts the agent there and attaches your terminal. Your own checkout is not touched, so you can keep working while the agent does.

In the Mac app, choose **New**, then **New errand…** (or press `cmd+n`). A short wizard asks one question at a time: the repository, the branch to start from, the model and its effort, whether to open it now or run it in the background, and a name. See [The new-session wizard](../sessions.md#the-new-session-wizard-mac-app).

## 2. Talk to the agent

In the app an errand opens as a conversation: your messages on the right, the agent's replies on the left, and tool calls as small rows you can expand. When a tool call needs your approval you get an Allow or Deny card. Press `shift+cmd+e` to flip to the agent's own terminal and back; it is the same conversation.

In the terminal you are attached to the agent directly. Press `ctrl+\` to detach. The errand keeps running under the daemon, and you can come back to it:

```bash
aimessage ls             # all open sessions and their status
aimessage attach rate    # an id, an id prefix or part of the name
```

Closing the window or losing an SSH connection does not stop it either. Open sessions come back the next time Guild starts.

## 3. Look at the changes

When the agent says it is done, read the diff:

```bash
aimessage diff rate
```

In the app, run **Show changes** from the command palette (`cmd+k`) or the Errand menu. If something is off, tell the agent in the same conversation and look again.

## 4. Ship it

```bash
aimessage ship rate
```

The agent drafts a pull request title and description from the diff. You see them and confirm, then Guild commits everything in the worktree, pushes the branch and opens the pull request against the branch the errand started from. The pull request's address is printed and saved on the errand.

In the app press `shift+cmd+g` to open the Ship sheet: switches for Commit, Push and Open PR, a title, a body and a **Draft with AI** button. Once the pull request exists, a Merge button appears too. Every key is listed in the [keyboard cheat sheet](../keyboard.md).

Useful variations, all described in [Shipping](../shipping.md):

| Command | What it does |
| --- | --- |
| `aimessage ship rate --yes` | Use the AI draft without asking (for scripts) |
| `aimessage ship rate -m "Rate-limit uploads"` | Your own title, no draft |
| `aimessage ship rate --base develop` | Open the pull request against another branch |
| `aimessage ship rate --merge` | Merge it straight after opening (squash by default) |

## 5. Finish

Review the pull request on GitHub as you would any other and merge it. An errand counts as done once its pull request merges or closes: it moves under **Earlier** on the work page. To stop an errand without shipping it, use `aimessage close rate`. Closing does not delete the worktree or the branch; `aimessage worktrees ls` and `aimessage worktrees prune` clean those up.

## The fast lane

For "here is a problem, go solve it", there is an even quicker way. In the app, turn on **Fast lane** in the New request sheet, describe the problem, attach screenshots or logs, pick the project and send it. From a terminal:

```bash
aimessage new --quick --attach error.png "the upload page shows a blank screen after login"
```

A quick errand runs in the background on the cheapest Claude model available. It investigates, makes the smallest change that works, runs the relevant tests and reports what it did. It may ask you at most two questions. See [Quick mode](../sessions.md#quick-mode).

## When to use a commission instead

An errand trusts one agent to plan, build and check its own work. When the change spans several parts of the code, when you want a plan and a cost estimate before anything is built, or when you want every piece reviewed independently, start a [commission](first-job.md).
