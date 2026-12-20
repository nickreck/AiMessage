"""Validation of suites and records: errors name the file, line and field."""
from __future__ import annotations

import json
import unittest

from evalkit import schema
from tests.helpers import TempDirTest, run_cli, task, trial

FORECAST = {"graders": [{"type": "forecast"}], "pass": {"mode": "none"}}


class ValidateTest(TempDirTest):
    def check_error(self, suite_path, expected):
        code, out, err = run_cli("validate", suite_path)
        self.assertEqual(code, 2, out + err)
        self.assertEqual(err.strip(), "evalkit: " + expected)

    def good(self):
        return self.write_suite({"graders": [{"type": "exact"}]},
                                [task("t1", reference="a"), task("t2")],
                                [trial("1", "t1", "a"), trial("2", "t2", "b")],
                                [{"task_id": "t2", "status": "final", "value": "b"}])

    def test_good_suite(self):
        code, out, err = run_cli("validate", self.good())
        self.assertEqual((code, err), (0, ""))
        self.assertIn("is valid: 2 tasks, 2 trials, 1 references.", out)

    def test_suite_without_trials_file(self):
        path = self.write_suite({"graders": [{"type": "exact"}]}, [task("t1", reference="a")])
        code, out, _ = run_cli("validate", path)
        self.assertEqual(code, 0)
        self.assertIn("1 tasks, 0 trials", out)

    def test_record_errors_name_file_line_and_field(self):
        cases = [
            ([trial("1", "t1", "a"), {"id": "2", "variant": "v", "attempt": 1, "output": 1}],
             "trials.jsonl:2: task_id: required field missing"),
            ([dict(trial("1", "t1", "a"), attempt="1")], "trials.jsonl:1: attempt: expected integer"),
            ([dict(trial("1", "t1", "a"), attempt=0)], "trials.jsonl:1: attempt: must be at least 1"),
            ([dict(trial("1", "t1", "a"), metrics={"tokens": "many"})],
             "trials.jsonl:1: metrics.tokens: expected number"),
            ([dict(trial("1", "t1", "a"), tags={"k": 1})], "trials.jsonl:1: tags.k: expected string"),
            ([trial("1", "t1", "a"), trial("1", "t1", "a", attempt=2)], "trials.jsonl:2: id: duplicate id '1'"),
            ([trial("1", "nope", "a")], "trials.jsonl:1: task_id: no task has id 'nope'"),
            ([{"id": "1", "task_id": "t1", "variant": "v", "attempt": 1}],
             "trials.jsonl:1: output: a trial needs an output or an error"),
            ([["not", "an", "object"]], "trials.jsonl:1: (record): expected object"),
        ]
        for trials, expected in cases:
            with self.subTest(expected):
                path = self.write_suite({"graders": [{"type": "exact"}]}, [task("t1", reference="a")], trials)
                self.check_error(path, expected)

    def test_bad_json_line(self):
        path = self.write_suite({"graders": [{"type": "exact"}]}, [task("t1", reference="a")], [])
        with open(self.path("tasks.jsonl"), "a") as f:
            f.write("\n{oops\n")
        code, _, err = run_cli("validate", path)
        self.assertEqual(code, 2)
        self.assertTrue(err.startswith("evalkit: tasks.jsonl:3: invalid JSON"), err)

    def test_task_errors(self):
        path = self.write_suite({"graders": [{"type": "exact"}]}, [{"id": "t1"}], [])
        self.check_error(path, "tasks.jsonl:1: input: required field missing")
        path = self.write_suite({"graders": [{"type": "exact"}]}, [task("t1", unit="")], [])
        self.check_error(path, "tasks.jsonl:1: unit: must not be empty")

    def test_reference_errors(self):
        cases = [
            ({"task_id": "t1", "trial_id": "1", "status": "final", "value": 1},
             "references.jsonl:1: task_id: set exactly one of task_id and trial_id"),
            ({"status": "final", "value": 1},
             "references.jsonl:1: task_id: set exactly one of task_id and trial_id"),
            ({"trial_id": "1", "status": "final"}, "references.jsonl:1: value: a final reference needs a value"),
            ({"trial_id": "9", "status": "pending"}, "references.jsonl:1: trial_id: no trial has id '9'"),
            ({"task_id": "t9", "status": "pending"}, "references.jsonl:1: task_id: no task has id 't9'"),
            ({"trial_id": "1", "status": "done"},
             'references.jsonl:1: status: must be one of "final", "pending", "excluded"'),
            ({"trial_id": "1", "status": "pending", "lower_bound": "x"},
             "references.jsonl:1: lower_bound: expected number"),
        ]
        for ref, expected in cases:
            with self.subTest(expected):
                path = self.write_suite(FORECAST, [task("t1")], [trial("1", "t1", {"point": 1})], [ref])
                self.check_error(path, expected)

    def test_duplicate_reference(self):
        refs = [{"trial_id": "1", "status": "pending"}, {"trial_id": "1", "status": "final", "value": 2}]
        path = self.write_suite(FORECAST, [task("t1")], [trial("1", "t1", {"point": 1})], refs)
        self.check_error(path, "references.jsonl:2: trial_id: a second reference for trial '1'")

    def test_missing_reference(self):
        path = self.write_suite({"graders": [{"type": "exact"}]}, [task("t1")], [trial("1", "t1", "a")])
        self.check_error(path, "trials.jsonl:1: task_id: grader 'exact' needs a reference and this trial has none")

    def test_errored_trial_needs_no_reference_or_output(self):
        bad = {"id": "1", "task_id": "t1", "variant": "v", "attempt": 1, "error": "exit status 3"}
        path = self.write_suite(FORECAST, [task("t1")], [bad])
        self.assertEqual(run_cli("validate", path)[0], 0)

    def test_forecast_output_errors(self):
        path = self.write_suite(FORECAST, [task("t1")],
                                [trial("1", "t1", {"quantiles": [{"p": 0.333, "value": 4}]})],
                                [{"task_id": "t1", "status": "pending"}])
        self.check_error(path, "trials.jsonl:1: output: quantile p must be a whole percent (0.85, not 0.855)")

    def test_suite_errors(self):
        cases = [
            ({"graders": [{"type": "exact"}], "colour": "red"}, "suite.json: colour: unknown field"),
            ({"graders": []}, "suite.json: graders: needs at least 1 item(s)"),
            ({"graders": [{"type": "exact"}], "pass": {"mode": "some"}},
             'suite.json: pass.mode: must be one of "all", "weighted", "none"'),
            ({"graders": [{"type": "exact"}], "pass": {"mode": "weighted"}},
             "suite.json: pass.threshold: weighted mode needs a threshold"),
            ({"graders": [{"type": "exact"}], "pass": {"mode": "weighted", "threshold": 0.5, "weights": {"x": 1}}},
             "suite.json: pass.weights.x: no grader is named 'x'"),
            ({"graders": [{"type": "exact"}], "report": {"where": {"horizon": []}}},
             "suite.json: report.where.horizon: needs at least 1 item(s)"),
            ({"graders": [{"type": "exact"}], "report": {"compare": [["v"]]}},
             "suite.json: report.compare[0]: needs at least 2 item(s)"),
            ({"graders": [{"type": "exact"}], "report": {"compare": [["v", "w"]]}},
             "suite.json: report.compare[0]: no trial or variant is named 'w'"),
            ({"graders": [{"type": "exact"}], "report": {"compare_metrics": [{"name": "abs_error", "better": "lower"}]}},
             "suite.json: report.compare_metrics[0].name: no grader produces a score named 'abs_error'"),
            ({"graders": [{"type": "exact"}], "report": {"compare_metrics": [{"better": "lower"}]}},
             "suite.json: report.compare_metrics[0].name: required field missing"),
            ({"graders": [{"type": "exact"}], "report": {"compare_metrics": [{"name": "x", "better": "up"}]}},
             'suite.json: report.compare_metrics[0].better: must be one of "lower", "higher"'),
            ({"graders": [{"type": "exact"}],
              "report": {"compare_metrics": [{"name": "tokens", "source": "metric", "better": "lower"}]}},
             "suite.json: report.compare_metrics[0].name: no trial has a metric named 'tokens'"),
            ({"graders": [{"type": "exact"}], "pass": {"mode": "none"},
              "report": {"compare_metrics": [{"source": "pass", "better": "higher"}]}},
             "suite.json: report.compare_metrics[0].source: pass comparisons need a pass mode other than none"),
        ]
        for config, expected in cases:
            with self.subTest(expected):
                path = self.write_suite(config, [task("t1", reference="a")], [trial("1", "t1", "a")])
                self.check_error(path, expected)

    def test_missing_files(self):
        self.check_error(self.path("nope.json"), "%s: file not found" % self.path("nope.json"))
        path = self.good()
        with open(path) as f:
            config = json.load(f)
        config["references"] = "missing.jsonl"
        with open(path, "w") as f:
            json.dump(config, f)
        self.check_error(path, "%s: file not found" % self.path("missing.jsonl"))

    def test_suite_not_an_object(self):
        with open(self.path("suite.json"), "w") as f:
            f.write("[]")
        self.check_error(self.path("suite.json"), "suite.json: expected an object")


