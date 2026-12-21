"""The command line, run directories, determinism and the golden bundle."""
from __future__ import annotations

import json
import os
import random
import shutil
import subprocess
import sys

from evalkit import graders as registry
from evalkit import schema
from evalkit.errors import InputError
from evalkit.graders.base import Grader
from evalkit.store import ArtifactStore, run_id
from tests.helpers import FIXTURES, TempDirTest, run_cli, task, trial, write_jsonl

SRC = os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "src")
BUNDLE = os.path.join(FIXTURES, "forecast_bundle")
V1, V2 = "delivery.expected_finish@1", "delivery.remaining@2"


def read(path, mode="r"):
    with open(path, mode) as f:
        return f.read()


class EvalCommandTest(TempDirTest):
    def suite(self):
        return self.write_suite(
            {"graders": [{"type": "exact"}], "report": {"k": [1, 2]}},
            [task("t1", reference="a"), task("t2", reference="b")],
            [trial("1", "t1", "a"), trial("2", "t1", "x", attempt=2), trial("3", "t2", "b"),
             trial("4", "t2", "b", attempt=2)])

    def test_eval_writes_run_directory(self):
        out = self.path("run")
        code, text, err = run_cli("eval", self.suite(), "--out", out)
        self.assertEqual((code, err), (0, ""))
        for name in ("tasks.jsonl", "trials.jsonl", "references.jsonl", "scores.jsonl",
                     "report.json", "run.json"):
            self.assertTrue(os.path.isfile(os.path.join(out, name)), name)
        report = self.read_json("run", "report.json")
        self.assertEqual(schema.errors(report, schema.load_schema("report")), [])
        info = self.read_json("run", "run.json")
        self.assertEqual(info["run_id"], report["run_id"])
        self.assertEqual(info["suite"]["name"], "test")
        self.assertIn("v: 2 units, 4 trials (0 pending, 0 excluded, 0 failed to run).", text)
        self.assertIn("Passed 75.0% of judged trials", text)
        self.assertIn("pass@2 100.0%, pass^2 50.0%.", text)
        scores = [json.loads(line) for line in read(os.path.join(out, "scores.jsonl")).splitlines()]
        self.assertEqual([s["trial_id"] for s in scores], ["1", "2", "3", "4"])

    def test_json_output_equals_report_file(self):
        out = self.path("run")
        code, text, _ = run_cli("eval", self.suite(), "--out", out, "--json")
        self.assertEqual(code, 0)
        self.assertEqual(text, read(os.path.join(out, "report.json")))

    def test_report_and_grade_rebuild_the_same_report(self):
        out = self.path("run")
        run_cli("eval", self.suite(), "--out", out)
        original = read(os.path.join(out, "report.json"), "rb")
        os.remove(os.path.join(out, "report.json"))
        self.assertEqual(run_cli("report", out, "--json")[0], 0)
        self.assertEqual(read(os.path.join(out, "report.json"), "rb"), original)
        os.remove(os.path.join(out, "scores.jsonl"))
        self.assertEqual(run_cli("grade", out)[0], 0)
        self.assertEqual(read(os.path.join(out, "report.json"), "rb"), original)

    def test_report_reads_scores_without_grading(self):
        out = self.path("run")
        run_cli("eval", self.suite(), "--out", out)
        write_jsonl(os.path.join(out, "scores.jsonl"), [])
        code, text, _ = run_cli("report", out, "--json")
        self.assertEqual(code, 0)
        self.assertEqual(json.loads(text)["variants"][0]["overall"]["scores"], {})

    def test_bad_stored_score(self):
        out = self.path("run")
        run_cli("eval", self.suite(), "--out", out)
        write_jsonl(os.path.join(out, "scores.jsonl"), [{"trial_id": "1", "grader": "g", "kind": "x", "name": "n"}])
        code, _, err = run_cli("report", out)
        self.assertEqual(code, 2)
        self.assertIn("scores.jsonl:1: kind: must be one of", err)
        write_jsonl(os.path.join(out, "scores.jsonl"), [{"trial_id": "9", "grader": "g", "kind": "code", "name": "n"}])
        code, _, err = run_cli("report", out)
        self.assertEqual(code, 2)
        self.assertIn("scores.jsonl:1: trial_id: no trial has id '9'", err)

    def test_not_a_run_directory(self):
        code, _, err = run_cli("report", self.dir)
        self.assertEqual(code, 2)
        self.assertEqual(err.strip(), "evalkit: %s: not a run directory (no run.json)" % self.dir)

    def test_usage_errors_exit_2(self):
        self.assertEqual(run_cli()[0], 2)
        self.assertEqual(run_cli("frobnicate")[0], 2)
        self.assertEqual(run_cli("eval", self.suite())[0], 2)  # --out is required
        self.assertEqual(run_cli("report", self.dir, "--json", "--text")[0], 2)

    def test_eval_without_trials_file(self):
        path = self.write_suite({"graders": [{"type": "exact"}]}, [task("t1", reference="a")])
        code, _, err = run_cli("eval", path, "--out", self.path("run"))
        self.assertEqual(code, 2)
        self.assertEqual(err.strip(), "evalkit: suite.json: trials: the suite names no trials file")

    def test_other_failures_exit_1(self):
        blocker = self.path("file")
        with open(blocker, "w") as f:
            f.write("x")
        code, _, err = run_cli("eval", self.suite(), "--out", blocker)
        self.assertEqual(code, 1)
        self.assertTrue(err.startswith("evalkit: error: "), err)

    def test_invalid_score_from_a_grader_exits_1(self):
        class Broken(Grader):
            type = "test_broken"
            needs_reference = False

            def grade(self, task, trial, reference):
                return [self.score(trial, "high", None)]

        registry.register(Broken)
        self.addCleanup(registry.REGISTRY.pop, Broken.type)
        path = self.write_suite({"graders": [{"type": "test_broken"}]}, [task("t1")], [trial("1", "t1", "a")])
        code, _, err = run_cli("eval", path, "--out", self.path("run"))
        self.assertEqual(code, 1)
        self.assertIn("grader test_broken produced an invalid score: value: expected number or null", err)

    def test_grader_reference_error_names_trial(self):
        path = self.write_suite({"graders": [{"type": "numeric"}]}, [task("t1", reference="ten")],
                                [trial("1", "t1", 10)])
        code, _, err = run_cli("eval", path, "--out", self.path("run"))
        self.assertEqual(code, 2)
        self.assertIn("trial 1, grader numeric: numeric needs a number as reference", err)


