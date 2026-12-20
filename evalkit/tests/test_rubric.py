"""The rubric grader (model-based) and judge-to-human agreement."""
from __future__ import annotations

import json
import os
import time

from evalkit import judge_agreement, pipeline
from evalkit.errors import InputError
from evalkit.graders.rubric import Rubric, combine, parse_reply
from evalkit.jsonio import sha256_hex
from evalkit.store import ArtifactStore, RunDir
from tests.helpers import run_cli, task, trial, write_jsonl
from tests.scripts import ScriptTest

# A judge that records every prompt it gets (calls/N.txt) and replies from a
# script: the Nth call (from 0) answers REPLIES[N % len(REPLIES)] verbatim.
JUDGE = """
    import json, os, sys
    os.makedirs("{calls}", exist_ok=True)
    n = len(os.listdir("{calls}"))
    open("{calls}/%d.txt" % n, "w").write(sys.stdin.read())
    replies = json.loads(sys.argv[1])
    print(replies[n % len(replies)])
"""


def reply(label, score=None, reason="because"):
    return json.dumps({"label": label, "score": score, "reason": reason})


class RubricTest(ScriptTest):
    def setUp(self):
        super().setUp()
        self.calls = self.path("calls")
        self.artifacts = ArtifactStore(self.path("artifacts"))

    def judge(self, *replies, **options):
        """A bound Rubric whose judge answers with the given raw replies in turn."""
        self.script("judge.py", JUDGE.format(calls=self.calls))
        config = {"type": "rubric",
                  "judge": dict({"command": self.command("judge.py", json.dumps(list(replies)))},
                                **options.pop("judge", {})),
                  "dimensions": options.pop("dimensions", [{"name": "clarity", "question": "Is it clear?"}])}
        config.update(options)
        grader = Rubric(config, "graders[0]")
        grader.bind(self.artifacts, lambda text: text.replace("{suite_dir}", self.dir))
        return grader

    def prompts(self):
        names = sorted(os.listdir(self.calls), key=lambda n: int(n.split(".")[0]))
        return [self.read_text(os.path.join(self.calls, n)) for n in names]

    def grade(self, grader, reference=None, **kwargs):
        t = task("t1", input={"question": "What is 2+2?"})
        return grader.grade(t, trial("a", "t1", {"answer": "four"}), reference)

    def test_pass_fail_and_unknown(self):
        for raw, expected in [
            (reply("pass", 0.9), (0.9, True, "pass")),
            (reply("fail", 0.2), (0.2, False, "fail")),
            (reply("unknown"), (None, None, "unknown")),
        ]:
            with self.subTest(raw=raw):
                s, = self.grade(self.judge(raw))
                self.assertEqual((s["value"], s["passed"], s["label"]), expected)
                self.assertEqual((s["kind"], s["name"], s["grader"]), ("model", "clarity", "rubric"))

    def test_prompt_holds_the_input_output_reference_and_question(self):
        grader = self.judge(reply("pass", 1), dimensions=[
            {"name": "clarity", "question": "Is it clear?", "scale": "0 to 1, strictly"}])
        self.grade(grader, {"status": "final", "value": "4"})
        prompt, = self.prompts()
        for part in ("What is 2+2?", '"answer": "four"', "## Reference\n\"4\"", "Is it clear?",
                     "0 to 1, strictly", '"label"'):
            self.assertIn(part, prompt)

    def test_prompt_has_no_reference_section_without_a_reference(self):
        self.grade(self.judge(reply("pass", 1)))
        self.assertNotIn("## Reference", self.prompts()[0])

    def test_a_pending_reference_gets_no_score_and_no_call(self):
        self.assertEqual(self.grade(self.judge(reply("pass", 1)), {"status": "pending"}), [])
        self.assertFalse(os.path.exists(self.calls))

    def test_one_call_per_dimension_each_with_only_its_question(self):
        grader = self.judge(reply("pass", 1), reply("fail", 0), dimensions=[
            {"name": "clarity", "question": "Is it clear?"},
            {"name": "tone", "question": "Is it polite?"}])
        scores = self.grade(grader)
        self.assertEqual([(s["name"], s["label"]) for s in scores], [("clarity", "pass"), ("tone", "fail")])
        first, second = self.prompts()
        self.assertIn("Is it clear?", first)
        self.assertNotIn("Is it polite?", first)
        self.assertIn("Is it polite?", second)
        self.assertNotIn("Is it clear?", second)

    def test_reply_wrapped_in_a_code_fence_is_read(self):
        s, = self.grade(self.judge("```json\n" + reply("pass", 0.5) + "\n```"))
        self.assertEqual((s["label"], s["value"]), ("pass", 0.5))

    def test_unreadable_replies_become_unknown_with_the_error(self):
        for raw, problem in [
            ("no json at all", "no JSON object found"),
            ("{not json}", "invalid JSON"),
            (json.dumps({"label": "maybe"}), '"label" must be one of pass, fail, unknown'),
            (json.dumps({"label": "pass", "score": 3}), '"score" must be a number from 0 to 1, or null'),
            (json.dumps({"label": "pass", "score": True}), '"score" must be a number from 0 to 1, or null'),
            (json.dumps({"label": "pass", "reason": 5}), '"reason" must be text'),
        ]:
            with self.subTest(raw=raw):
                s, = self.grade(self.judge(raw))
                self.assertEqual((s["value"], s["passed"], s["label"]), (None, None, "unknown"))
                answer, = s["detail"]["samples"]
                self.assertTrue(answer["error"].startswith("unreadable judge reply: " + problem), answer)

    def test_a_failing_judge_command_becomes_unknown(self):
        self.script("bad.py", "import sys\nsys.stderr.write('no key\\n')\nsys.exit(4)\n")
        grader = Rubric({"type": "rubric", "judge": {"command": self.command("bad.py")},
                         "dimensions": [{"name": "clarity", "question": "q"}]}, "g")
        grader.bind(self.artifacts, lambda text: text.replace("{suite_dir}", self.dir))
        s, = self.grade(grader)
        self.assertEqual((s["label"], s["passed"]), ("unknown", None))
        self.assertEqual(s["detail"]["samples"][0]["error"], "exited with status 4: no key")

    def test_a_missing_judge_program_becomes_unknown(self):
        grader = Rubric({"type": "rubric", "judge": {"command": [self.path("nope")]},
                         "dimensions": [{"name": "clarity", "question": "q"}]}, "g")
        grader.bind(self.artifacts, str)
        s, = self.grade(grader)
        self.assertTrue(s["detail"]["samples"][0]["error"].startswith("could not start "))

    def test_a_slow_judge_times_out_as_unknown(self):
        self.script("slow.py", "import time\ntime.sleep(60)\n")
        grader = Rubric({"type": "rubric", "judge": {"command": self.command("slow.py"),
                                                      "timeout_sec": 0.3},
                         "dimensions": [{"name": "clarity", "question": "q"}]}, "g")
        grader.bind(self.artifacts, lambda text: text.replace("{suite_dir}", self.dir))
        started = time.monotonic()
        s, = self.grade(grader)
        self.assertLess(time.monotonic() - started, 15)
        self.assertEqual(s["detail"]["samples"][0]["error"], "timed out after 0.3 seconds")

    def test_samples_take_the_majority_label_and_mean_score(self):
        grader = self.judge(reply("pass", 1.0), reply("fail", 0.0), reply("pass", 0.5), samples=3)
        s, = self.grade(grader)
        self.assertEqual((s["label"], s["passed"], s["value"]), ("pass", True, 0.75))
        self.assertEqual(len(self.prompts()), 3)
        self.assertEqual([a["label"] for a in s["detail"]["samples"]], ["pass", "fail", "pass"])

    def test_samples_that_tie_are_unknown(self):
        s, = self.grade(self.judge(reply("pass", 1.0), reply("fail", 0.0), samples=2))
        self.assertEqual((s["label"], s["passed"], s["value"]), ("unknown", None, None))

    def test_combine(self):
        def a(label, score=None):
            return {"label": label, "score": score}
        self.assertEqual(combine([a("unknown"), a("unknown"), a("pass", 1.0)]), ("unknown", None))
        self.assertEqual(combine([a("pass"), a("pass"), a("fail", 0.0)]), ("pass", None))
        self.assertEqual(combine([a("fail", 0.25)]), ("fail", 0.25))

    def test_every_score_records_the_judge_and_the_prompt_hash(self):
        grader = self.judge(reply("pass", 1), judge={"model": "small-judge"})
        s, = self.grade(grader)
        prompt, = self.prompts()
        self.assertEqual(s["judge"], {"command": grader.command, "model": "small-judge",
                                      "prompt_sha256": sha256_hex(prompt)})
        self.assertIn("{suite_dir}/judge.py", s["judge"]["command"])

    def test_the_model_name_reaches_the_judge_command(self):
        self.script("env.py", """
            import json, os
            print(json.dumps({"label": "pass", "reason": os.environ.get("EVALKIT_JUDGE_MODEL")}))
        """)
        grader = Rubric({"type": "rubric", "judge": {"command": self.command("env.py"), "model": "m1"},
                         "dimensions": [{"name": "clarity", "question": "q"}]}, "g")
        grader.bind(self.artifacts, lambda text: text.replace("{suite_dir}", self.dir))
        s, = self.grade(grader)
        self.assertEqual(s["detail"]["samples"][0]["reason"], "m1")

    def test_raw_replies_are_kept_in_the_artifact_store(self):
        raw = "Sure!\n" + reply("fail", 0.1, "off topic")
        s, = self.grade(self.judge(raw))
        stored = self.artifacts.get(s["detail"]["samples"][0]["raw"])
        self.assertEqual(stored.decode("utf-8").strip(), raw)

    def test_raw_replies_of_failed_calls_are_kept_too(self):
        s, = self.grade(self.judge("garbage"))
        self.assertEqual(self.artifacts.get(s["detail"]["samples"][0]["raw"]).strip(), b"garbage")

    def test_grading_needs_an_artifact_store(self):
        grader = Rubric({"type": "rubric", "judge": {"command": ["true"]},
                         "dimensions": [{"name": "clarity", "question": "q"}]}, "g")
        with self.assertRaises(RuntimeError):
            self.grade(grader)

    def test_produces_names_the_dimensions(self):
        grader = self.judge(reply("pass", 1), dimensions=[{"name": "a", "question": "q"}, {"name": "b", "question": "q"}])
        self.assertTrue(grader.produces("a") and grader.produces("b"))
        self.assertFalse(grader.produces("rubric"))

    def test_parse_reply_allows_a_null_score_and_a_missing_reason(self):
        self.assertEqual(parse_reply('{"label": "pass", "score": null}'),
                         {"label": "pass", "score": None, "reason": ""})


