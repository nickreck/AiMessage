# Compare Claude and Grok

Sometimes the best way to choose an agent is to let both try. Compare starts the same prompt on Claude and on Grok at the same time, each in its own branch and worktree, so you can read both results side by side and ship the better one. See [Compare](../sessions.md#compare) for the reference.

## Before you start

Both agents must be installed, enabled and signed in:

```bash
brew install --cask claude-code grok-build
aimessage setup --tools claude,grok
aimessage tools            # found, signed in or out, enabled
```

## Start a comparison

From the command line, inside your repository:

```bash
aimessage new --compare "make the search results page load in under a second"
```

In the Mac app, choose **New**, then **Compare Claude and Grok…** (or press `alt+cmd+n`). The wizard asks for the repository and branch, then the model and effort twice, first for **Claude** and then for **Grok**, each from its own list, then the prompt and a name.

Guild starts two sessions with the same prompt. Their names end in ` (claude)` and ` (grok)`, and each has its own branch and worktree, so they never touch each other's files. If you name a model that belongs to the other agent, that side uses its agent's default model instead.

Compare cannot be combined with the fast lane (`--quick`).

## Read both results

```bash
aimessage ls                        # both sessions and their status
aimessage diff "search (claude)"
aimessage diff "search (grok)"
```

A session can be named by an id, an id prefix or a unique part of its name. In the app, both appear on the work page; open each and run **Show changes** from the command palette. You can keep talking to either one to push it further.

To see what each cost, use `aimessage session SESSION` or the cost shown in each chat's top strip. [Analytics](../analytics.md) compares tools and models over time.

## Keep the better one

Ship the one you prefer, and close the other:

```bash
aimessage ship "search (claude)"
aimessage close "search (grok)"
```

Closing moves the session to history and keeps its branch and worktree, in case you want something from it later. Clean them up with `aimessage worktrees prune` when you are done. See [Shipping](../shipping.md) for the ship options.

## When to compare

Compare is useful when you are deciding which agent to trust with a kind of work, or when a problem is hard enough that a second attempt is cheap insurance. For work that needs planning and review, start a [commission](../tutorials/first-job.md) instead: commissions run on Claude models, routed piece by piece.
