# Route pieces to models

In a commission, every piece of the plan is built by the cheapest Claude model that fits it. Plain code makes that choice, from the piece's grade and a routing table, with no model involved. This guide shows how to see the routing, try it out, and steer it: with a routing guide for the master, a choice for one piece, or a different table. The full rules are in [The factory](../factory.md#the-routing-table).

## How a piece is routed

1. The master answers a fixed set of yes or no questions (the rubric's facts) about each piece. Code grades the piece from 1 to 5.
2. The grade becomes a **tier**: one up for investigation or infrastructure work, one down for docs, one up for high risk, one up for a lot to read.
3. The tier picks a row of the routing table. The shipped table:

   | Tier | Candidates |
   | --- | --- |
   | 1 | haiku/low |
   | 2 | haiku/medium, sonnet/low |
   | 3 | sonnet/medium |
   | 4 | sonnet/high, opus/medium |
   | 5 | opus/high, fable/medium |

4. Of the candidates that are installed, not rate limited, priced and within the commission's budget, the one with the lowest estimated cost wins. If none can take it, the piece is blocked and you are asked what to do.

A piece that fails review too often is moved one tier up to a new builder; after two such moves it comes to you.

## See the routing

```bash
guild work route show          # the table, weights and default planner
guild work graph WORK          # each piece's grade, tier, builder model and estimated cost
guild work pieces WORK         # status, builder model, cost and branch of every piece
```

In the app, the **Errands** section of a request page shows who builds each piece and what it cost. **Settings, Routing** lists the builders for each level of the table.

## Try it on a made-up piece

`work route simulate` routes a hypothetical piece and explains the choice, without starting anything:

```bash
guild work route simulate --grade 3 --risk high
guild work route simulate --kind docs --grade 2 --budget 1
```

It prints the tier and how it was reached, every candidate with why it was or was not eligible, and the cost range. The simulator in **Settings, Routing** does the same.

## Guide the master with a routing guide

A routing guide is your own rubric for choosing models, in plain words: for example "docs and renames go to haiku; anything touching billing goes to opus, and billing is reviewed by opus too". Write it, or drop a markdown file, in **Settings, Rubrics, Picking builders and reviewers**; it is a file in `$GUILD_HOME/rubrics/routing`, and you can have several. The master reads them and names a preferred builder (`model`) and reviewer (`reviewer_model`) for each piece. A routing script in the same section can choose them in code instead, and its choice comes before the master's.

Code still has the last word: it honours a builder choice only when that model is installed, priced, within budget and offered in the piece's tier or one tier either side. Otherwise the piece is routed as usual and its route says why. A commission keeps the guides it was created with.

## Choose the model for one piece

```bash
guild work route WORK PIECE opus high
```

Your choice is recorded as an override and kept whenever the plan's graph is routed again, even after the master revises it. An override is not checked for availability, so pick a model you have. Escalation after failed reviews drops it.

## Change the table

The table is the `work_routing` setting: each tier, `"1"` to `"5"`, maps to an ordered list of candidates with a model, an effort and optionally the kinds of piece they apply to. Edit the builders of each level in **Settings, Routing**, or set the table as JSON:

```bash
guild config set work_routing '{"1":[{"model":"haiku","effort":"low"}],"2":[{"model":"haiku","effort":"medium"}],"3":[{"model":"sonnet","effort":"medium"}],"4":[{"model":"sonnet","effort":"high"}],"5":[{"model":"opus","effort":"high"}]}'
```

A table is saved only when every tier has candidates and every model has a known price, effort and kind are valid; otherwise every problem is listed. Set it to `null` to go back to the shipped table. Commissions already planned keep the builders they were given.

## Make some paths count as riskier

`work_sensitive_paths` maps a path pattern to a fact of the grading rubric: a piece whose scope reaches that path gets the fact set by code, which raises its grade and so its tier. Edit it in **Settings, Routing**, where each fact is picked from the rubric. See [Facts set by code](../factory.md#facts-set-by-code).
