# AiMessage summary

- **Runs Claude Code and Grok side by side.** Each session gets its own git branch and worktree, so several agents can work in one repo at once. `--compare` runs the same prompt on both agents so you can diff the results.
- **One local daemon, shared memory and spend tracking.** The Mac app and CLI share one daemon, database and memory store under `~/.aimessage`. Decisions, lessons and preferences carry across sessions and agents, and monthly budgets are tracked from real transcripts. Nothing leaves your machine.
- **From prompt to pull request, and it survives restarts.** `aimessage ship` commits, pushes and opens a PR with a drafted description, and sessions track their PR, CI and review comments. Sessions run under the daemon, so they keep running when you close the window or quit the app.