class RubricOptionsTest(ScriptTest):
    def build(self, **changes):
        config = {"type": "rubric", "judge": {"command": ["judge"]},
                  "dimensions": [{"name": "a", "question": "q"}]}
        config.update(changes)
        return Rubric(config, "graders[1]")

    def assertRejected(self, field, message, **changes):
        with self.assertRaises(InputError) as caught:
            self.build(**changes)
        self.assertEqual((caught.exception.field, caught.exception.detail), (field, message))

    def test_valid_options(self):
        grader = self.build(samples=3, judge={"command": ["judge", "-x"], "model": "m", "timeout_sec": 5})
        self.assertEqual((grader.samples, grader.timeout_sec, grader.model), (3, 5, "m"))

    def test_rejected_options(self):
        self.assertRejected("graders[1].judge.command", "expected a non-empty list of strings",
                            judge={"command": []})
        self.assertRejected("graders[1].judge.command", "expected a non-empty list of strings",
                            judge={"command": "judge"})
        self.assertRejected("graders[1].judge.cmd", "unknown option", judge={"command": ["j"], "cmd": 1})
        self.assertRejected("graders[1].judge.timeout_sec", "expected a number above 0",
                            judge={"command": ["j"], "timeout_sec": 0})
        self.assertRejected("graders[1].judge.model", "expected string", judge={"command": ["j"], "model": 3})
        self.assertRejected("graders[1].samples", "must be at least 1", samples=0)
        self.assertRejected("graders[1].dimensions", "needs at least one dimension", dimensions=[])
        self.assertRejected("graders[1].dimensions[0].question", "expected a non-empty string",
                            dimensions=[{"name": "a"}])
        self.assertRejected("graders[1].dimensions[1].name", "two dimensions are named 'a'",
                            dimensions=[{"name": "a", "question": "q"}, {"name": "a", "question": "q"}])

    def test_a_missing_judge_names_the_option(self):
        config = {"type": "rubric", "dimensions": [{"name": "a", "question": "q"}]}
        with self.assertRaises(InputError) as caught:
            Rubric(config, "graders[1]")
        self.assertEqual(caught.exception.field, "graders[1].judge")


