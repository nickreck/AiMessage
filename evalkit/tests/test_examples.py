"""The two example suites run end to end, from a temporary copy, with stub agents and judges."""
from __future__ import annotations

import json
import os
import shutil

from evalkit import runner
from evalkit.store import RunDir
from tests.scripts import ScriptTest

EXAMPLES = os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "examples")


class ExampleTest(ScriptTest):
    def run_example(self, name):
        """Copy the example into the temp dir and run it; return (stored report, run directory)."""
        copy = self.path(name)
        shutil.copytree(os.path.join(EXAMPLES, name), copy, ignore=shutil.ignore_patterns("__pycache__"))
        runner.run_suite(os.path.join(copy, "suite.json"), self.path("run"))
        # The stored report, whose floats are rounded to 6 decimals.
        return self.read_json("run", "report.json"), RunDir(self.path("run"))

    def variant(self, report, name):
        return next(v for v in report["variants"] if v["variant"] == name)["overall"]


class MemoryAbTest(ExampleTest):
    def test_memory_on_uses_fewer_tokens_and_passes_more(self):
        report, run = self.run_example("memory_ab")
        off, on = self.variant(report, "memory_off"), self.variant(report, "memory_on")
        for o in (off, on):
            self.assertEqual((o["n_units"], o["n_trials"], o["n_errors"], o["low_sample"]), (6, 18, 0, False))
        # memory_off: m1-m3 right every time, m4 over the token budget, m5 right once
        # (the second attempt), m6 wrong: 3 * 3 + 1 = 10 of 18. memory_on: m1-m5 right
        # every time and within budget, m6 wrong: 15 of 18.
        self.assertEqual(off["pass"]["pass_rate"], round(10 / 18, 6))
        self.assertEqual(on["pass"]["pass_rate"], round(15 / 18, 6))
        # pass@3: tasks with any pass in 3 trials: off m1, m2, m3, m5 (4 of 6); on 5 of 6.
        # pass^3: tasks with all 3 passing: off m1, m2, m3 (3 of 6); on 5 of 6.
        self.assertEqual((off["pass"]["pass_at_k"]["3"], off["pass"]["pass_pow_k"]["3"]), (round(4 / 6, 6), 0.5))
        self.assertEqual((on["pass"]["pass_at_k"]["3"], on["pass"]["pass_pow_k"]["3"]), (round(5 / 6, 6), round(5 / 6, 6)))
        # Mean input tokens per unit: off (1500+1800+2100+2600+2000+1700)/6 = 1950, on half of that.
        self.assertEqual(off["metrics"]["input_tokens"]["mean"], 1950)
        self.assertEqual(on["metrics"]["input_tokens"]["mean"], 975)
        # The judge passes exactly the right answers: 13 of 18 for off (m1-m4 and one of m5's three), 15 for on.
        self.assertEqual((off["rubric"]["helpfulness"]["pass"], off["rubric"]["helpfulness"]["fail"]), (13, 5))
        self.assertEqual((on["rubric"]["helpfulness"]["pass"], on["rubric"]["helpfulness"]["fail"]), (15, 3))

    def test_the_paired_comparison(self):
        report, _ = self.run_example("memory_ab")
        by_metric = {c["metric"]: c for c in report["comparisons"]}
        self.assertEqual(sorted(by_metric), ["cost_usd", "helpfulness", "input_tokens", "pass"])
        tokens = by_metric["input_tokens"]
        self.assertEqual((tokens["a"], tokens["b"], tokens["n_units"], tokens["n_pairs"]), ("memory_off", "memory_on", 6, 18))
        self.assertEqual((tokens["wins_b"], tokens["losses_b"], tokens["ties"]), (6, 0, 0))
        self.assertEqual(tokens["sign_p"], 0.03125)
        self.assertEqual((tokens["mean_a"], tokens["mean_b"], tokens["mean_diff"]), (1950, 975, -975))
        cost = by_metric["cost_usd"]
        self.assertEqual((cost["wins_b"], cost["losses_b"]), (6, 0))
        # m5 and m4 move from fail to pass: 2 units better, 4 tied.
        passing = by_metric["pass"]
        self.assertEqual((passing["wins_b"], passing["losses_b"], passing["ties"]), (2, 0, 4))
        helpfulness = by_metric["helpfulness"]
        self.assertEqual((helpfulness["wins_b"], helpfulness["losses_b"], helpfulness["ties"]), (1, 0, 5))

    def test_transcripts_and_judge_replies_are_in_the_artifact_store(self):
        _, run = self.run_example("memory_ab")
        trials = [json.loads(line) for line in self.read_text(run.file("trials.jsonl")).splitlines()]
        self.assertEqual(len(trials), 36)
        for t in trials:
            self.assertIn(b"question:", run.artifacts.get(t["transcript"]))
        scores = [s for s in run.read_scores() if s["kind"] == "model"]
        self.assertEqual(len(scores), 36)
        self.assertTrue(all(s["judge"]["prompt_sha256"] for s in scores))


class DataAnalysisTest(ExampleTest):
    def test_the_wrong_and_the_missing_number_are_flagged_and_one_answer_is_unknown(self):
        report, run = self.run_example("data_analysis")
        o = self.variant(report, "baseline")
        self.assertEqual((o["n_units"], o["n_unknown"], o["n_errors"]), (5, 1, 0))
        claims = {s["trial_id"].split("|")[0]: s for s in run.read_scores() if s["grader"] == "numeric_claims"}
        self.assertEqual({k: s["passed"] for k, s in claims.items()},
                         {"d1": True, "d2": True, "d3": False, "d4": False, "d5": True})
        # d3 states $45.10 for April instead of 48.1: April is missing and 45.1 matches nothing.
        self.assertEqual(claims["d3"]["detail"]["missing"], ["april"])
        self.assertEqual(claims["d3"]["detail"]["unmatched_numbers"], [45.1])
        self.assertAlmostEqual(claims["d3"]["value"], 2 / 3, places=6)
        # d4 leaves out the west's 70.
        self.assertEqual(claims["d4"]["detail"]["missing"], ["west"])
        self.assertEqual(claims["d4"]["detail"]["unmatched_numbers"], [])

    def test_the_judge_grades_grounding_and_answers_unknown_for_the_ambiguous_question(self):
        report, run = self.run_example("data_analysis")
        rubric = self.variant(report, "baseline")["rubric"]
        self.assertEqual({k: (v["pass"], v["fail"], v["unknown"]) for k, v in rubric.items()},
                         {"grounded": (4, 1, 0), "answers_question": (3, 1, 1)})
        grounded_fail = [s for s in run.read_scores() if s["name"] == "grounded" and s["passed"] is False]
        self.assertEqual([s["trial_id"] for s in grounded_fail], ["d3|baseline|1"])

    def test_weighted_pass_rule(self):
        # Weights: numeric_claims 2, each rubric score 1; threshold 0.75.
        # d1, d2, d5 pass (d5's unknown answer has no verdict and is left out). d3 scores
        # (2 * 2/3 + 0.1 + 1.0) / 4 = 0.608 and d4 (2 * 2/3 + 1.0 + 0.1) / 4 = 0.608: both fail.
        report, run = self.run_example("data_analysis")
        self.assertEqual(self.variant(report, "baseline")["pass"]["pass_rate"], 0.6)
        self.assertEqual(self.variant(report, "baseline")["pass"]["n_trials"], 5)
