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
- `variants` (`{name, command[], env{}, timeout_sec}`) and `trials_per_task`
  (default 1) are for suites where evalkit runs the agent itself with
  `evalkit run`; see "Running agents". A suite names either `variants` or a
  `trials` file.
- In a `command`, an `env` value or a judge command, `{suite_dir}` stands for
  the folder holding `suite.json`, so a suite can find its stub scripts
  wherever it is copied. `run.json` records that folder so `evalkit grade`
  can expand it again.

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

Model-based grader (for the quality of text, never for numbers):

| Type | Asks a judge | Options |
| --- | --- | --- |
| `rubric` | one question per dimension about each trial's output | `judge` (`{command[], model?, timeout_sec?}`), `dimensions` (`[{name, question, scale?}]`), `samples` (default 1) |

See "Model judges".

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
| `evalkit eval SUITE --out DIR [--json\|--text]` | grades brought-in trials, writes the run directory and prints the report |
| `evalkit run SUITE --out DIR [--jobs N] [--json\|--text]` | runs the suite's agents (one fresh directory per trial), grades the trials and prints the report |
| `evalkit grade DIR [--json\|--text]` | re-grades a run directory (keeping human labels) and rebuilds the report |
| `evalkit report DIR [--json\|--text]` | rebuilds the report from stored scores without grading |
| `evalkit labels import DIR FILE` | adds human labels |
| `evalkit judge-agreement DIR [--json]` | compares a model judge's labels with the human labels |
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

## Running agents

`evalkit run suite.json --out DIR` runs every task with every variant,
`trials_per_task` times. For each attempt the runner

1. makes a new, empty temporary directory (nothing is shared between trials,
   and it is removed afterwards),
2. runs the variant's `command` in it, with the task as JSON on standard
   input, and the environment variables `EVALKIT_TASK_ID`,
   `EVALKIT_VARIANT`, `EVALKIT_ATTEMPT` and `EVALKIT_WORKDIR` (plus the
   variant's `env`), and
3. reads one JSON object from standard output:
   `{"output": ..., "outcome"?: ..., "metrics"?: {...}, "transcript"?: "..."}`.

The agent receives `{id, input, tags}`. It never sees the task's `reference`
or `unit`. `output` is what the agent produced; `outcome` is the final state
of the environment when that differs from what it said (a database, a file);
`metrics` are numbers such as `input_tokens`, `output_tokens`, `cost_usd`,
`duration_sec` and `turns`; `transcript` is the text of the run, or the path
of a file in the working directory, and is stored in `artifacts/` (a trial's
`transcript` names the stored file).

A non-zero exit, a timeout (`timeout_sec`, default 300; the whole process
group is killed), a command that cannot start, output that is not JSON, or
a result that breaks the trial contract gives a trial with `error` set. It is
graded as failed and counted separately as an error. The runner never retries
silently. Trials run one at a time; `--jobs N` runs N at once. The run
directory lists the trials in the same order either way.

Grade what the agent produced, not the path it took: prefer checking the
`output` or the `outcome` over checking which steps were taken.

## Model judges

The `rubric` grader asks a judge command about quality that code cannot
check: whether an analysis is grounded, whether an answer is helpful. For
each dimension of each trial it builds one prompt (the task input, the
output, the reference when there is a final one, your question and the scale,
and the answer format), runs the command with the prompt on standard input,
and expects one JSON object:

```json
{"score": 0.8, "label": "pass", "reason": "Every claim is in the table."}
```

`score` is a number from 0 to 1 or null, `label` is `pass`, `fail` or
`unknown`, and `reason` is a sentence. Each dimension is a separate call, so
one judgement cannot colour another. The reply may have text or a code fence
around the object.

- `unknown` is a proper answer: use it when the material does not let the
  judge decide. A judge that cannot start, exits with an error, times out or
  replies with something unreadable also gives `unknown`, with the error in
  the score's `detail`. `unknown` never counts as pass or fail. It is counted
  in `n_unknown` and in the report's notes.
- `samples: 3` asks three times per dimension. The majority label wins (a tie
  is `unknown`) and the score is the mean of the answers that agree. These
  calls run one after another.
- Every score records the judge's `command`, its `model` (also passed to the
  command as `EVALKIT_JUDGE_MODEL`) and the SHA-256 of the prompt. The
  judge's raw reply is kept in `artifacts/` and named in the score's detail.
- A `pass` or `fail` takes part in the pass rule like any other graded score.
- The judge sees `{suite_dir}` expanded in its command.
- `evalkit grade DIR` asks the judge again for every trial. `evalkit report
  DIR` never does.

A judge command is any program that reads the prompt and prints that
object. To use the Claude command line in print mode, wrap it in a small
script that asks for the JSON and prints the model's reply:

```sh
#!/bin/sh
# judge.sh: reads the prompt on standard input, prints the model's reply.
exec claude -p --model "${EVALKIT_JUDGE_MODEL:-sonnet}"
```