class RubricSuiteTest(ScriptTest):
    """The rubric inside a whole evaluation: scores, report, pass rule and rebuild."""

    def suite(self, replies, **report):
        self.script("judge.py", JUDGE.format(calls=self.path("calls")))
        trials = [trial("a%d" % i, "t%d" % i, {"answer": "x"}) for i in range(1, 5)]
        return self.write_suite({
            "graders": [{"type": "rubric", "judge": {"command": self.command(
                "judge.py", json.dumps(replies))}, "dimensions": [{"name": "clarity", "question": "q"}]}],
            "report": dict({"min_units": 1}, **report)},
            [task("t%d" % i) for i in range(1, 5)], trials)

    REPLIES = [reply("pass", 1.0), reply("fail", 0.0), reply("unknown"), "garbage"]

    def test_report_counts_pass_fail_and_unknown(self):
        report = pipeline.evaluate(self.suite(self.REPLIES), self.path("run"))
        o = report["variants"][0]["overall"]
        self.assertEqual(o["rubric"]["clarity"], {"pass": 1, "fail": 1, "unknown": 2, "mean": 0.5, "n_units": 2})
        self.assertEqual(o["n_unknown"], 2)
        self.assertEqual(o["pass"]["pass_rate"], 0.5)
        self.assertEqual(o["pass"]["n_trials"], 2, "unknown answers have no verdict")
        self.assertIn("v: the judge answered unknown 2 times; those count as neither pass nor fail.",
                      report["notes"])

    def test_scores_are_stored_with_the_judge_and_replies(self):
        pipeline.evaluate(self.suite(self.REPLIES), self.path("run"))
        scores = RunDir(self.path("run")).read_scores()
        self.assertEqual([s["label"] for s in scores], ["pass", "fail", "unknown", "unknown"])
        for s in scores:
            self.assertEqual(s["judge"]["command"][-1], json.dumps(self.REPLIES))
            self.assertEqual(len(s["judge"]["prompt_sha256"]), 64)
            self.assertTrue(os.path.isfile(os.path.join(self.path("run"), s["detail"]["samples"][0]["raw"])))

    def test_regrading_a_run_directory_calls_the_judge_again_and_report_does_not(self):
        pipeline.evaluate(self.suite(self.REPLIES), self.path("run"))
        calls = lambda: len(os.listdir(self.path("calls")))
        self.assertEqual(calls(), 4)
        run_cli("report", self.path("run"))
        self.assertEqual(calls(), 4)
        code, _, err = run_cli("grade", self.path("run"))
        self.assertEqual((code, err), (0, ""))
        self.assertEqual(calls(), 8)

    def test_the_same_inputs_give_the_same_scores_and_report(self):
        pipeline.evaluate(self.suite(self.REPLIES), self.path("one"))
        pipeline.evaluate(self.suite(self.REPLIES), self.path("two"))
        for name in ("scores.jsonl", "report.json"):
            self.assertEqual(self.read_text(self.path("one", name)),
                             self.read_text(self.path("two", name)), name)


