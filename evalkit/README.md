# evalkit

evalkit is a small engine for evaluating agents and forecasts. It is written in
Python with the standard library only (Python 3.9 or later) and has no
dependencies at run time or for its tests.

It grades what was produced and writes a report you can rebuild at any time
from the stored scores. The same inputs always give the same report, byte for
byte. Numbers are always scored by code. A model judge is a separate kind of
grader, meant for the quality of text.

## Concepts

The vocabulary follows Anthropic's "Demystifying evals for AI agents".

- A **suite** (`suite.json`) names the tasks, the graders, the pass rule and
  what the report should show.
- A **task** is one thing to attempt, such as a question, a job or a request
  whose cost is forecast. Its **unit** is what gets one vote in the report,
  and defaults to the task itself. Several tasks can share a unit, and a unit
  can have many trials: a unit with 200 trials counts as much as one with 2.
- A **trial** is one attempt at a task by one **variant** (the thing under
  test, such as `memory_on` or `delivery.remaining@2`). It has an `output`
  (what was produced), possibly an `outcome` (the final state of the
  environment, when that differs from what the agent said), a `transcript`,
  `metrics` (tokens, cost, turns, duration), `tags` and, when the attempt
  broke, an `error`.
- A **reference** is the known answer. It can sit on the task (static), or
  arrive later in a references file, keyed by task or by trial. That is how
  forecasts get their actuals. Its status is `final`, `pending` (not known
  yet, optionally with a `lower_bound`) or `excluded` (with a `reason`).
- A **grader** turns a trial into **scores**. Graders are code-based
  (deterministic), model-based (a judge) or human (imported labels).
- The **report** aggregates the scores per variant, per segment (a tag), and
  as paired comparisons between variants.

Results vary between runs, so a suite can run several trials per task and
report pass@k ("at least one of k succeeds") and pass^k ("all k succeed").

## Quick start: bring your own trials

```sh
cd evalkit
PYTHONPATH=src python3 -m evalkit validate tests/fixtures/forecast_bundle/suite.json
PYTHONPATH=src python3 -m evalkit eval tests/fixtures/forecast_bundle/suite.json --out /tmp/run
PYTHONPATH=src python3 -m evalkit report /tmp/run --json
```

After `pip install .` the same commands are available as `evalkit ...`.

## Contracts

The records are JSON, and their JSON Schemas are in
[`src/evalkit/schemas/`](src/evalkit/schemas) (`schema_version: 1`). New
fields may be added to a contract later, but existing ones are never removed
or changed, so readers accept fields they do not know. The suite file is the
exception: it is strict, so a typo in a key is reported instead of ignored.

| Record | Fields |
| --- | --- |
| Task | `id`, `unit?`, `input`, `reference?`, `tags{}` |
| Trial | `id`, `task_id`, `variant`, `attempt` (from 1), `output`, `outcome?`, `transcript?`, `metrics{}`, `at?`, `tags{}`, `error?` |
| Reference | `task_id` or `trial_id`, `status`, `value?`, `lower_bound?`, `reason?` |
| Score | `trial_id`, `grader`, `kind` (`code`, `model`, `human`), `name`, `value?`, `passed?`, `label?`, `detail{}`, `judge?` |
| Label | `trial_id`, `name`, `grader?`, `value?`, `passed?`, `label?`, `detail{}` (imported as a human score) |
| Report | see "The report" below |

A trial needs either an `output` or an `error`. A trial-level reference wins
over a task-level one, and a task-level one wins over the task's static
`reference`. A score with a non-null `passed` takes part in pass decisions,
and its `value` is then a quality between 0 and 1. A score without a verdict
carries a raw quantity, such as an error in seconds.

Validation errors name the file, the line (for JSONL) and the field, for
example `trials.jsonl:3: attempt: expected integer`.

### suite.json

```json
{
  "name": "remaining_sec",
  "tasks": "tasks.jsonl",
  "trials": "trials.jsonl",
  "references": "references.jsonl",
  "graders": [{"type": "forecast"}],
  "pass": {"mode": "none"},
  "report": {
    "min_units": 10,
    "pct_floor": 60,
    "segments": ["horizon", "type"],
    "where": {"horizon": ["at_plan"]},
    "k": [1, 3],
    "pair_by": "pair",
    "compare": [["delivery.expected_finish@1", "delivery.remaining@2"]],
    "compare_metrics": [{"name": "abs_error", "source": "score", "better": "lower"}]
  }
}
```

- File paths are relative to the suite file.
- `pass.mode`: `all` means every score that carries a verdict must pass.
  `weighted` means the weighted mean of those scores' values must reach
  `threshold`; `weights` are keyed by grader name and default to 1. `none`
  means no pass metrics. The default is `all`.
