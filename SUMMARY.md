# AiMessage summary

- **What it is:** A local mission-control layer over Claude Code and Grok. It runs each agent in its own git branch and worktree, so several tasks can run in one repo at once, and it does not replace the agents themselves.
- **What it adds:** Shared memory of decisions, lessons and preferences across sessions and agents, monthly spend and token budgets shown in the app header, and `aimessage ship` to commit, push and open a pull request with a drafted description.
- **How it runs:** The Mac app and the `aimessage` CLI are two front ends over one local daemon, one SQLite database and one memory store under `~/.aimessage`, so sessions survive closing the window or quitting the app.