class LabelsTest(TempDirTest):
    def setUp(self):
        super().setUp()
        path = self.write_suite({"graders": [{"type": "exact"}]}, [task("t1", reference="a")],
                                [trial("1", "t1", "a"), trial("2", "t1", "b", attempt=2)])
        self.suite_path = path
        self.run = self.path("run")
        run_cli("eval", path, "--out", self.run)

    def scores(self):
        return [json.loads(line) for line in read(os.path.join(self.run, "scores.jsonl")).splitlines()]

    def test_import_is_idempotent_and_survives_regrading(self):
        labels = self.path("labels.jsonl")
        write_jsonl(labels, [{"trial_id": "1", "name": "helpful", "label": "pass", "passed": True, "value": 1},
                             {"trial_id": "2", "name": "helpful", "label": "fail", "passed": False, "value": 0}])
        code, out, _ = run_cli("labels", "import", self.run, labels)
        self.assertEqual(code, 0)
        self.assertIn("Imported 2 labels", out)
        run_cli("labels", "import", self.run, labels)
        human = [s for s in self.scores() if s["kind"] == "human"]
        self.assertEqual([(s["trial_id"], s["grader"], s["label"]) for s in human],
                         [("1", "human", "pass"), ("2", "human", "fail")])
        # Human labels never change the pass rate.
        report = self.read_json("run", "report.json")
        self.assertEqual(report["variants"][0]["overall"]["pass"]["pass_rate"], 0.5)
        run_cli("grade", self.run)
        self.assertEqual(len([s for s in self.scores() if s["kind"] == "human"]), 2)
        run_cli("eval", self.suite_path, "--out", self.run)  # same inputs, same run id
        self.assertEqual(len([s for s in self.scores() if s["kind"] == "human"]), 2)

    def test_relabel_replaces(self):
        labels = self.path("labels.jsonl")
        write_jsonl(labels, [{"trial_id": "1", "name": "helpful", "label": "pass"}])
        run_cli("labels", "import", self.run, labels)
        write_jsonl(labels, [{"trial_id": "1", "name": "helpful", "label": "fail"}])
        run_cli("labels", "import", self.run, labels)
        human = [s for s in self.scores() if s["kind"] == "human"]
        self.assertEqual([s["label"] for s in human], ["fail"])

    def test_bad_labels(self):
        labels = self.path("labels.jsonl")
        write_jsonl(labels, [{"trial_id": "9", "name": "helpful"}])
        code, _, err = run_cli("labels", "import", self.run, labels)
        self.assertEqual(code, 2)
        self.assertIn("labels.jsonl:1: trial_id: no trial has id '9'", err)
        write_jsonl(labels, [{"trial_id": "1"}])
        code, _, err = run_cli("labels", "import", self.run, labels)
        self.assertEqual(code, 2)
        self.assertIn("labels.jsonl:1: name: required field missing", err)
        write_jsonl(labels, [{"trial_id": "1", "name": "x", "kind": "model"}])
        code, _, err = run_cli("labels", "import", self.run, labels)
        self.assertEqual(code, 2)
        self.assertIn("labels.jsonl:1: kind: unknown field", err)


