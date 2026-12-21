# Route pieces to models

In a commission, every piece of the plan is built by the model your **routing rubrics** choose for it, and nothing else decides: there is no routing table in Settings. This guide shows how to see the routing, try it out, and steer it with routing rubrics, a choice for one piece, or sensitive paths. The full rules are in [The factory](../factory.md#choosing-the-builder).

## How a piece is routed

1. The master answers a fixed set of yes or no questions (the rubric's facts) about each piece. Code grades the piece from 1 to 5, and shows how demanding it is as a **tier** (one up for investigation or infrastructure work, one down for docs, one up for high risk, one up for a lot to read).
2. Your **routing scripts** that are switched on run once, when the plan is submitted. Each can name, per piece, a builder (`haiku`, `sonnet`, `opus` or `fable`), the thinking effort, and a reviewer. The first script by file name that names a builder wins. Guild ships one, `balanced routing`, which you can switch off or replace.
3. Without a script's choice, the builder is the one the master named, following your markdown routing rubrics.
4. The choice is final. If its tool is installed, not rate limited, priced and within the commission's budget, the piece is assigned. If not, or if nobody chose, the piece is blocked and you are asked what to do. No other model is tried.

A piece that is sent back too often, or whose builder keeps failing, is not moved to a stronger builder by code: it fails and you decide.

## See the routing

```bash
guild work route show          # the grading weights, sensitive paths and default planner
guild work graph WORK          # each piece's grade, tier, builder model and estimated cost
guild work pieces WORK         # status, builder model, cost and branch of every piece
```

In the app, the **Errands** section of a request page shows who builds each piece and what it cost.

## Try it on a made-up piece

`work route simulate` runs your routing scripts on a hypothetical piece and shows who would build and review it, without starting anything:

```bash
guild work route simulate --grade 3 --risk high
guild work route simulate --kind docs --facts needs_new_tests --scope docs/a.md --budget 1
```

It prints the tier and how it was reached, how many scripts ran and any that were left out, the reviewer, the chosen builder (or why nobody would build it) and the cost range. **Settings, Rubrics, Picking builders and reviewers, Try it** does the same with ticked facts. Switch scripts on and off there to try combinations.

## Choose with rubrics

A routing rubric is your own rule for choosing models. In plain words (a markdown file) it guides the master, for example "docs and renames go to haiku; anything touching billing goes to opus, and billing is reviewed by opus too". As a script (a Python file) it decides in code, which is what makes the choice final. Write them, or drop files, in **Settings, Rubrics, Picking builders and reviewers**; they are files in `$GUILD_HOME/rubrics/routing`, and you can have several. A commission keeps the rubrics it was created with.

A script reads the pieces on stdin (with their grade, tier, risk and true facts, and the models that can run now) and prints, per piece id:

```json
{"api": {"builder": "opus", "effort": "high", "reviewer": "sonnet", "reviewer_effort": "medium"}}
```

Every key is optional. Pick only models that can run: a builder that cannot blocks the piece. A script that fails is left out and you are told.

## Choose the model for one piece

```bash
guild work route WORK PIECE opus high
```

Your choice is recorded as an override and kept whenever the plan's graph is routed again, even after the master revises it. An override is not checked for availability, so pick a model you have. It is also how you answer a blocked or failed piece: choose a builder and the piece starts again on its branch.

## Make some paths count as riskier

`work_sensitive_paths` maps a path pattern to a fact of the grading rubric: a piece whose scope reaches that path gets the fact set by code, which raises its grade and so its tier. Edit it in **Settings, Rubrics, Estimating cost and time**, where each fact is picked from the rubric. See [Facts set by code](../factory.md#facts-set-by-code).
