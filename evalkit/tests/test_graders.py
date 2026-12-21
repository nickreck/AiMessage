from __future__ import annotations

import unittest

from evalkit.errors import InputError
from evalkit.graders import build
from evalkit.graders.checks import MetricThreshold, OutcomeEquals
from evalkit.graders.forecast import Forecast
from evalkit.graders.match import Contains, Exact, Regex
from evalkit.graders.numeric import Numeric, NumericClaims, extract_numbers
from tests.helpers import task, trial

TASK = task("t1")


def final(value):
    return {"status": "final", "value": value}


def make(cls, **config):
    return cls(config, "graders[0]")


def only(scores):
    assert len(scores) == 1, scores
    return scores[0]


class ExactTest(unittest.TestCase):
    def test_match_and_mismatch(self):
        g = make(Exact, field="answer")
        s = only(g.grade(TASK, trial("a", "t1", {"answer": "Paris"}), final("Paris")))
        self.assertEqual((s["value"], s["passed"], s["name"], s["kind"]), (1.0, True, "exact", "code"))
        s = only(g.grade(TASK, trial("a", "t1", {"answer": "Lyon"}), final("Paris")))
        self.assertEqual((s["value"], s["passed"]), (0.0, False))

    def test_normalisation(self):
        strict = make(Exact)
        loose = make(Exact, ignore_case=True, collapse_whitespace=True)
        t = trial("a", "t1", "  New   york ")
        self.assertFalse(only(strict.grade(TASK, t, final("New York")))["passed"])
        self.assertTrue(only(loose.grade(TASK, t, final("new york")))["passed"])
        # strip is on by default
        self.assertTrue(only(strict.grade(TASK, trial("a", "t1", "x\n"), final("x")))["passed"])

    def test_reference_field_and_non_text_values(self):
        g = make(Exact, field="n", reference_field="answer.n")
        self.assertTrue(only(g.grade(TASK, trial("a", "t1", {"n": 3}), final({"answer": {"n": 3}})))["passed"])

    def test_missing_field_fails_with_reason(self):
        s = only(make(Exact, field="answer").grade(TASK, trial("a", "t1", {}), final("x")))
        self.assertFalse(s["passed"])
        self.assertIn("answer", s["detail"]["error"])

    def test_no_score_for_pending_or_excluded(self):
        g = make(Exact)
        self.assertEqual(g.grade(TASK, trial("a", "t1", "x"), {"status": "pending"}), [])
        self.assertEqual(g.grade(TASK, trial("a", "t1", "x"), {"status": "excluded"}), [])

    def test_name_option(self):
        s = only(make(Exact, name="answer_ok").grade(TASK, trial("a", "t1", "x"), final("x")))
        self.assertEqual((s["grader"], s["name"]), ("answer_ok", "answer_ok"))


class RegexTest(unittest.TestCase):
    def test_search(self):
        g = make(Regex, pattern=r"\btotal\b", ignore_case=True)
        self.assertTrue(only(g.grade(TASK, trial("a", "t1", "The TOTAL is 4"), None))["passed"])
        self.assertFalse(only(g.grade(TASK, trial("a", "t1", "totally"), None))["passed"])
        self.assertFalse(only(g.grade(TASK, trial("a", "t1", 5), None))["passed"])

    def test_bad_pattern_and_missing_pattern(self):
        with self.assertRaises(InputError) as e:
            make(Regex, pattern="(")
        self.assertEqual(e.exception.field, "graders[0].pattern")
        with self.assertRaises(InputError) as e:
            make(Regex)
        self.assertIn("required option missing", str(e.exception))


