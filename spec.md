# Multi-Agent Terminal Harness
## Product & Engineering Specification

**Objective:** Build a local-first, terminal-native development environment that acts as an orchestration layer over multiple AI coding agents.

**Initial agent providers:**
- Claude Code
- Grok Build CLI

**Initial platform:** macOS

---

# 1. Product Vision

Build a terminal user interface (TUI) that provides a unified environment for managing AI coding agents, Git repositories, Git worktrees, GitHub pull requests, and developer tools.

The application should allow me to:

- Create and manage multiple AI coding sessions.
- Associate sessions with Git repositories.
- Run every session in an isolated Git worktree.
- Select an AI agent and model.
- Name and persist sessions.
- Run multiple agents concurrently.
- Leave sessions running and reconnect later.
- Respond when agents require user input.
- Track token consumption and financial spending.
- View current-session spending.
- View aggregate monthly spending.
- Interact with GitHub.
- Create and associate pull requests with sessions.
- Launch Lazygit inside a session.
- Launch Neovim inside a session.
- Eventually support additional agents and developer tools.

The harness should own session management, orchestration, process supervision, persistence, and integrations.

The underlying agent CLIs should remain responsible for their own agent functionality.

# 2. Main Dashboard

The dashboard is the application's home screen.

Display the following information for each session:

- Session name
- Repository
- Branch
- Agent provider
- Model
- Session status
- Current task or last activity
- Associated pull request
- Session spending

Available actions:

- Create session
- Open session
- Stop session
- Archive session
- Delete session safely
- View session costs
- Open associated pull request
- Navigate to session worktree

The dashboard should also display aggregate spending for the current calendar month.

## Session statuses

Support at least:

- Initializing
- Running
- Waiting for input
- Approval required
- Idle
- Completed
- Failed
- Stopped

Do not assume an agent is waiting for input simply because it has stopped producing output. Use provider signals where available.

# 3. Session Creation

The session creation workflow should:

1. Select a repository.
2. Select a starting branch.
3. Select an agent provider.
4. Dynamically discover available models.
5. Select a model.
6. Name the session.
7. Optionally associate an existing GitHub pull request.
8. Create or attach the appropriate Git worktree.
9. Initialize the agent.
10. Open the session workspace.

Model availability must be discovered dynamically through the underlying agent tooling rather than hardcoded.

If a provider does not expose model discovery, provide a documented manual fallback.

# 4. Git and Worktree Management

Every session must have an isolated Git working directory.

Requirements:

- Create dedicated worktrees.
- Support dedicated branches.
- Support selecting existing branches.
- Support selecting a base branch.
- Detect branch conflicts.
- Track worktree ownership.
- Preserve uncommitted changes.
- Support safe cleanup.
- Prevent two sessions from accidentally sharing a working directory.

## Scenario A: Starting from main

If I select a repository and start from its main branch:

- Create a new Git worktree.
- Create a dedicated feature branch.
- Associate the worktree with the session.
- Start the agent in that worktree.

Example:

Repository: promptctl  
Starting branch: main  
Session: implement-memory  
New branch: agent/implement-memory

## Scenario B: Starting from an existing feature branch

If I select an existing feature branch:

- Create a worktree for that branch.
- Detect whether an open GitHub pull request exists.
- Allow me to associate that PR with the session.
- Ensure agent changes are reflected on that branch.
- Do not create another branch when I explicitly selected an existing branch.

Respect Git's restriction against checking out the same branch in multiple worktrees.

If a branch is already checked out elsewhere, explain the conflict and offer alternatives.

# 5. AI Usage and Cost Tracking

This is a core feature.

I want to understand how much money I am spending while using AI agents.

Track spending at three levels:

1. Individual session.
2. Individual provider and model.
3. Aggregate monthly spending.

## Session spending

Display:

- Total session cost.
- Input tokens.
- Output tokens.
- Cached input tokens.
- Other billable token categories where applicable.
- Provider.
- Model.
- Usage history.

Update costs as the agent works. Near-real-time updates are preferred.

Example:

Session: implement-memory  
Provider: Claude Code  
Model: Selected model  

Input tokens: 125,000  
Output tokens: 32,000  
Session cost: $2.45

These numbers are illustrative only.

## Monthly spending

The dashboard should display:

- Total spending for the current calendar month.
- Total input tokens.
- Total output tokens.
- Spending by provider.
- Spending by model.
- Spending by session.
- Historical daily or weekly spending.

Allow me to drill down from monthly spending into individual sessions.

## Usage collection architecture

Implement a provider-independent usage tracking system with provider-specific adapters.

Investigate actual usage reporting capabilities for Claude Code and Grok Build.

Prefer authoritative provider-reported usage and billing information.

If usage must be estimated:

- Clearly label estimates.
- Keep model pricing configurable.
- Version pricing information.
- Preserve historical pricing assumptions.
- Never present estimated costs as confirmed billing amounts.
- Avoid double-counting usage.
- Represent unavailable usage as unavailable rather than zero.

Suggested usage record:

- ID
- Session ID
- Provider ID
- Model ID
- Input tokens
- Output tokens
- Cached input tokens
- Other billable token categories
- Cost
- Currency
- Timestamp
- Usage source
- Estimated or actual classification
- Pricing version

Consider configurable monthly budgets and spending alerts as future enhancements.

# 6. GitHub Integration

Use GitHub CLI (`gh`) as the primary integration mechanism.

Do not unnecessarily recreate functionality that GitHub CLI already provides.

The application should detect and validate GitHub CLI installation and authentication.

Required functionality:

- View repository information.
- View branches.
- Discover associated pull requests.
- Create pull requests.
- Open pull requests in a browser.
- View pull request status.
- Associate pull requests with sessions.
- Display PR information inside sessions.
- Refresh PR status.
- Detect merged and closed pull requests.

## Session and PR association

Associate pull requests with sessions rather than repositories.

A repository may have multiple concurrent sessions and multiple pull requests.

Persist:

- PR number
- PR URL
- Repository
- Head branch
- Base branch
- Session ID
- PR state
- Last synchronized timestamp

The association must survive application restarts.

## Creating a pull request

From within a session, I should be able to initiate PR creation.

The application should:

1. Identify the session's repository and branch.
2. Inspect Git status.
3. Allow me to inspect staged and unstaged changes.
4. Push the branch when authorized.
5. Invoke GitHub CLI to create the PR.
6. Associate the resulting PR with the session.
7. Display the PR URL and status.

Do not automatically commit or push changes without user approval.

# 7. Lazygit Integration

Provide direct support for launching the installed Lazygit executable.

Lazygit must open in the active session's worktree, not the original repository.

Required functionality:

- View Git status.
- Inspect modified files.
- View diffs.
- Stage changes.
- Unstage changes.
- Commit changes.
- Manage branches.
- Push and pull.
- Inspect commit history.

## Terminal handoff

Since Lazygit is itself a TUI:

1. Temporarily suspend the harness interface.
2. Launch Lazygit in the session's worktree.
3. Preserve the independently running agent process.
4. Restore the harness interface when Lazygit exits.
5. Refresh Git and session state.

Do not rebuild Lazygit's functionality.

# 8. Neovim Integration

Provide direct support for launching the installed Neovim executable.

Neovim must open in the active session's worktree.

Support:

- Opening the repository root.
- Opening a specific file.
- Opening files reported by the agent.
- Returning to the harness when Neovim exits.
- Preserving the agent process while the editor is open.

Examples:

```bash
nvim
nvim src/main.go