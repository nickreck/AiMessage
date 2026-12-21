from __future__ import annotations

import json
import math
import unittest

from evalkit import graders as registry
from evalkit.aggregate import build_report
from evalkit.graders.base import Grader
from evalkit.grading import grade
from evalkit.jsonio import dumps_pretty, rounded
from evalkit.stats import wilson
from evalkit.suite import Inputs, Suite
from tests.helpers import task, trial


def report_for(config, tasks, trials, references=()):
    config = dict(config)
    config.setdefault("name", "s")
    config.setdefault("tasks", "tasks.jsonl")
    suite = Suite(config, "suite.json", None)
    inputs = Inputs(tasks, trials, list(references))
    scores = grade(suite, inputs)
    # Round-trip through the stored form, as the CLI does.
    return json.loads(dumps_pretty(build_report(suite, inputs, scores, "rid")))


def overall(report, variant="v"):
    return next(v for v in report["variants"] if v["variant"] == variant)["overall"]


EXACT = {"graders": [{"type": "exact"}]}


class PassTest(unittest.TestCase):
    def test_unit_weighting(self):
        # Unit "big" has 100 failing trials, unit "small" one passing trial.
        tasks = [task("big", reference="yes"), task("small", reference="yes")]
        trials = [trial("b%03d" % i, "big", "no", attempt=i + 1) for i in range(100)]
        trials.append(trial("s", "small", "yes"))
        p = overall(report_for(EXACT, tasks, trials))["pass"]
        self.assertEqual(p["pass_rate"], 0.5)  # unweighted would be 1/101
        self.assertEqual((p["n_units"], p["n_trials"]), (2, 101))

    def test_unit_shared_by_tasks(self):
        # Two tasks in one unit share its single vote.
        tasks = [task("t1", unit="u", reference="x"), task("t2", unit="u", reference="x"),
                 task("t3", reference="x")]
        trials = [trial("1", "t1", "x"), trial("2", "t2", "no"), trial("3", "t3", "no")]
        o = overall(report_for(EXACT, tasks, trials))
        self.assertEqual(o["pass"]["pass_rate"], 0.25)  # (0.5 + 0) / 2
        self.assertEqual((o["n_units"], o["n_tasks"]), (2, 3))

    def test_pass_rate_and_pass_at_k(self):
        tasks = [task(t, reference="y") for t in ("t1", "t2", "t3")]
        outcomes = {"t1": "ynY", "t2": "nnn", "t3": "yyy"}
        trials = [trial("%s-%d" % (t, i), t, "y" if c in "yY" else "n", attempt=i + 1)
                  for t, s in outcomes.items() for i, c in enumerate(s)]
        config = dict(EXACT, report={"k": [1, 2, 3, 4]})
        p = overall(report_for(config, tasks, trials))["pass"]
        self.assertAlmostEqual(p["pass_rate"], round(5 / 9, 6))  # (2/3 + 0 + 1) / 3
        self.assertAlmostEqual(p["pass_at_k"]["1"], round(2 / 3, 6))
        self.assertAlmostEqual(p["pass_pow_k"]["1"], round(2 / 3, 6))
        self.assertAlmostEqual(p["pass_at_k"]["2"], round(2 / 3, 6))  # t1 has a pass in its first 2
        self.assertAlmostEqual(p["pass_pow_k"]["2"], round(1 / 3, 6))  # only t3 passes both
        self.assertAlmostEqual(p["pass_at_k"]["3"], round(2 / 3, 6))
        self.assertAlmostEqual(p["pass_pow_k"]["3"], round(1 / 3, 6))
        self.assertIsNone(p["pass_at_k"]["4"])  # no task has 4 trials
        low, high = wilson(5 / 9, 3)
        self.assertAlmostEqual(p["pass_rate_low"], round(low, 6))
        self.assertAlmostEqual(p["pass_rate_high"], round(high, 6))

    def test_pass_at_k_follows_attempt_order(self):
        tasks = [task("t", reference="y")]
        trials = [trial("a", "t", "n", attempt=2), trial("b", "t", "y", attempt=1)]
        p = overall(report_for(dict(EXACT, report={"k": [1]}), tasks, trials))["pass"]
        self.assertEqual(p["pass_at_k"]["1"], 1.0)

    def test_errors_fail_and_are_counted(self):
        tasks = [task("t1", reference="y"), task("t2", reference="y")]
        trials = [trial("1", "t1", "y"), {"id": "2", "task_id": "t2", "variant": "v", "attempt": 1,
                                          "error": "timed out after 5s"}]
        report = report_for(EXACT, tasks, trials)
        o = overall(report)
        self.assertEqual(o["pass"]["pass_rate"], 0.5)
        self.assertEqual(o["n_errors"], 1)
        self.assertIn("v: 1 trial failed to run and count as failed.", report["notes"])

    def test_weighted_mode(self):
        config = {"graders": [{"type": "exact", "field": "a"},
                              {"type": "contains", "field": "b", "values": ["x", "y"]}],
                  "pass": {"mode": "weighted", "threshold": 0.7, "weights": {"exact": 2}}}
        tasks = [task("t1", reference="ok"), task("t2", reference="ok")]
        trials = [trial("1", "t1", {"a": "ok", "b": "x"}),   # (2*1 + 0.5) / 3 = 0.83
                  trial("2", "t2", {"a": "no", "b": "x y"})]  # (2*0 + 1) / 3 = 0.33
        p = overall(report_for(config, tasks, trials))["pass"]
        self.assertEqual(p["pass_rate"], 0.5)

    def test_mode_none_has_no_pass_block(self):
        o = overall(report_for(dict(EXACT, **{"pass": {"mode": "none"}}),
                               [task("t", reference="y")], [trial("1", "t", "y")]))
        self.assertNotIn("pass", o)

    def test_human_labels_do_not_decide_pass(self):
        config = dict(EXACT, name="s", tasks="tasks.jsonl")
        suite = Suite(config, "suite.json", None)
        inputs = Inputs([task("t", reference="y")], [trial("1", "t", "y")], [])
        human = {"trial_id": "1", "grader": "human", "kind": "human", "name": "exact",
                 "value": 0.0, "passed": False, "detail": {}}
        scores = grade(suite, inputs, [human])
        self.assertEqual(len(scores), 2)
        o = build_report(suite, inputs, scores, "rid")["variants"][0]["overall"]
        self.assertEqual(o["pass"]["pass_rate"], 1.0)
        self.assertEqual(o["scores"]["exact"]["n"], 1)