class JudgeAgreementTest(ScriptTest):
    def run_dir(self, pairs):
        """A run directory holding model verdicts and human labels (True, False or None=unknown)."""
        run = RunDir(self.path("run"))
        os.makedirs(run.path)
        run.write_run({"run_id": "r", "suite": {"name": "s"}})
        scores = []
        for i, (model, human) in enumerate(pairs, start=1):
            tid = "t%02d" % i
            scores.append({"trial_id": tid, "grader": "rubric", "kind": "model", "name": "q",
                           "value": None, "passed": model, "label": {True: "pass", False: "fail", None: "unknown"}[model],
                           "detail": {}})
            scores.append({"trial_id": tid, "grader": "human", "kind": "human", "name": "q",
                           "value": None, "passed": human, "detail": {}})
        run.write_scores(scores)
        return run.path

    def test_agreement_and_kappa_on_a_hand_table(self):
        # 9 pairs with a verdict from both: 7 agree (77.78%). The judge says pass on
        # 5, the human on 5, so chance agreement is (5/9)^2 + (4/9)^2 = 41/81 and
        # kappa = (63/81 - 41/81) / (1 - 41/81) = 22/40 = 0.55.
        pairs = [(True, True), (True, True), (True, True), (True, False), (False, False),
                 (False, False), (False, True), (True, True), (False, False), (None, True)]
        result = judge_agreement.judge_agreement(self.run_dir(pairs))
        self.assertEqual(result, {"dimensions": [
            {"name": "q", "n": 9, "agreement_pct": 77.777778, "kappa": 0.55, "n_unknown": 1}]})

    def test_perfect_and_opposite_agreement(self):
        self.assertEqual(judge_agreement.cohen_kappa([(True, True), (False, False)]), 1.0)
        self.assertEqual(judge_agreement.cohen_kappa([(True, False), (False, True)]), -1.0)

    def test_kappa_is_undefined_when_both_always_agree_on_one_answer(self):
        self.assertIsNone(judge_agreement.cohen_kappa([(True, True), (True, True)]))
        self.assertIsNone(judge_agreement.cohen_kappa([]))

    def test_a_model_score_without_a_human_label_is_left_out(self):
        run = RunDir(self.run_dir([(True, True)]))
        run.write_scores(run.read_scores()[:1])
        self.assertEqual(judge_agreement.judge_agreement(run.path), {"dimensions": []})

    def test_a_human_label_given_as_a_label_counts(self):
        path = self.run_dir([(True, True)])
        run = RunDir(path)
        scores = run.read_scores()
        scores[1].update({"passed": None, "label": "pass"})
        run.write_scores(scores)
        self.assertEqual(judge_agreement.judge_agreement(path)["dimensions"][0]["n"], 1)

    def test_not_a_run_directory(self):
        code, _, err = run_cli("judge-agreement", self.dir)
        self.assertEqual(code, 2)
        self.assertIn("not a run directory", err)

    def test_end_to_end_with_imported_labels(self):
        self.script("judge.py", JUDGE.format(calls=self.path("calls")))
        suite = self.write_suite({
            "graders": [{"type": "rubric", "judge": {"command": self.command("judge.py", json.dumps([reply("pass", 1)]))},
                         "dimensions": [{"name": "clarity", "question": "q"}]}],
            "report": {"min_units": 1}},
            [task("t%d" % i) for i in range(1, 5)],
            [trial("a%d" % i, "t%d" % i, "x") for i in range(1, 5)])
        out = self.path("run")
        pipeline.evaluate(suite, out)
        write_jsonl(self.path("labels.jsonl"), [
            {"trial_id": "a1", "name": "clarity", "passed": True},
            {"trial_id": "a2", "name": "clarity", "passed": True},
            {"trial_id": "a3", "name": "clarity", "passed": False},
            {"trial_id": "a4", "name": "clarity", "label": "fail"}])
        self.assertEqual(run_cli("labels", "import", out, self.path("labels.jsonl"))[0], 0)
        code, text, _ = run_cli("judge-agreement", out)
        self.assertEqual(code, 0)
        self.assertEqual(text, "clarity: the judge and the human agreed on 50.0% of 4 trials (kappa 0.00).\n")
        code, text, _ = run_cli("judge-agreement", out, "--json")
        self.assertEqual(json.loads(text), {"dimensions": [
            {"name": "clarity", "n": 4, "agreement_pct": 50.0, "kappa": 0.0, "n_unknown": 0}]})
