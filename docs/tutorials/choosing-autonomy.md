# Choosing how involved to be

Every commission has a **How involved** slider. It is how you, the master, decide how much the guild does on its own: what the master may decide alone, when it must stop and ask you, how strict the review of each piece is, and how much testing the journeymen must add. This tutorial explains what the slider changes and works through four commissions that each call for a different setting.

The full rules, including every gate at every level, are in [Structured work: Autonomy](../work.md#autonomy).

## The slider

The slider has nine positions:

| | Position | In short |
| --- | --- | --- |
| 1 | Free rein | The master decides almost everything and hands the plan off without waiting |
| 2 | Hands off | As above, but it asks before changing the scope |
| 3 | Light touch | It tells you its assumptions instead of deciding them silently |
| 4 | Plan check | You approve the plan before anything is built |
| 5 | Balanced | The default. You approve the plan, and it asks about assumptions that matter |
| 6 | Careful | It asks about every assumption |
| 7 | Close | It asks before choosing between approaches, and before revising an approved plan |
| 8 | Very close | As close, and you sign off the acceptance criteria |
| 9 | Strict | As very close, with the closest supervision of the journeymen |

Under the slider the app sums up the position in three groups: what the master **decides alone**, what it **decides and tells you**, and what it **asks first**. Read those lines as you move the slider: they are the real policy, drawn from the daemon.

Three things never change, whatever the position:

- **Risky decisions always come to you**: anything irreversible, destructive, external or costly.
- **A plan that gives journeymen a write skill** (a database or cloud account that can change things) needs your approval. See [Skills in a plan](../skills.md#skills-in-a-plan).
- **Every question can be answered with "You decide"**, which hands that one decision back to the master.

## What the positions decide

Each decision the master meets has a class, and the position sets a gate for each class: **decide** (act and only log it), **inform** (act and post a checkpoint you can read) or **ask** (wait for you).

| Decision | 1 | 2 | 3 | 4 | 5 | 6 | 7 | 8 | 9 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Approach (ways to the same outcome) | decide | decide | decide | decide | inform | inform | ask | ask | ask |
| Assumption (about what you want) | decide | decide | inform | inform | ask if important | ask | ask | ask | ask |
| Handoff (approving the plan) | inform | inform | inform | ask | ask | ask | ask | ask | ask |
| Plan revision after handoff | decide | inform | inform | inform | inform | inform | ask | ask | ask |
| Scope change | inform | ask | ask | ask | ask | ask | ask | ask | ask |
| Risky | ask | ask | ask | ask | ask | ask | ask | ask | ask |

The row to look at first is **handoff**. From position 4 up you approve the plan before any journeyman starts. At 1 to 3 the plan is handed off on its own and you read it afterwards (unless something risky is in it).

## Fine-tuning the dials

Each position is a preset of eight **dials**, each from 1 (loosest) to 5 (strictest). Open **Fine-tune** under the slider to change any of them; the policy then shows as "Custom (from Balanced)", for example.

| Dial | What it sets |
| --- | --- |
| Discovery | How much the master investigates before it plans |
| Requirements gathering | How much it asks you about what you want. At 5 you sign off the acceptance criteria |
| Master freedom | What it decides alone: approach, handoff, plan revisions and scope |
| Plan detail | How much detail the plan gives the journeymen |
| Supervision | How closely it follows the journeymen's work |
| Answering journeymen's questions | What it may answer alone when a journeyman or inspector asks it something |
| Code review | How strict the independent review of each piece is |
| Testing | How much automated testing the journeymen must add |

Every preset leaves the last three dials (answering questions, code review and testing) at 3, the shipped standard. Change them when the commission calls for it:

- **Code review** 1 reports only what breaks correctness, safety or the acceptance criteria. 4 makes the unrelated-changes and error-handling checks required. 5 adds a required code quality check and reports minor findings too.
- **Testing** 1 no longer requires new tests (the build and the existing tests must still pass). 4 requires edge-case tests. 5 also requires regression tests.

## The slider is live

You can move the slider or a dial while a commission runs, from **How involved do you want to be?** on the request page. The master is told the new policy at once, and when code review or testing changes, every journeyman at work is told the new standard. Questions already open stay open.

## Four worked examples

### A rename in code you know well: Light touch (3)

"Rename the `timeout` setting to `request_timeout` everywhere, keeping the old name as an alias." You know exactly what you want and the change is mechanical. At Light touch the master chooses the approach itself, tells you its assumptions as checkpoints, and hands the plan off without waiting. You read the plan in the request page while the journeymen work, and you review the pull request at the end.

### A feature whose details are still open: Careful (6)

"Let users export their reports as CSV." You know the outcome but not every detail: which columns, which date format, what happens with very large reports. At Careful the master asks you about every assumption before it plans, tells you which approach it chose, and waits for your approval of the plan. Expect a few questions under **Decisions** early on; they are cheaper than a rebuilt feature.

### Code that handles money: Strict (9), with review and testing at 5

"Change how refunds are rounded." Mistakes here are costly. Strict makes the master ask before every approach, assumption, plan revision and scope change, and you sign off the acceptance criteria. Open **Fine-tune** and raise **Code review** and **Testing** to 5 as well, so every piece needs a code quality check, edge-case tests and regression tests to pass review.

### A throwaway prototype: Hands off (2), testing at 1

"Try a quick spike of a websocket endpoint so we can see if it is worth doing." The point is to learn, and the branch may be thrown away. Hands off lets the master decide and hand off on its own while still asking before it changes the scope. Lowering **Testing** to 1 stops review from requiring new tests, while the build and the existing tests must still pass. From the command line you can also mark the commission as an experiment with `--shape experiment`.

## From the command line

```bash
aimessage work new "change how refunds are rounded" -r billing --autonomy 9 --dial code_review=5 --dial test_level=5
aimessage work autonomy WORK 6                    # move a running job to Careful (resets the dials)
aimessage work autonomy WORK --dial test_level=4  # fine-tune one dial
aimessage config set work_autonomy 4              # the position new jobs start at
```

The dial names are `discovery`, `requirements`, `planner_freedom`, `plan_detail`, `supervision`, `consult_rights`, `code_review` and `test_level`. In the app the default position is in **Settings, General, Requests**.

## Choosing, in short

- Start at **Balanced**. Move up when mistakes are expensive or what you want is not yet clear; move down when the change is small and you know the code.
- Raise **Code review** and **Testing** for code that must not break; lower them for experiments.
- Whatever you choose, risky decisions still come to you, and you still review the pull request.

Next: [Your first commission](first-job.md), or [Set a budget](../how-to/set-a-budget.md) to cap what a commission may spend.