class ForecastBlockTest(unittest.TestCase):
    CONFIG = {"graders": [{"type": "forecast"}], "pass": {"mode": "none"},
              "report": {"pct_floor": 60, "min_units": 3}}

    def data(self):
        tasks = [task("a", unit="A"), task("b", unit="B"), task("c", unit="C"),
                 task("d", unit="D"), task("e", unit="E")]

        def out(point, low, high, p50):
            return {"point": point, "low": low, "high": high, "quantiles": [{"p": 0.5, "value": p50}]}

        trials = [
            trial("a1", "a", out(120, 80, 130, 110)),  # actual 100
            trial("a2", "a", out(90, 95, 99, 95), attempt=2),  # actual 100
            trial("b1", "b", out(30, 40, 60, 45)),  # actual 50
            trial("c1", "c", out(5, 1, 10, 10)),  # pending, at least 20: P50 known miss
            trial("d1", "d", out(50, 10, 200, 100)),  # pending, at least 20: indeterminate
            trial("e1", "e", out(1, 1, 1, 1)),  # excluded
        ]
        refs = [
            {"trial_id": "a1", "status": "final", "value": 100},
            {"trial_id": "a2", "status": "final", "value": 100},
            {"trial_id": "b1", "status": "final", "value": 50},
            {"trial_id": "c1", "status": "pending", "lower_bound": 20},
            {"trial_id": "d1", "status": "pending", "lower_bound": 20},
            {"trial_id": "e1", "status": "excluded", "reason": "cancelled"},
        ]
        return tasks, trials, refs

    def test_metrics_by_hand(self):
        o = overall(report_for(self.CONFIG, *self.data()))
        self.assertEqual((o["n_units"], o["n_trials"], o["n_pending"], o["n_excluded"]), (4, 6, 2, 1))
        f = o["forecast"]
        # errors: A = (20, -10) -> 5, B = -20; bias = (5 - 20) / 2
        self.assertEqual(f["bias"], -7.5)
        # |errors|: A = (20 + 10) / 2 = 15, B = 20
        self.assertEqual(f["mae"], 17.5)
        # squares: A = (400 + 100) / 2 = 250, B = 400; sqrt(325)
        self.assertEqual(f["rmse"], 18.027756)
        # Only A has actuals >= 60: (20% + 10%) / 2
        self.assertEqual((f["mape_pct"], f["mdape_pct"], f["n_units_pct"]), (15.0, 10.0, 1))
        # exp of the mean of unit means of ln(ratio): A = (ln 1.2 + ln 0.9) / 2, B = ln 0.6
        expected = math.exp(((math.log(1.2) + math.log(0.9)) / 2 + math.log(0.6)) / 2)
        self.assertEqual(f["typical_ratio"], round(expected, 6))
        self.assertEqual(f["typical_ratio"], 0.789644)
        self.assertEqual(f["n_units"], 2)
        # intervals: A = (hit, miss) -> 0.5, B = hit -> 1; 3 units needed, only 2 known
        self.assertIsNone(f["coverage_pct"])
        self.assertEqual(f["n_units_interval"], 2)
        self.assertEqual(f["mean_width"], 23.5)  # A = (50 + 4) / 2 = 27, B = 20
        q = f["quantiles"][0]
        self.assertEqual((q["name"], q["p"]), ("q50", 0.5))
        # hits: A = (1, 0) -> 0.5, B = 0, C = 0 (known miss); (0.5 + 0 + 0) / 3
        self.assertEqual(q["observed_pct"], 16.666667)
        self.assertEqual((q["n_units"], q["n_indeterminate"]), (3, 1))
        low, high = wilson(1 / 6, 3)
        self.assertEqual(q["observed_low_pct"], round(100 * low, 6))
        self.assertEqual(q["observed_high_pct"], round(100 * high, 6))
        # pinball: a1 predicts 110 for 100 (over by 10, loss (1 - 0.5) * 10 = 5), a2 predicts 95
        # (under by 5, loss 0.5 * 5 = 2.5), so A = (5 + 2.5) / 2 = 3.75; b1 predicts 45 for 50
        # (under by 5), so B = 2.5; C has no actual. (3.75 + 2.5) / 2 = 3.125
        self.assertEqual(q["pinball"], 3.125)

    def test_calibration_and_coverage_null_below_min_units(self):
        config = dict(self.CONFIG, report={"pct_floor": 60, "min_units": 10})
        f = overall(report_for(config, *self.data()))["forecast"]
        self.assertIsNone(f["coverage_pct"])
        q = f["quantiles"][0]
        self.assertIsNone(q["observed_pct"])
        self.assertIsNone(q["observed_low_pct"])
        self.assertEqual(q["n_units"], 3)
        self.assertEqual(q["pinball"], 3.125)  # pinball is not gated

    def test_coverage_shown_at_min_units(self):
        config = dict(self.CONFIG, report={"min_units": 2})
        f = overall(report_for(config, *self.data()))["forecast"]
        self.assertEqual(f["coverage_pct"], 75.0)


