# Provider notes

Checked on 3 December 2026 with the Homebrew packages installed on this Mac.

## Cursor Agent 2026.12.02

- Command: `cursor-agent`, installed by `curl https://cursor.com/install -fsS | bash` into `~/.local/bin`. That installer also adds an `agent` link, but Homebrew's `grok-build` cask installs its own `agent`, so agentctl always calls `cursor-agent`. Set `AGENTCTL_CURSOR_AGENT_BIN` to override.
- Sign-in: `cursor-agent status --format json` reports `isAuthenticated`. Setup and the model list run `cursor-agent login`.
- Model discovery: `cursor-agent models`. Lines are either `<id> - <Display Name>` or a bullet list (`* grok-4.7 (default)`). `Default model:` and a `(default)` tag both choose the preselected model. Prose lines are ignored, so a wording change in the header does not drop the list.
- Launch: `cursor-agent --workspace <worktree> --trust --model <id>`. `--trust` skips the folder-trust prompt for the worktree agentctl created.
- Usage: not reported. Spend stays unavailable.

## Claude Code 2.1.332

- Command: `claude`
- Cask: `claude-code`
- Sign-in: `claude auth status --json` reports `loggedIn`. Setup runs `claude auth login` when it is false.
- Model selection: `claude --model <alias-or-id> --name <session> --session-id <uuid>`
- Discovery: this version has no model-list command. agentctl reads the quoted aliases from the `--model` entry in `claude --help` (currently `fable`, `opus`, `sonnet`). If none are found, it falls back to `opus`, `sonnet`, and `haiku`. "Other Claude model…" takes any full model id.
- Long-running session: the interactive CLI is launched in a tmux session whose working directory is the session worktree.
- Usage: assistant records in `~/.claude/projects/<encoded-worktree>/*.jsonl` include per-message `usage`. Those token counts are stored as deltas and deduplicated by message UUID. Cost is not in that record. If `pricing.json` has a rate for the model, the cost is marked estimated and the pricing version is stored. Otherwise the cost is unavailable and the token counts are kept.
- Stream JSON from `claude --print --output-format stream-json` is also parsed. `modelUsage` token totals are treated as cumulative. `total_cost_usd` is stored separately as an estimate because Claude Code documents it as a client-side estimate, not an invoice amount.
- Status changes only from structured events such as `permission_request`. Silence is not treated as waiting for input.

## Grok Build CLI 1.0.100

- Commands: `grok` and `agent`, from the `grok-build` cask.
- Sign-in: `grok models` prints `You are not authenticated.` when logged out, and still lists models. There is no separate status command. Setup runs `grok login` (`--device-auth` is available for a machine without a browser).
- Model discovery: `grok models`. Bulleted lines such as `* grok-4.7 (default)` are the model list, and the `Default model:` line chooses the preselected model. Display names and descriptions come from `~/.grok/models_cache.json` when it exists.
- Launch: `grok --model <id> --cwd <worktree> --session-id <uuid>`.
- Usage: `grok usage <session-id>` reports persisted session totals when Grok has them. agentctl parses JSON or labeled totals and treats them as cumulative, so polling does not double-count. A parsed cost is labeled estimated. Output that does not match this shape is left unavailable rather than recorded as zero.
- `stream-json` result events with `inputTokens` and `outputTokens` are parsed as cumulative token snapshots when the usage command returns nothing.
- The desktop app is the separate `grok-build-app` cask and is not the agent process agentctl launches.

## Manual pricing

`~/.agentctl/pricing.json`:

```json
{
  "version": "2026-12-03",
  "models": [
    {
      "provider": "claude",
      "model": "opus",
      "input_per_million": 0,
      "output_per_million": 0,
      "cached_input_per_million": 0,
      "cache_write_per_million": 0,
      "currency": "USD"
    }
  ]
}
```

Replace the zeros with the rate you want to use. Historical records keep the version string from the file that priced them.
