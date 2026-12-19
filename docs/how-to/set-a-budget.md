# Set a budget

Guild keeps two kinds of limit: **monthly budgets** across everything you run, and a **budget per job**. Both are checked before work starts, and a job stops and asks you before it goes over its own. For how spend is worked out, see [Models and budget](../models-and-budget.md).

## Set a monthly budget

Monthly budgets are per calendar month, per agent (`claude`, `grok`, `cursor`) or for all of them together (`all`), in dollars or in tokens:

```bash
aimessage config set monthly_budget '{"claude":50,"grok":20}'   # dollars
aimessage config set monthly_token_budget '{"all":8000000}'     # tokens
aimessage config set monthly_budget.claude 75                   # change one entry
aimessage config set monthly_budget.claude ""                   # remove it
```

A limit of 0, or no entry, means no limit.

In the Mac app, **Settings, Budgets** follows how you chose to track spend. In **Money** mode it shows this month's spend and lets you set monthly dollar budgets. In **Tokens** mode it shows the limits your agents report (Claude's 5 hour and weekly percentages, Grok's plan percentage) and has nothing to enter; use `aimessage config set` for token budgets.

## Check where you stand

```bash
aimessage usage
```

This prints spend, budget, tokens and token budget for each agent and the total, flagged `near limit` at 80 percent and `over` at 100 percent. A spend marked `+` leaves out models with no known price, so the real figure is at least that.

When any limit is at 80 percent or more, starting a session asks first: `Start anyway?` on the command line, a **Start anyway** button in the app.

## Give a job its own budget

A job's budget caps what its planner, builders and reviewers cost together.

- **When you start it:** the **Budget** field of the New job sheet, or `--cap`:

  ```bash
  aimessage work new "add CSV export" -r api --cap 10
  ```

- **While it runs:** **Change budget** on the request page's Spend card, or:

  ```bash
  aimessage work cap WORK 15      # 0 removes the job's own budget
  ```

- **For every new job:** set a default in **Settings, General, Requests**, or `aimessage config set work_cost_cap_usd 10`. `0` means no default.

## What happens near the budget

- The plan comes with an **estimated cost range** before you approve it, and builders are routed only to models whose low estimate fits what the job may still spend.
- At **80 percent** you get a "Close to your budget" notice.
- At **100 percent** the job pauses (nothing is lost) and a decision asks you. The card shows the budget and what was spent, with a **Raise the budget to $** field that suggests half again. Approve to raise it and carry on, or say no to keep the job paused.

From the terminal, approve a raise with `aimessage work approve WORK --raise-to 20`.

See also [Cost cap](../work.md#cost-cap) for the exact rules.