class SegmentTest(unittest.TestCase):
    def test_segments_partition_units(self):
        tasks = [task("t1", reference="y", tags={"kind": "bug"}),
                 task("t2", reference="y", tags={"kind": "feature"}),
                 task("t3", reference="y", tags={"kind": "bug"}),
                 task("t4", reference="y")]
        trials = [trial("1", "t1", "y"), trial("2", "t2", "n"), trial("3", "t3", "n"),
                  trial("4", "t4", "y"), trial("5", "t3", "n", attempt=2)]
        report = report_for(dict(EXACT, report={"segments": ["kind"]}), tasks, trials)
        variant = report["variants"][0]
        rows = variant["by"]["kind"]
        self.assertEqual([r["key"] for r in rows], ["bug", "feature", None])
        self.assertEqual(sum(r["n_units"] for r in rows), variant["overall"]["n_units"])
        self.assertEqual(sum(r["n_trials"] for r in rows), variant["overall"]["n_trials"])
        self.assertEqual(rows[0]["pass"]["pass_rate"], 0.5)  # t1 = 1, t3 = 0

    def test_trial_tag_wins_over_task_tag(self):
        tasks = [task("t", reference="y", tags={"stage": "plan"})]
        trials = [trial("1", "t", "y"), trial("2", "t", "y", attempt=2, tags={"stage": "build"})]
        rows = report_for(dict(EXACT, report={"segments": ["stage"]}), tasks, trials)["variants"][0]["by"]["stage"]
        self.assertEqual([(r["key"], r["n_trials"]) for r in rows], [("build", 1), ("plan", 1)])

    def test_where_filter(self):
        tasks = [task("t1", reference=10), task("t2", reference=10)]
        trials = [trial("1", "t1", {"point": 12}, tags={"horizon": "at_plan"}),
                  trial("2", "t1", {"point": 30}, attempt=2, tags={"horizon": "revised"}),
                  trial("3", "t2", {"point": 8}, tags={"horizon": "at_plan"}),
                  trial("4", "t2", {"point": 9}, attempt=2)]
        config = {"graders": [{"type": "forecast"}], "pass": {"mode": "none"},
                  "report": {"where": {"horizon": ["at_plan"]}, "segments": ["horizon", "x"]}}
        report = report_for(config, tasks, trials)
        variant = report["variants"][0]
        self.assertEqual(variant["n_filtered_out"], 2)
        self.assertEqual(variant["overall"]["n_trials"], 2)
        self.assertEqual(variant["overall"]["forecast"]["bias"], 0.0)  # (2 + -2) / 2
        rows = variant["by"]["horizon"]
        self.assertEqual([(r["key"], r["n_trials"]) for r in rows],
                         [("at_plan", 2), ("revised", 1), (None, 1)])
        # Other segments keep the filter.
        self.assertEqual([r["n_trials"] for r in variant["by"]["x"]], [2])
        self.assertIn("Only trials whose horizon is at_plan are counted, except in the table by horizon.",
                      report["notes"])
        self.assertIn("v: 2 trials were left out by that filter.", report["notes"])


    def test_where_with_two_tags_needs_both(self):
        tasks = [task("t", reference="y", tags={"stage": "plan"})]
        trials = [trial("1", "t", "y", tags={"horizon": "at_plan"}),
                  trial("2", "t", "n", attempt=2, tags={"horizon": "at_plan", "stage": "build"}),
                  trial("3", "t", "n", attempt=3, tags={"horizon": "revised"})]
        config = dict(EXACT, report={"where": {"horizon": ["at_plan"], "stage": ["plan"]}})
        report = report_for(config, tasks, trials)
        variant = report["variants"][0]
        # Only trial 1 has horizon at_plan and (through its task) stage plan.
        self.assertEqual((variant["overall"]["n_trials"], variant["n_filtered_out"]), (1, 2))
        self.assertEqual(variant["overall"]["pass"]["pass_rate"], 1.0)
        self.assertEqual(report["notes"][:2], [
            "Only trials whose horizon is at_plan are counted, except in the table by horizon.",
            "Only trials whose stage is plan are counted, except in the table by stage."])


