# Models and budget

## Models

```bash
agentctl models [--refresh] [FILTER]   # tool, model id, "default" marker
agentctl model ID                      # set the default model
agentctl status                        # current model and repo
```

The list comes from the installed agents. Claude models are the aliases printed by `claude --help` for `--model` (falling back to `opus`, `sonnet`, `haiku`). Grok models come from `grok models`. `--refresh` re-reads them. `FILTER` words must all appear in the id or tool name.

**Choosing the agent.** There is no default agent setting: the model decides. Each model is looked up in the lists the installed agents report (Claude's, `grok models`, and `cursor-agent models` when Cursor Agent is installed), so any model those CLIs offer works, including ones added later. Grok models listed only by Cursor Agent run through `cursor-agent`; a model both list runs through `grok`. If no installed agent lists a name, `claude`, `opus`, `sonnet`, `haiku` and `fable` names go to Claude, names containing `grok` go to Grok, and anything else goes to the first enabled agent. A session with no model uses that agent's own default. If the default model belongs to a different agent than the one you picked for a session, that session uses its own agent's default.

**Defaults.** `model` in [Settings](settings.md) are used when a session or one shot names none. `new --default` saves what you chose. In `agentctl shell`, `/model NAME` changes the model for that shell only; `/model --default NAME` changes the global default.

## Monthly budgets

Two kinds of limit, both per calendar month, per tool (`claude`, `grok`) and for the combined total (`all`):

```bash
agentctl config set monthly_budget '{"claude":50,"grok":20}'      # dollars
agentctl config set monthly_token_budget '{"all":8000000}'        # tokens
agentctl config set monthly_budget.claude 75                      # one entry
agentctl config set monthly_budget.claude ""                      # remove it
```

A limit of 0 or no entry means no limit. The Mac app's Settings, Budgets pane edits the same values.

```bash
agentctl usage [--json]
```

prints, for each tool and the total, spend, budget, tokens, token budget and a flag: `near limit` at 80 percent of either limit, `over` at 100 percent. The worst of the spend and token ratios decides. Tokens count input, output and cached tokens together.

When you start a session while any limit is at 80 percent or more, the start is refused with a warning until you confirm (`Start anyway?` on the command line, a "Start anyway" button in the app).

## Where the numbers come from

- **Claude**: the daemon reads the transcript of each session it runs, about every five seconds, and counts the token usage of each message once.
- **Grok**: the daemon runs `grok usage` for each session about once a minute and when the session ends, and keeps the latest cumulative snapshot.

Only sessions started by agentctl are counted. One shots in your terminal are not.

## Cost is never zero by guesswork

A cost is stored only when one is known:

- Grok may report a cost itself.
- Otherwise a rate in `~/.agentctl/pricing.json` prices the tokens, and that cost is labeled estimated.
- With neither, spend is shown as `unavailable`. It is never shown as `$0.00`, and an unpriced tool adds nothing to dollar totals. Token counts are still exact, so token budgets always work.

Claude does not report a cost, so Claude spend stays unavailable until you add rates:

```json
{
  "version": "2026-12",
  "models": [
    {"tool": "claude", "model": "*", "input_per_million": 3.0, "output_per_million": 15.0, "cached_input_per_million": 0.3},
    {"tool": "grok", "model": "grok-4", "input_per_million": 3.0, "output_per_million": 15.0, "cached_input_per_million": 0.75}
  ]
}
```

`model` is an exact model id or `*` for any model of that tool; the first matching row wins. Rates are dollars per million tokens, and the example numbers are placeholders: use your own. The file is read each time, no restart needed. Rates apply to usage read after you add them; the version string is stored with each estimate.

See also [Analytics](analytics.md), which shows spend per tool, and [Settings](settings.md).