class ContainsTest(unittest.TestCase):
    def test_partial_credit_from_reference(self):
        g = make(Contains, ignore_case=True)
        s = only(g.grade(TASK, trial("a", "t1", "Revenue rose; costs fell"), final(["revenue", "costs", "margin"])))
        self.assertAlmostEqual(s["value"], 2 / 3)
        self.assertFalse(s["passed"])
        self.assertEqual(s["detail"]["missing"], ["margin"])

    def test_values_option_needs_no_reference(self):
        g = make(Contains, values=["a", "b"])
        self.assertFalse(g.needs_reference)
        self.assertTrue(only(g.grade(TASK, trial("a", "t1", "a b"), None))["passed"])
        with self.assertRaises(InputError):
            make(Contains, values=[])

    def test_bad_reference(self):
        with self.assertRaises(InputError):
            make(Contains).grade(TASK, trial("a", "t1", "x"), final(5))


class NumericTest(unittest.TestCase):
    def test_tolerance(self):
        t = trial("a", "t1", {"v": 96.12})
        self.assertTrue(only(make(Numeric, field="v", abs_tol=0.005).grade(TASK, t, final(96.124991)))["passed"])
        self.assertFalse(only(make(Numeric, field="v", abs_tol=0.001).grade(TASK, t, final(96.124991)))["passed"])
        # rel_tol: 1% of 200 is 2
        self.assertTrue(only(make(Numeric, rel_tol=0.01).grade(TASK, trial("a", "t1", 202), final(200)))["passed"])
        self.assertFalse(only(make(Numeric, rel_tol=0.01).grade(TASK, trial("a", "t1", 202.5), final(200)))["passed"])

    def test_exact_boundary_passes(self):
        s = only(make(Numeric, abs_tol=0.1).grade(TASK, trial("a", "t1", 1.1), final(1.0)))
        self.assertTrue(s["passed"])

    def test_non_numbers(self):
        s = only(make(Numeric).grade(TASK, trial("a", "t1", "12"), final(12)))
        self.assertFalse(s["passed"])
        s = only(make(Numeric).grade(TASK, trial("a", "t1", True), final(1)))
        self.assertFalse(s["passed"])
        with self.assertRaises(InputError):
            make(Numeric).grade(TASK, trial("a", "t1", 1), final("x"))
        with self.assertRaises(InputError):
            make(Numeric, abs_tol=-1)
        with self.assertRaises(InputError):
            make(Numeric, abs_tol="1")


class NumericClaimsTest(unittest.TestCase):
    def test_extract_numbers(self):
        self.assertEqual(extract_numbers("Revenue was $1,234,567.50, up 12.5% on 2023-2024."),
                         [1234567.5, 12.5, 2023.0, 2024.0])
        self.assertEqual(extract_numbers("1.2k users, 3M rows, 4.5 million, -7 and €40 k"),
                         [1200.0, 3000000.0, 4500000.0, -7.0, 40000.0])
        self.assertEqual(extract_numbers("v2 has 5 kg and 10 Mbps."), [5.0, 10.0])
        self.assertEqual(extract_numbers("no numbers"), [])

    def test_found_missing_and_extra(self):
        g = make(NumericClaims, rel_tol=0.01)
        text = "Sales reached $1.2M (up 15%) across 1,204 orders; churn was 3."
        ref = final({"sales": 1200000, "growth_pct": 15, "orders": 1200, "refunds": 87})
        s = only(g.grade(TASK, trial("a", "t1", text), ref))
        self.assertEqual(s["value"], 0.75)
        self.assertFalse(s["passed"])
        self.assertEqual(s["detail"]["found"], ["growth_pct", "orders", "sales"])
        self.assertEqual(s["detail"]["missing"], ["refunds"])
        self.assertEqual(s["detail"]["unmatched_numbers"], [3.0])

    def test_pass_share(self):
        g = make(NumericClaims, pass_share=0.5)
        s = only(g.grade(TASK, trial("a", "t1", "it was 4"), final({"a": 4, "b": 9})))
        self.assertEqual((s["value"], s["passed"]), (0.5, True))

    def test_bad_inputs(self):
        g = make(NumericClaims)
        with self.assertRaises(InputError):
            g.grade(TASK, trial("a", "t1", "4"), final([4]))
        with self.assertRaises(InputError):
            g.grade(TASK, trial("a", "t1", "4"), final({}))
        self.assertFalse(only(g.grade(TASK, trial("a", "t1", 4), final({"a": 4})))["passed"])