class CompareTest(unittest.TestCase):
    def test_paired_by_attempt_with_unit_averaging(self):
        tasks = [task("t1", unit="u1", reference="y"), task("t2", unit="u1", reference="y"),
                 task("t3", unit="u2", reference="y"), task("t4", unit="u3", reference="y")]
        tokens = {"a": {"t1": 100, "t2": 300, "t3": 50}, "b": {"t1": 80, "t2": 200, "t3": 60, "t4": 1}}
        trials = [trial("%s-%s" % (v, t), t, "y", variant=v, metrics={"tokens": n})
                  for v, per in tokens.items() for t, n in per.items()]
        config = dict(EXACT, report={
            "compare": [["a", "b"]],
            "compare_metrics": [{"name": "tokens", "source": "metric", "better": "lower"}]})
        c = report_for(config, tasks, trials)["comparisons"][0]
        # u1: a = (100 + 300) / 2 = 200, b = (80 + 200) / 2 = 140 -> b better
        # u2: a = 50, b = 60 -> b worse; t4 has no partner
        self.assertEqual((c["n_units"], c["n_pairs"]), (2, 3))
        self.assertEqual((c["mean_a"], c["mean_b"], c["mean_diff"]), (125.0, 100.0, -25.0))
        self.assertEqual((c["wins_b"], c["losses_b"], c["ties"]), (1, 1, 0))
        self.assertEqual(c["sign_p"], 1.0)
        self.assertTrue(c["low_sample"])

    def test_higher_is_better_and_pair_by_tag(self):
        tasks = [task("t%d" % i, reference="y") for i in range(5)]
        trials = []
        for i in range(5):
            trials.append(trial("a%d" % i, "t%d" % i, "n", variant="a", tags={"pair": "p"}))
            trials.append(trial("b%d" % i, "t%d" % i, "y", variant="b", attempt=7, tags={"pair": "p"}))
        trials.append(trial("a-x", "t0", "y", variant="a", attempt=2, tags={"pair": "q"}))  # unpaired
        config = dict(EXACT, report={
            "pair_by": "pair", "min_units": 5, "compare": [["a", "b"]],
            "compare_metrics": [{"source": "pass", "better": "higher"},
                                {"name": "exact", "better": "lower"}]})
        passed, exact = report_for(config, tasks, trials)["comparisons"]
        self.assertEqual(passed["metric"], "pass")
        self.assertEqual((passed["wins_b"], passed["losses_b"], passed["n_units"]), (5, 0, 5))
        self.assertEqual(passed["sign_p"], 0.0625)
        self.assertFalse(passed["low_sample"])
        self.assertEqual((passed["mean_a"], passed["mean_b"]), (0.0, 1.0))
        # The same values read as lower-is-better flip wins into losses.
        self.assertEqual((exact["wins_b"], exact["losses_b"]), (0, 5))

    def test_no_pairs(self):
        tasks = [task("t", reference="y")]
        trials = [trial("1", "t", "y", variant="a"), trial("2", "t", "y", variant="b", attempt=2)]
        config = dict(EXACT, report={"compare": [["a", "b"]],
                                     "compare_metrics": [{"name": "exact", "better": "higher"}]})
        c = report_for(config, tasks, trials)["comparisons"][0]
        self.assertEqual((c["n_units"], c["mean_a"], c["mean_diff"], c["sign_p"]), (0, None, None, 1.0))