make it executable (`chmod +x judge.sh`) and name it in the suite: `"judge": {"command": ["{suite_dir}/judge.sh"],
"model": "sonnet"}`. **A real judge calls a model and costs money** on every
trial, dimension and sample.

Numbers are never judged by a model: use `numeric`, `numeric_claims` and the
other code graders. A judge's answers are evidence about text quality, not
facts.

### Calibrating a judge

Label a sample of trials yourself and compare. Write the labels as JSONL,
one per trial and dimension:

```json
{"trial_id": "t3|memory_on|1", "name": "helpfulness", "label": "pass"}
{"trial_id": "t4|memory_on|1", "name": "helpfulness", "passed": false}
```

Then `evalkit labels import DIR labels.jsonl` and
`evalkit judge-agreement DIR`. For each dimension it prints how many trials
both a human and the judge decided, the percentage on which they agree, and
Cohen's kappa (agreement beyond what chance would give: 1 is perfect, 0 is
no better than chance, below 0 is worse). The judge's `unknown` answers are
counted separately. With few labels the numbers are rough; kappa is blank
when both always give the same answer. Changing the prompt or the judge
changes the scores, so re-run the agreement afterwards.

## Three ways to use it

**1. Forecasts whose actual arrives later.** Write each forecast as a trial
with the prediction as its `output` and no reference yet. When the actual is
known, add a reference for the trial (`final`), or leave it `pending` with a
`lower_bound` while the thing is still open. Use the `forecast` grader and
`evalkit eval`. Re-run it whenever references change: the report is rebuilt
from the same trials. See `tests/fixtures/forecast_bundle/`.

**2. An A/B test of variants.** Name two variants (a stub or a real agent
command each), run several trials per task, and list the pair in
`report.compare` with the metrics to compare and which direction is better.
`examples/memory_ab` compares an agent with and without memory on tokens,
cost, pass rate and a judged quality score. Read pass@k as "one success is
enough" and pass^k as "it must work every time".

**3. Checking an analysis against query results.** Give each task a table
from a deterministic query as its reference, let an agent write an analysis,
check the numbers it states with `numeric_claims` (partial credit for the
share found, with the missing and the unmatched numbers listed) and grade the
reasoning with a rubric. `examples/data_analysis` does this.

## Examples

`examples/memory_ab` and `examples/data_analysis` are templates. They run
with stand-ins: a stub agent that prints canned answers and a stub judge that
follows a fixed rule, so they cost nothing and call no model:

```sh
cd evalkit/examples
PYTHONPATH=../src python3 -m evalkit run memory_ab/suite.json --out /tmp/memory_ab
PYTHONPATH=../src python3 -m evalkit run data_analysis/suite.json --out /tmp/data_analysis
```

- `memory_ab`: 6 questions, the variants `memory_off` and `memory_on` (the
  same stub script with a flag), 3 trials each. With memory on the stub uses
  half the tokens and answers one more task right. Graders: `exact` on the
  answer, `metric_threshold` as a token budget, and a helpfulness `rubric`.
- `data_analysis`: 5 questions, each with a small table and the numbers a
  query would give. The stub agent's analysis of one question has a wrong
  number and another leaves one out; the stub judge answers `unknown` for an
  ambiguous question. Graders: `numeric_claims` and a rubric with the
  dimensions `grounded` and `answers_question`, under a weighted pass rule.

To use one for real, change the `command` of each variant in `suite.json` to
your agent (it reads the task JSON on standard input and prints the result
object described under "Running agents"), and change the judge `command` to a
real judge (see "Model judges"). **That calls a model and spends money.**
Start with one or two trials per task. A small suite reports `low_sample`
until it has `min_units` units; the examples lower `min_units` so the numbers
show.

## Extracting evalkit into its own repository

evalkit does not depend on the rest of this repository. To give it its own
history and repository:

```sh
# 1. In this repository: split evalkit/ and its history into a branch.
git subtree split --prefix=evalkit -b evalkit-export

# 2. Create the new, empty repository (for example with the GitHub CLI) and push.
gh repo create evalkit --public
git push git@github.com:OWNER/evalkit.git evalkit-export:main

# 3. In a clone of the new repository: delete the Go file that carries
#    evalkit inside the Guild binary, and its test.
git rm embed.go embed_test.go
git commit -m "Remove the Go embedding that only Guild uses"
git push
```

Then, in Guild, install evalkit (`pip install .` from the new repository, or
`pip install git+https://github.com/OWNER/evalkit`) and set the setting
`evalkit_command` to the command that starts it, for example `evalkit` or
`python3 -m evalkit`. After that, remove `evalkit/` (and its embedding) from
this repository.

## Development

```sh
cd evalkit
python3 -m unittest discover -s tests -t .
```

`tests/__init__.py` puts `src` on the import path, so this is equivalent to
`PYTHONPATH=src python3 -m unittest discover -s tests -t .`.

Tests use only `unittest` and temporary directories. They make no network
calls and never call a model.