- `report.segments`: tags to break the results down by. A trial's tag wins
  over its task's tag. Trials without the tag fall in a `null` row.
- `report.where`: only trials whose tags match count, in the overall numbers,
  the segments and the comparisons. When several tags are listed, a trial
  must match all of them, and a trial without the tag is left out. A segment
  keyed by a filtered tag still shows every value. The report notes the
  filter and how many trials it left out.
- `report.compare`: pairs of variants `[a, b]`. `compare_metrics` items name
  a `score`, a trial `metric` or `pass` (1 when the trial passed), and say
  whether `lower` or `higher` is better. Trials are paired on task plus the
  `pair_by` tag (default: the attempt number).
- `report.min_units` (default 10): below it a group is `low_sample`, and
  calibration and coverage are shown as null.
- `report.pct_floor` (default 0): percentage errors use only actuals at or
  above this value, so tiny actuals do not blow them up.
- `variants` and `trials_per_task` are for suites where evalkit runs the
  agent itself.

## Graders

Each grader is listed in `graders` by `type`, with an optional `name` that
defaults to the type. Names must be unique. A single-score grader names its
score after itself.

Code-based graders:

| Type | Checks | Options |
| --- | --- | --- |
| `exact` | an output field equals the reference | `field`, `reference_field` (dotted paths), `strip` (default true), `collapse_whitespace`, `ignore_case` |
| `regex` | a pattern is found in an output field | `pattern`, `field`, `ignore_case` |
| `contains` | expected strings appear in an output field; partial credit is the share found | `values` (else taken from the reference), `field`, normalisation as `exact` |
| `numeric` | an output number matches the reference | `field`, `reference_field`, `abs_tol`, `rel_tol` (it matches when the difference is at most max(abs_tol, rel_tol × the reference)) |
| `numeric_claims` | each named reference number (an object of name to number) is stated in a text output | `field`, `reference_field`, `abs_tol`, `rel_tol`, `pass_share` (default 1) |
| `metric_threshold` | a trial metric is within bounds | `metric`, `max`, `min` (inclusive) |
| `outcome_equals` | the trial's `outcome` equals the reference (a state check, not what the agent said) | `field`, `reference_field` |
| `forecast` | a numeric forecast against the actual | none |

`numeric_claims` reads numbers the way people write them, with thousands
separators (`1,234`), signs, currency (`$`, `€`, `£`), percentages (`12.5%`
reads as 12.5) and magnitudes (`1.2k`, `3M`, `4 million`). Its detail lists
the reference values it found, the ones missing, and the numbers in the text
that match no reference value.

`forecast` reads an output `{point?, low?, high?, quantiles?: [{p, value}]}`.
Each `p` must be a whole percent. With a final reference it scores:

- `error` (predicted minus actual), `abs_error`, and `ratio` (predicted ÷
  actual, only when both are above zero). The prediction is `point`, or the
  0.5 quantile when there is no point.