class RunsIndexTest(TempDirTest):
    def test_index_and_list(self):
        root = self.path("runs")
        for name, suite_name in (("b", "alpha"), ("a", "beta")):
            path = self.write_suite({"name": suite_name, "graders": [{"type": "exact"}]},
                                    [task("t1", reference="a")], [trial("1", "t1", "a")])
            run_cli("eval", path, "--out", os.path.join(root, name))
        os.makedirs(os.path.join(root, "not-a-run"))
        code, _, err = run_cli("runs", "list", root)
        self.assertEqual(code, 2)
        self.assertIn("no index here", err)
        code, out, _ = run_cli("runs", "index", root)
        self.assertEqual(code, 0)
        self.assertIn("Indexed 2 runs", out)
        code, out, _ = run_cli("runs", "list", root, "--json")
        runs = json.loads(out)
        self.assertEqual(sorted(r["dir"] for r in runs), ["a", "b"])
        self.assertEqual({r["suite"] for r in runs}, {"alpha", "beta"})
        self.assertEqual(runs[0]["summary"]["v"]["n_trials"], 1)
        code, out, _ = run_cli("runs", "list", root, "--suite", "alpha", "--json")
        self.assertEqual([r["dir"] for r in json.loads(out)], ["b"])
        # The index can always be rebuilt.
        self.assertEqual(run_cli("runs", "index", root)[0], 0)
        code, out, _ = run_cli("runs", "list", root)
        self.assertEqual(len(out.splitlines()), 2)

    def test_index_missing_directory(self):
        code, _, err = run_cli("runs", "index", self.path("nope"))
        self.assertEqual(code, 2)
        self.assertIn("not a directory", err)


