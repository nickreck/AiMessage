# Models and budget

## Models

```bash
aimessage models [--refresh] [FILTER]   # tool, model id, "default" marker
aimessage model ID                      # set the default model
aimessage status                        # current model and repo
```

The list comes from the installed agents. Claude models are the aliases printed by `claude --help` for `--model` (falling back to `opus`, `sonnet`, `haiku`). Grok models come from `grok models`. `--refresh` re-reads them. `FILTER` words must all appear in the id or tool name.

**Choosing the agent.** There is no default agent setting: the model decides. Each model is looked up in the lists the installed agents report (Claude's, `grok models`, and `cursor-agent models` when Cursor Agent is installed), so any model those CLIs offer works, including ones added later. Grok models listed only by Cursor Agent run through `cursor-agent`; a model both list runs through `grok`. If no installed agent lists a name, `claude`, `opus`, `sonnet`, `haiku` and `fable` names go to Claude, names containing `grok` go to Grok, and anything else goes to the first enabled agent. A session with no model uses that agent's own default. If the default model belongs to a different agent than the one you picked for a session, that session uses its own agent's default.

**Defaults.** `model` in [Settings](settings.md) are used when a session or one shot names none. `new --default` saves what you chose. In `aimessage shell`, `/model NAME` changes the model for that shell only; `/model --default NAME` changes the global default.

## Monthly budgets

Two kinds of limit, both per calendar month, per tool (`claude`, `grok`, `cursor`) and for the combined total (`all`):

```bash
aimessage config set monthly_budget '{"claude":50,"grok":20}'      # dollars
aimessage config set monthly_token_budget '{"all":8000000}'        # tokens
aimessage config set monthly_budget.claude 75                      # one entry
aimessage config set monthly_budget.claude ""                      # remove it
```

A limit of 0 or no entry means no limit. The Mac app's Settings, Budgets pane follows the meter mode. In **Tokens** mode it only shows what your agents report (Claude's 5 hour and weekly percentages left, Grok's plan percentage) and has nothing to enter. In **Money** mode it shows this month's spend and optional monthly dollar budgets, since no agent reports a dollar limit. Token and window limits already in your config keep working; the pane just no longer edits them (use `aimessage config set`).

```bash
aimessage usage [--json]
```

prints, for each tool and the total, spend, budget, tokens, token budget and a flag: `near limit` at 80 percent of either limit, `over` at 100 percent. The worst of the spend and token ratios decides. Tokens count input, output and cached tokens (cache reads and cache writes) together. A spend that leaves out unpriced models is shown with a `+`, and the models are listed under the table.

When you start a session while any limit is at 80 percent or more, the start is refused with a warning until you confirm (`Start anyway?` on the command line, a "Start anyway" button in the app).

## Cost and token commands

```bash
aimessage cost [--session ID] [--json]
aimessage session ID [--json]
```

`cost` prints the last request (model, tokens by kind, cost) and the session total. Without `--session` it uses the session that last had usage. `session` prints one session's tool, model, start time, number of usage events, tokens by kind (input, output, cache read, cache write 5 minute, cache write 1 hour) and cost. `ID` can be a prefix or a name. Both name any model that has no price. `--json` prints the same fields as JSON; a request with no price has no `cost_micros` field at all.

## Where the numbers come from

Spend is worked out on this machine from real token usage and priced from a price list built into AiMessage. Nothing is estimated from text and nothing is guessed.

- **Claude Code**: the daemon reads each session's transcript (`~/.claude/projects/.../SESSION.jsonl`) and the sub-agent transcripts beside it, about every five seconds and again when a turn ends (the `Stop` and `SessionEnd` hooks). Each content block of a message is its own transcript line repeating the message's usage, so a message counts once, by its message id. Each message is priced with that message's own model, with cache reads and the 5 minute and 1 hour cache writes at their own rates.
- **Cursor**: the hook reports each generation's own token counts (`cursor-stop` or `cursor-response`, see [Events](events.md)). One row is stored per `generation_id`, so a hook that fires twice is harmless.
- **Grok**: the daemon runs `grok usage` for each session about once a minute and when the session ends. Grok reports running totals, so each reading is turned into the increase over the previous one, stamped at that reading's time. A repeated or late reading never counts twice, a total that falls (a restarted counter) starts over and never goes negative, and the history survives a daemon restart. Grok's cost is its own reported cost, or a `grok` row in `~/.aimessage/pricing.json` (dollars per million tokens).

Only sessions started by AiMessage are counted. One shots in your terminal are not.

The price list is Anthropic's API list price for Claude and Cursor's published rates plus its Teams billing rules for Cursor (list price plus $0.25 per million tokens, except models whose cache read costs under $0.10 per million; Max mode's surcharge is not charged on Teams). The numbers are estimates at list price, not a bill: your plan, discounts, batch pricing or a provider's own accounting can differ. Prompts over 100,000 tokens use Claude Haiku 5.5's higher long-prompt rates. Cache writes are 1.25 times the input price for 5 minutes and 2 times for 1 hour.

### Limits

The reader decodes only numbers, the model, ids and timestamps. It never decodes prompt text or tool input, and it logs none. It skips a bad line and goes on, ignores lines over 4 MB, rejects token counts over 10 trillion and costs over $1,000,000, and only accepts ids made of letters, digits and `_ . : -`. It remembers at most 20,000 sessions and 5,000 snapshots per session. It reads each file from where it stopped, and reads a file that shrank again from the start.

## Cost is never zero by guesswork

A cost is stored only when one is known:

- A model with a price in the built-in list is priced from its real token counts.
- A model with no price keeps its tokens and has no cost. It is named as unpriced in `aimessage cost`, `aimessage session`, `aimessage usage` and Analytics, and the total is then a lower bound, marked `+`.
- With nothing priced, spend is shown as `unavailable`. It is never shown as `$0.00`.
- A priced cost under half a cent is shown as `<$0.01`, not `$0.00`: a short Haiku turn really does cost a fraction of a cent.
- Token counts are always exact, so token budgets work without prices.
- Cache tokens whose kind (read or write) was not recorded are counted as tokens but never priced by guesswork.

`~/.aimessage/pricing.json` now prices only Grok, for a model Grok does not report a cost for:

```json
{
  "version": "2026-12",
  "models": [
    {"tool": "grok", "model": "grok-4", "input_per_million": 3.0, "output_per_million": 15.0, "cached_input_per_million": 0.75}
  ]
}
```

`model` is an exact model id or `*` for any model of that tool; the first matching row wins. The file is read each time, no restart needed. Rows for `claude` are ignored: Claude is priced from the built-in list.

### Status line and the 5 hour and weekly limits

Claude Code's real 5 hour and weekly usage percentages are only available to its status line command (`rate_limits` in the JSON it passes, for Claude subscriptions). `aimessage statusline` forwards them to the daemon and prints a line such as `5h 58% left · week 90% left · $1.23`. The cost is the session's: `$1.23+` when models are unpriced, `cost unavailable` when none is priced, and left out outside an AiMessage session. AiMessage adds it to every session it starts (including from a preview build, which never edits your global Claude settings), unless `~/.claude/settings.json` already has a status line of your own. A status line set in a project's settings is overridden for those sessions. To use it in Claude Code outside AiMessage, set it as the `statusLine` command:

```json
{"statusLine": {"type": "command", "command": "aimessage statusline"}}
```

See also [Analytics](analytics.md), which shows spend per tool, and [Settings](settings.md).