class SchemaTest(unittest.TestCase):
    def test_validator_keywords(self):
        s = {"type": "object", "required": ["a"], "additionalProperties": False,
             "properties": {"a": {"type": ["integer", "null"], "minimum": 1},
                            "b": {"type": "array", "maxItems": 1, "items": {"const": "x"}}}}
        self.assertEqual(schema.errors({"a": None, "b": ["x"]}, s), [])
        self.assertEqual(schema.errors({"a": True}, s), [("a", "expected integer or null")])
        self.assertEqual(schema.errors({"a": 1, "b": ["y", "x"]}, s),
                         [("b", "allows at most 1 item(s)"), ("b[0]", 'must be "x"')])
        self.assertEqual(schema.errors({"a": 1.5}, s), [("a", "expected integer or null")])
        self.assertEqual(schema.errors({"a": 1, "c": 1}, s), [("c", "unknown field")])

    def test_every_schema_loads_and_has_version(self):
        for name in ("task", "trial", "reference", "score", "suite", "label", "report"):
            self.assertEqual(schema.load_schema(name)["schema_version"], 1, name)

    def test_records_tolerate_added_fields(self):
        # Readers accept fields added by newer writers.
        self.assertEqual(schema.errors(dict(trial("1", "t", 1), cost_model="x"), schema.load_schema("trial")), [])


if __name__ == "__main__":
    unittest.main()