class ArtifactStoreTest(TempDirTest):
    def test_put_get_never_rewrites(self):
        store = ArtifactStore(self.path("artifacts"))
        name = store.put(b"transcript", ".txt")
        self.assertTrue(name.startswith("artifacts/") and name.endswith(".txt"))
        self.assertEqual(store.get(name), b"transcript")
        path = store.path(name)
        os.utime(path, (1, 1))
        self.assertEqual(store.put(b"transcript", ".txt"), name)
        self.assertEqual(os.stat(path).st_mtime, 1)  # not written again
        self.assertNotEqual(store.put(b"other"), name)

    def test_path_rejects_escapes(self):
        store = ArtifactStore(self.path("artifacts"))
        for bad in ("artifacts/../x", "../x", "", "artifacts/.hidden"):
            with self.assertRaises(InputError, msg=bad):
                store.path(bad)


class DeterminismTest(TempDirTest):
    def shuffled_copy(self, seed):
        target = self.path("shuffled-%d" % seed)
        shutil.copytree(BUNDLE, target)
        rng = random.Random(seed)
        for name in ("tasks.jsonl", "trials.jsonl", "references.jsonl"):
            lines = read(os.path.join(target, name)).splitlines()
            rng.shuffle(lines)
            # Key order inside a record must not matter either.
            lines = [json.dumps(dict(reversed(list(json.loads(line).items())))) for line in lines]
            with open(os.path.join(target, name), "w") as f:
                f.write("\n".join(lines) + "\n")
        return os.path.join(target, "suite.json")

    def test_shuffled_inputs_give_identical_report(self):
        outputs = []
        for i, suite in enumerate([os.path.join(BUNDLE, "suite.json"), self.shuffled_copy(1),
                                   self.shuffled_copy(2)]):
            out = self.path("run-%d" % i)
            self.assertEqual(run_cli("eval", suite, "--out", out)[0], 0)
            outputs.append((read(os.path.join(out, "report.json"), "rb"),
                            read(os.path.join(out, "scores.jsonl"), "rb"),
                            self.read_json("run-%d" % i, "run.json")["run_id"]))
        self.assertEqual(outputs[0], outputs[1])
        self.assertEqual(outputs[0], outputs[2])

    def test_run_id(self):
        config = {"name": "s", "tasks": "a.jsonl", "graders": [{"type": "exact"}]}
        tasks = [task("t1"), task("t2")]
        trials = [trial("1", "t1", "x"), trial("2", "t2", "y")]
        rid = run_id(config, tasks, trials, [])
        self.assertRegex(rid, r"^[0-9a-f]{16}$")
        self.assertEqual(run_id(config, tasks[::-1], trials[::-1], []), rid)
        self.assertEqual(run_id(dict(config, tasks="elsewhere.jsonl"), tasks, trials, []), rid)
        self.assertNotEqual(run_id(dict(config, name="t"), tasks, trials, []), rid)
        self.assertNotEqual(run_id(config, tasks, [trial("1", "t1", "z"), trials[1]], []), rid)
        self.assertNotEqual(run_id(config, tasks, trials, [{"task_id": "t1", "status": "pending"}]), rid)