class EmptyTest(unittest.TestCase):
    def test_no_trials(self):
        report = report_for(EXACT, [task("t", reference="y")], [])
        self.assertEqual((report["variants"], report["comparisons"], report["notes"]), ([], [], []))

    def test_everything_excluded(self):
        config = {"graders": [{"type": "forecast"}], "report": {"segments": ["x"]}}
        tasks = [task("t")]
        trials = [trial("1", "t", {"point": 1})]
        refs = [{"task_id": "t", "status": "excluded", "reason": "cancelled"}]
        text = dumps_pretty(build_report(Suite(dict(config, name="s", tasks="x"), "suite.json", None),
                                         Inputs(tasks, trials, refs), [], "rid"))
        self.assertNotIn("NaN", text)
        self.assertNotIn("Infinity", text)
        o = json.loads(text)["variants"][0]["overall"]
        self.assertEqual((o["n_units"], o["n_trials"], o["n_excluded"]), (0, 1, 1))
        self.assertIsNone(o["forecast"]["bias"])
        self.assertIsNone(o["pass"]["pass_rate"])
        self.assertEqual(o["forecast"]["quantiles"], [])

    def test_rounded_removes_nan(self):
        self.assertEqual(rounded({"a": [float("nan"), float("inf"), -0.0, 1.23456789]}),
                         {"a": [None, None, 0.0, 1.234568]})