- `interval_hit`: 1 when low ≤ actual ≤ high.
- `q<P>_hit` (1 when the actual ≤ the quantile's value) and `q<P>_pinball`
  (the quantile loss) for each quantile.

With a pending reference that has a `lower_bound`, a quantile already below
the bound is a known miss (`q<P>_hit` = 0). Anything else about that
forecast stays unscored until the actual is known. A suite can have only one
`forecast` grader.

No grader scores a trial that has an `error` or an `excluded` reference.
Graders do not score `pending` references, except the `forecast` grader's
known misses.

Human labels are added with `evalkit labels import RUN LABELS.jsonl`. They
become scores of kind `human`. They never decide pass or fail; they are
there to calibrate model judges. Importing the same label again replaces the
earlier one, and labels survive `evalkit grade`.

New graders subclass `evalkit.graders.base.Grader` and are registered with
`evalkit.graders.register`.

## The report

`report.json` has the shape
`{schema_version, suite, run_id, variants[{variant, n_filtered_out, overall, by{segment: [{key, ...}]}}], comparisons[], notes[]}`.
Each group (a variant's `overall`, or one segment row) has:

- counts: `n_units`, `n_tasks` (both count only trials that are not
  excluded), `n_trials`, `n_errors`, `n_pending`, `n_excluded`, `n_unknown`
  (judge answers of "unknown") and `low_sample`.
- `scores` and `metrics`: for each numeric score and trial metric, `mean`
  (the mean of unit means), `median` and `p85` (quantiles over trials, each
  unit's weight of 1 split across its trials), and `sum`, `n` and `n_units`
  (raw totals).
- `pass` (unless `pass.mode` is `none`): `pass_rate` with a Wilson 95%
  interval over units, and `pass_at_k` and `pass_pow_k` for each k in
  `report.k`. A task enters these only when it has at least k judged trials,
  taken in attempt order. A trial with an error counts as failed. A trial
  with no verdict (pending, or only "unknown" answers) is left out.
- `forecast` (when there is a forecast grader): `bias`, `mae`, `rmse`,
  `mape_pct` and `mdape_pct` (actuals ≥ `pct_floor`), `typical_ratio`,
  `coverage_pct` and `mean_width`, and for each quantile `observed_pct` with
  its Wilson interval, `pinball`, `n_units` and `n_indeterminate`.
- `rubric` (when there is a model grader): for each dimension, the mean
  score and the counts of pass, fail and unknown.

Comparisons give `n_units`, `n_pairs`, `mean_a`, `mean_b`,
`mean_diff` (b − a), `wins_b`, `losses_b`, `ties` and `sign_p` (an exact
two-sided sign test over units). A unit's pairs are averaged before units
are compared.

Floats are rounded to 6 decimals and keys are sorted. Nothing reads the
clock or a random source, so a report rebuilt from the same run directory is
identical. A value that cannot be computed is `null`, never NaN.

### How to read it

- **Bias** says whether forecasts are optimistic or pessimistic. A positive
  bias means the predictions were too high.
- **MAE** is the typical miss in the target's own unit. **RMSE** weighs
  large misses more heavily.
- **typical_ratio** (the geometric mean of predicted ÷ actual) is the
  headline for multiplicative quantities such as cost. A value of 1.4 means
  forecasts were typically 1.4 times the actual (too high); 0.7 means the
  actual typically came in at about 1.4 times the forecast.
- **Means and medians weigh units differently.** `mean` and `mape_pct` are
  means of unit means. `median`, `p85` and `mdape_pct` are quantiles over
  trials, with each unit's weight of 1 split across its trials. So the
  median is not the median of unit means: for a unit with several trials
  it can land on one of that unit's trial values rather than on its mean,
  and the two kinds of number can disagree.
- **Percentage errors** ignore actuals below `pct_floor`, because a forecast
  of 5 minutes against an actual of 1 second is not a 30,000% miss in any
  useful sense.
- **Calibration** asks whether a "P85" holds 85 times in 100. Compare
  `observed_pct` with the quantile, and read the Wilson interval: with few
  units it is wide. **Pinball** loss compares quantile predictors, and lower
  is better.
- **Pending** forecasts are not scored as if finished. A forecast is counted
  as a known miss only when the actual has already passed its quantile.
  Excluded trials are only counted.
- **pass@k** suits "one success is enough". **pass^k** suits "it must work
  every time".
- Segment tables and differences between unpaired groups show
  **correlation, not cause**. A comparison is evidence only when it is paired
  and not `low_sample`. Even then, the sign test only says how surprising
  the split would be if the variants were equally good.
- A pass rate of 0% over many trials usually means a broken task or grader.
  Read the transcripts before drawing conclusions.

## Command line

| Command | Does |
| --- | --- |
| `evalkit validate SUITE` | checks the suite and its files against the schemas |
| `evalkit eval SUITE --out DIR` | grades brought-in trials, writes the run directory and prints the report |
| `evalkit grade DIR` | re-grades a run directory (keeping human labels) and rebuilds the report |
| `evalkit report DIR [--json\|--text]` | rebuilds the report from stored scores without grading |
| `evalkit labels import DIR FILE` | adds human labels |
| `evalkit runs index DIR` | rebuilds `DIR/runs.db`, an SQLite index of the run directories in DIR |
| `evalkit runs list DIR [--suite NAME] [--json]` | lists the indexed runs, oldest first |

`python3 -m evalkit ...` works the same way. Exit codes are 0 for success, 2
for a usage or validation error, and 1 for anything else.

## Run directories

A run directory holds `tasks.jsonl`, `trials.jsonl`, `references.jsonl`,
`scores.jsonl`, `report.json`, `run.json` and `artifacts/`. `run.json` holds
the suite configuration and the run id. The run id is the first 16 hex
characters of a SHA-256 over the configuration (without its file paths) and
the digests of the input records, so the same inputs, in any order, give the
same run. `artifacts/` is a content-addressed store
(`evalkit.store.ArtifactStore`) for transcripts and raw judge replies; a blob
is never rewritten. The files are the truth, and `runs.db` can always be
rebuilt from them.

## Development

```sh
cd evalkit
python3 -m unittest discover -s tests -t .
```

`tests/__init__.py` puts `src` on the import path, so this is equivalent to
`PYTHONPATH=src python3 -m unittest discover -s tests -t .`.

Tests use only `unittest` and temporary directories. They make no network
calls and never call a model.