class GoldenBundleTest(TempDirTest):
    def test_bundle_gives_expected_report_through_module(self):
        out = self.path("run")
        env = dict(os.environ, PYTHONPATH=SRC, PYTHONDONTWRITEBYTECODE="1")
        proc = subprocess.run([sys.executable, "-m", "evalkit", "eval", os.path.join(BUNDLE, "suite.json"),
                               "--out", out, "--json"], cwd=self.dir, env=env,
                              stdout=subprocess.PIPE, stderr=subprocess.PIPE, universal_newlines=True,
                              timeout=60)
        self.assertEqual(proc.returncode, 0, proc.stderr)
        expected = read(os.path.join(BUNDLE, "expected_report.json"))
        self.assertEqual(read(os.path.join(out, "report.json")), expected)
        self.assertEqual(proc.stdout, expected)

    def test_bundle_numbers_by_hand(self):
        report = json.loads(read(os.path.join(BUNDLE, "expected_report.json")))
        v1 = next(v for v in report["variants"] if v["variant"] == V1)["overall"]
        # Errors of the P50 (the point) in seconds. h4: 25200, 18000, 10800, 0, 0, 0 against
        # 57600, 50400, 43200, 32400, 21600, 10800 -> four of -32400, -21600, -10800: one vote
        # split six ways, mean -27000. w5: seven of -7200 and one of -3600, mean -6750.
        # bias = (-27000 - 6750) / 2; every error is negative, so MAE is its size.
        f = v1["forecast"]
        self.assertEqual((f["bias"], f["mae"], f["n_units"]), (-16875.0, 16875.0, 2))
        # w6 and w7 are open (two pending trials each); the cancelled c1 is not in the bundle.
        self.assertEqual((v1["n_units"], v1["n_pending"], v1["n_excluded"]), (4, 4, 0))
        q50 = f["quantiles"][0]
        # w6 is already past every quantile it was given (a known miss); w7 is not (indeterminate).
        self.assertEqual((q50["name"], q50["n_units"], q50["n_indeterminate"]), ("q50", 3, 1))
        self.assertIsNone(q50["observed_pct"])  # 3 units < min_units 10
        # q50 pinball of an under-forecast is 0.5 * the miss: h4 13500, w5 3375.
        self.assertEqual(q50["pinball"], 8437.5)
        v2 = next(v for v in report["variants"] if v["variant"] == V2)["overall"]
        # v2 said nothing for h4 at 16:00 (too few comparable requests), so it has one trial less.
        self.assertEqual((v2["n_trials"], v1["n_trials"]), (17, 18))
        self.assertEqual(v2["forecast"]["bias"], -12375.0)
        compare = report["comparisons"][0]
        # Paired by trigger, h4 at 16:00 has no pair. v1 abs errors: h4 (3 * 32400 + 21600 +
        # 10800) / 5 = 25920, w5 6750 -> 16335. v2: h4 (32400 + 28800 + 25200 + 14400 + 7200) / 5
        # = 21600, w5 (7200 + 7200 + 3600 * 3 + 0 * 3) / 8 = 3150 -> 12375.
        self.assertEqual((compare["metric"], compare["mean_a"], compare["mean_b"]), ("abs_error", 16335.0, 12375.0))
        self.assertEqual((compare["wins_b"], compare["n_units"], compare["n_pairs"]), (2, 2, 13))
        horizon = {r["key"]: r["n_trials"] for r in
                   next(v for v in report["variants"] if v["variant"] == V1)["by"]["horizon"]}
        self.assertEqual(horizon, {"awaiting_approval": 3, "building": 6, "building_late": 2, "integrating": 2,
                                   "planning": 5})

    def test_bundle_validates(self):
        code, out, err = run_cli("validate", os.path.join(BUNDLE, "suite.json"))
        self.assertEqual(code, 0, err)
        self.assertIn("4 tasks, 35 trials, 35 references", out)

    def test_bundle_follows_its_wire_format(self):
        for name in ("suite.json", "tasks.jsonl", "trials.jsonl", "references.jsonl"):
            raw = read(os.path.join(BUNDLE, name), "rb")
            self.assertTrue(raw.endswith(b"\n") and not raw.endswith(b"\n\n"), name)
            for line in raw.decode("ascii").splitlines():
                record = json.loads(line)
                canonical = json.dumps(record, sort_keys=True, separators=(",", ":"), ensure_ascii=False)
                self.assertEqual(line, canonical, name)
                self.assertFalse(set("<>&") & set(line), name)


class ModuleEntryTest(TempDirTest):
    def test_version(self):
        env = dict(os.environ, PYTHONPATH=SRC, PYTHONDONTWRITEBYTECODE="1")
        proc = subprocess.run([sys.executable, "-m", "evalkit", "--version"], cwd=self.dir, env=env,
                              stdout=subprocess.PIPE, stderr=subprocess.PIPE, universal_newlines=True,
                              timeout=60)
        self.assertEqual(proc.returncode, 0, proc.stderr)
        self.assertTrue(proc.stdout.startswith("evalkit "))
