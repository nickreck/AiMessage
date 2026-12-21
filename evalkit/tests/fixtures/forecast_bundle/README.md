# Forecast bundle: the wire format for bundle producers

This directory is a bring-your-own-trials bundle for one forecast target
(`remaining_sec`: seconds until delivery) with two predictors, and the report
evalkit makes from it. A producer of bundles (for example a program that
exports its forecasts) must be able to write these files byte for byte from
the same data; `tests/test_cli.py` checks that evalkit turns them into
`expected_report.json`.

Files: `suite.json`, `tasks.jsonl`, `trials.jsonl`, `references.jsonl`
(inputs) and `expected_report.json` (output).

## Where the data comes from

The inputs are written by Guild's own export, from a scripted history of
eight requests in November 2026: three delivered before there was enough
history to forecast them, two delivered with forecasts (h4 and w5), two still
open on Nov 12 at 12:00 (w6, already past every quantile it was given, and
w7), and one cancelled, which is left out of the bundle and only counted.
Guild's Go test `TestTheExportIsEvalkitsGoldenBundle` (in `internal/eval`)
checks that its export still writes these files byte for byte. To change them
on purpose, run it with `GUILD_UPDATE_FORECAST_BUNDLE=1`, then regenerate the
report from the new inputs:

```
cd evalkit
python3 -m evalkit eval tests/fixtures/forecast_bundle/suite.json --out /tmp/golden
cp /tmp/golden/report.json tests/fixtures/forecast_bundle/expected_report.json
```

and recompute by hand the numbers `GoldenBundleTest` asserts.

## Writing the input files

- One JSON object per line, compact (separators `,` and `:`, no spaces),
  keys sorted, exactly one `\n` after each line and nothing after the last.
  `suite.json` is a single such line too.
- Strings are ASCII and contain none of `<`, `>` and `&`, so a writer that
  escapes them (or non-ASCII) produces the same bytes.
- Whole numbers are written without a fraction (`14400`, not `14400.0`).
  Other numbers use the shortest form that reads back to the same value
  (`0.85`), and stay between 1e-4 and 1e15 so no exponent appears.
- Times are RFC 3339 in UTC with second precision and a `Z` suffix:
  `2026-11-02T09:00:00Z`.
- Optional fields that are absent are left out, never written as `null`.

## What the records hold

- Task: `id` = `<request>|<piece>|<target>` (the piece is empty for
  request-level targets), `unit` = the request, so every request gets one
  vote however many forecasts it has; `input` = `{target, work_id}` (plus
  `piece_id` for a piece); tags `target`, `type`, `grade` (the plan's grade,
  `"1"` to `"5"`), `pieces` and, once the actual is known, `size`.
- Trial: one per forecast; `id` = the forecast's id, `variant` =
  `<predictor>@<version>`, `attempt` = 1, `output` = `{point?, low?, high?,
  quantiles?: [{p, value}]}`, `at` = when it was made; tags `horizon` (the
  stage when it was made), `pair` (the event that triggered it, so the two
  predictors' forecasts for the same event are compared with each other),
  `month` and `guessed_type`.
- Reference: one per trial: `final` with the actual `value`, or `pending`
  with `lower_bound` (the actual is at least this much; it turns a quantile
  below it into a known miss). evalkit also accepts `excluded` with a
  `reason`; Guild does not write it, because it leaves such requests out.

## The expected report

`expected_report.json` is written the way evalkit writes every report:
indented by two spaces, keys sorted, floats rounded to 6 decimals, one
trailing newline. Consumers should compare reports after parsing them.