class MetricThresholdTest(unittest.TestCase):
    def test_bounds(self):
        g = make(MetricThreshold, metric="input_tokens", max=1000, min=10)
        ok = only(g.grade(TASK, trial("a", "t1", "", metrics={"input_tokens": 1000}), None))
        self.assertTrue(ok["passed"])
        self.assertEqual(ok["detail"], {"metric": "input_tokens", "actual": 1000, "max": 1000, "min": 10})
        self.assertFalse(only(g.grade(TASK, trial("a", "t1", "", metrics={"input_tokens": 1001}), None))["passed"])
        self.assertFalse(only(g.grade(TASK, trial("a", "t1", "", metrics={"input_tokens": 9}), None))["passed"])
        missing = only(g.grade(TASK, trial("a", "t1", ""), None))
        self.assertFalse(missing["passed"])
        self.assertIn("input_tokens", missing["detail"]["error"])

    def test_needs_a_bound(self):
        with self.assertRaises(InputError):
            make(MetricThreshold, metric="turns")


class OutcomeEqualsTest(unittest.TestCase):
    def test_state_not_output(self):
        g = make(OutcomeEquals, field="file_exists")
        t = trial("a", "t1", "I created it", outcome={"file_exists": False})
        self.assertFalse(only(g.grade(TASK, t, final(True)))["passed"])
        t = trial("a", "t1", "", outcome={"file_exists": True})
        self.assertTrue(only(g.grade(TASK, t, final(True)))["passed"])
        self.assertFalse(only(g.grade(TASK, trial("a", "t1", ""), final(True)))["passed"])