class _Judge(Grader):
    """A model-kind grader for testing the rubric block."""

    type = "test_judge"
    kind = "model"
    needs_reference = False

    def grade(self, task, trial, reference):
        verdict = trial["output"]
        if verdict == "unknown":
            return [self.score(trial, None, None, label="unknown")]
        return [self.score(trial, 1.0 if verdict == "pass" else 0.25, verdict == "pass",
                           label=verdict)]


class RubricBlockTest(unittest.TestCase):
    def setUp(self):
        registry.register(_Judge)
        self.addCleanup(registry.REGISTRY.pop, _Judge.type)

    def test_counts_and_unknown(self):
        config = {"graders": [{"type": "test_judge", "name": "grounded"}]}
        tasks = [task("t%d" % i) for i in range(4)]
        trials = [trial("1", "t0", "pass"), trial("2", "t1", "fail"), trial("3", "t2", "unknown"),
                  trial("4", "t3", "pass")]
        report = report_for(config, tasks, trials)
        o = overall(report)
        r = o["rubric"]["grounded"]
        self.assertEqual((r["pass"], r["fail"], r["unknown"]), (2, 1, 1))
        self.assertEqual(r["mean"], 0.75)  # (1 + 0.25 + 1) / 3
        self.assertEqual(o["n_unknown"], 1)
        # unknown is neither pass nor fail
        self.assertEqual((o["pass"]["pass_rate"], o["pass"]["n_trials"]), (round(2 / 3, 6), 3))
        self.assertIn("v: the judge answered unknown 1 time; those count as neither pass nor fail.",
                      report["notes"])

    def test_no_rubric_block_without_model_grader(self):
        o = overall(report_for(EXACT, [task("t", reference="y")], [trial("1", "t", "y")]))
        self.assertNotIn("rubric", o)


class StatsBlockTest(unittest.TestCase):
    def test_scores_and_metrics(self):
        tasks = [task("t1", reference="y"), task("t2", reference="y")]
        trials = [trial("1", "t1", "y", metrics={"cost_usd": 1.0}),
                  trial("2", "t1", "y", attempt=2, metrics={"cost_usd": 3.0}),
                  trial("3", "t2", "n", metrics={"cost_usd": 10.0})]
        o = overall(report_for(EXACT, tasks, trials))
        cost = o["metrics"]["cost_usd"]
        # mean of unit means (2 + 10) / 2; sum and n are raw totals
        self.assertEqual((cost["mean"], cost["sum"], cost["n"], cost["n_units"]), (6.0, 14.0, 3, 2))
        self.assertEqual((cost["median"], cost["p85"]), (3.0, 10.0))
        self.assertEqual(o["scores"]["exact"]["mean"], 0.5)


if __name__ == "__main__":
    unittest.main()
