from __future__ import annotations

import json
import os
import unittest

from evalkit.text import render
from tests.helpers import FIXTURES


def golden():
    with open(os.path.join(FIXTURES, "forecast_bundle", "expected_report.json")) as f:
        return json.load(f)


def group(**overrides):
    g = {"n_units": 2, "n_tasks": 2, "n_trials": 3, "n_errors": 0, "n_pending": 0, "n_excluded": 0,
         "n_unknown": 0, "low_sample": True, "scores": {}, "metrics": {}}
    g.update(overrides)
    return g


def report(overall, comparisons=(), notes=()):
    return {"suite": "s", "run_id": "abc", "variants": [{"variant": "v", "n_filtered_out": 0,
                                                         "overall": overall, "by": {}}],
            "comparisons": list(comparisons), "notes": list(notes)}


class RenderTest(unittest.TestCase):
    def test_forecast_report(self):
        text = render(golden())
        self.assertTrue(text.startswith("Suite remaining_sec, run "))
        self.assertIn("delivery.expected_finish@1: 4 units, 18 trials (4 pending, 0 excluded, 0 failed to run).", text)
        self.assertIn("Bias -1.688e+04 (predicted too low on average), MAE 1.688e+04, RMSE 2.054e+04 (2 units).", text)
        self.assertIn("q50: 3 units known, 1 still open; too few to judge calibration.", text)
        self.assertIn("delivery.remaining@2 against delivery.expected_finish@1 on abs_error (lower is better): "
                      "better on 2 of 2 units, worse on 0, 0 tied; mean 1.238e+04 against 1.634e+04 (sign test p = 0.5).",
                      text)
        self.assertTrue(text.endswith("too few to conclude.\n"))

    def test_calibrated_forecast(self):
        forecast = {"n_units": 12, "bias": 0.0, "mae": 1.0, "rmse": 2.0, "typical_ratio": None,
                    "n_units_ratio": 0, "mape_pct": None, "mdape_pct": None, "n_units_pct": 0,
                    "coverage_pct": 75.0, "mean_width": 3.5, "n_units_interval": 12,
                    "quantiles": [{"name": "q85", "p": 0.85, "observed_pct": 80.0, "observed_low_pct": 51.0,
                                   "observed_high_pct": 93.0, "n_units": 12, "n_indeterminate": 0,
                                   "pinball": 1.0}]}
        text = render(report(group(forecast=forecast)))
        self.assertIn("Bias 0 (predicted on target on average)", text)
        self.assertNotIn("Typically", text)
        self.assertIn("The range held the actual 75.0% of the time; mean width 3.5 (12 units).", text)
        self.assertIn("q85 held 80.0% of the time, aiming for 85.0% (95% interval 51.0% to 93.0%, 12 units).", text)

    def test_coverage_hidden_below_min_units(self):
        forecast = {"n_units": 0, "n_units_interval": 2, "coverage_pct": None, "quantiles": []}
        self.assertIn("Range coverage not shown: only 2 units.", render(report(group(forecast=forecast))))

    def test_pass_and_rubric(self):
        overall = group(rubric={"grounded": {"mean": 0.75, "pass": 2, "fail": 1, "unknown": 1}})
        overall["pass"] = {"pass_rate": 0.5, "pass_rate_low": 0.1, "pass_rate_high": 0.9, "n_units": 2,
                           "pass_at_k": {"3": 1.0, "10": None}, "pass_pow_k": {"3": 0.0, "10": None}}
        text = render(report(overall, notes=["A note."]))
        self.assertIn("Passed 50.0% of judged trials (95% interval 10.0% to 90.0%, 2 units). "
                      "pass@3 100.0%, pass^3 0.0%. pass@10 n/a, pass^10 n/a.", text)
        self.assertIn("grounded: mean 0.75; 2 pass, 1 fail, 1 unknown.", text)
        self.assertTrue(text.endswith("\nA note.\n"))

    def test_nothing_judged(self):
        overall = group(n_units=0, n_trials=0)
        overall["pass"] = {"pass_rate": None}
        text = render(report(overall))
        self.assertNotIn("Passed", text)


if __name__ == "__main__":
    unittest.main()