class ForecastTest(unittest.TestCase):
    OUTPUT = {"point": 120, "low": 80, "high": 200,
              "quantiles": [{"p": 0.85, "value": 150}, {"p": 0.5, "value": 110}]}

    def grade(self, output, reference):
        scores = make(Forecast).grade(TASK, trial("a", "t1", output), reference)
        return {s["name"]: s for s in scores}

    def test_final(self):
        s = self.grade(self.OUTPUT, final(100))
        self.assertEqual(sorted(s), ["abs_error", "error", "interval_hit", "q50_hit", "q50_pinball",
                                     "q85_hit", "q85_pinball", "ratio"])
        self.assertEqual(s["error"]["value"], 20)
        self.assertEqual(s["abs_error"]["value"], 20)
        self.assertEqual(s["ratio"]["value"], 1.2)
        self.assertEqual(s["error"]["detail"]["point_source"], "point")
        self.assertEqual(s["interval_hit"]["value"], 1.0)
        self.assertEqual(s["interval_hit"]["detail"]["width"], 120)
        # actual 100 <= 110 and <= 150: both quantiles hold
        self.assertEqual((s["q50_hit"]["value"], s["q85_hit"]["value"]), (1.0, 1.0))
        # over-prediction costs (1 - p) per unit: 0.5 * 10 and 0.15 * 50
        self.assertAlmostEqual(s["q50_pinball"]["value"], 5.0)
        self.assertAlmostEqual(s["q85_pinball"]["value"], 7.5)
        self.assertTrue(all(x["passed"] is None for x in s.values()))

    def test_final_above_everything(self):
        s = self.grade(self.OUTPUT, final(300))
        self.assertEqual(s["error"]["value"], -180)
        self.assertEqual(s["interval_hit"]["value"], 0.0)
        self.assertEqual((s["q50_hit"]["value"], s["q85_hit"]["value"]), (0.0, 0.0))
        # under-prediction costs p per unit: 0.5 * 190 and 0.85 * 150
        self.assertAlmostEqual(s["q50_pinball"]["value"], 95.0)
        self.assertAlmostEqual(s["q85_pinball"]["value"], 127.5)

    def test_point_falls_back_to_median(self):
        s = self.grade({"quantiles": [{"p": 0.5, "value": 90}]}, final(100))
        self.assertEqual(s["error"]["value"], -10)
        self.assertEqual(s["error"]["detail"]["point_source"], "p50")
        self.assertNotIn("interval_hit", s)

    def test_no_point_no_median(self):
        s = self.grade({"low": 1, "high": 2, "quantiles": [{"p": 0.85, "value": 90}]}, final(100))
        self.assertEqual(sorted(s), ["interval_hit", "q85_hit", "q85_pinball"])

    def test_ratio_needs_positive_values(self):
        self.assertNotIn("ratio", self.grade({"point": 5}, final(0)))
        self.assertNotIn("ratio", self.grade({"point": 0}, final(5)))

    def test_pending_known_miss(self):
        s = self.grade(self.OUTPUT, {"status": "pending", "lower_bound": 130})
        # 130 already exceeds the P50 (110) but not the P85 (150)
        self.assertEqual(sorted(s), ["q50_hit"])
        self.assertEqual(s["q50_hit"]["value"], 0.0)
        self.assertTrue(s["q50_hit"]["detail"]["known_miss"])

    def test_pending_indeterminate(self):
        self.assertEqual(self.grade(self.OUTPUT, {"status": "pending", "lower_bound": 100}), {})
        self.assertEqual(self.grade(self.OUTPUT, {"status": "pending"}), {})

    def test_excluded(self):
        self.assertEqual(self.grade(self.OUTPUT, {"status": "excluded", "reason": "cancelled"}), {})

    def test_bad_final_reference(self):
        with self.assertRaises(InputError):
            self.grade(self.OUTPUT, final("soon"))

    def test_check_trial(self):
        g = make(Forecast)
        ok = trial("a", "t1", self.OUTPUT)
        self.assertIsNone(g.check_trial(ok))
        self.assertIsNone(g.check_trial(trial("a", "t1", None, error="boom")))
        for output, message in [
            ("x", "must be an object"),
            ({"point": "1"}, "point must be a number"),
            ({"low": 3, "high": 2}, "low must not exceed high"),
            ({"quantiles": {"p": 0.5}}, "must be a list"),
            ({"quantiles": [{"p": 0.5}]}, "numbers p and value"),
            ({"quantiles": [{"p": 1.5, "value": 1}]}, "between 0 and 1"),
            ({"quantiles": [{"p": 0.855, "value": 1}]}, "whole percent"),
            ({"quantiles": [{"p": 0.5, "value": 1}, {"p": 0.5, "value": 2}]}, "twice"),
        ]:
            self.assertIn(message, g.check_trial(trial("a", "t1", output)), output)

    def test_produces(self):
        g = make(Forecast)
        for name in ["error", "abs_error", "ratio", "interval_hit", "q50_hit", "q85_pinball"]:
            self.assertTrue(g.produces(name), name)
        self.assertFalse(g.produces("forecast"))
        self.assertFalse(g.produces("q50"))


class BuildTest(unittest.TestCase):
    def test_unknown_type(self):
        with self.assertRaises(InputError) as e:
            build([{"type": "nope"}], "suite.json")
        self.assertEqual(str(e.exception).split(": ")[:2], ["suite.json", "graders[0].type"])

    def test_option_error_names_file_and_field(self):
        with self.assertRaises(InputError) as e:
            build([{"type": "exact"}, {"type": "regex"}], "suite.json")
        self.assertTrue(str(e.exception).startswith("suite.json: graders[1].pattern: "))

    def test_duplicate_names(self):
        with self.assertRaises(InputError) as e:
            build([{"type": "exact"}, {"type": "exact"}], "suite.json")
        self.assertEqual(e.exception.field, "graders[1].name")

    def test_name_clashing_with_forecast_score(self):
        with self.assertRaises(InputError) as e:
            build([{"type": "forecast"}, {"type": "exact", "name": "abs_error"}], "suite.json")
        self.assertIn("also a score of grader", str(e.exception))

    def test_one_forecast_grader(self):
        with self.assertRaises(InputError) as e:
            build([{"type": "forecast"}, {"type": "forecast", "name": "f2"}], "suite.json")
        self.assertIn("at most one forecast grader", str(e.exception))


if __name__ == "__main__":
    unittest.main()
