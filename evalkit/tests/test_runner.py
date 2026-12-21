"""The runner: a fresh directory per trial, the command contract, failures, order."""
from __future__ import annotations

import os
import time
from concurrent.futures import ThreadPoolExecutor

from evalkit import runner
from evalkit.store import ArtifactStore, RunDir
from tests.helpers import run_cli, task
from tests.scripts import ScriptTest

ECHO_AGENT = """
    import json, os, sys
    given = json.load(sys.stdin)
    print(json.dumps({"output": {
        "given": given,
        "env": {k: os.environ[k] for k in sorted(os.environ) if k.startswith("EVALKIT_")},
        "cwd": os.getcwd(),
        "files": sorted(os.listdir(".")),
    }}))
"""


class RunnerContractTest(ScriptTest):
    def run_agent(self, agent, tasks=None, out="run", **extra):
        suite = self.agent_suite(agent, tasks or [task("t1", input={"q": "hi"}, reference="x")], **extra)
        report = runner.run_suite(suite, self.path(out))
        return report, self.trials(self.path(out))

    def test_task_on_stdin_and_environment(self):
        _, trials = self.run_agent(ECHO_AGENT, [
            task("t1", input={"q": "hi"}, reference="secret", tags={"area": "x"})],
            trials_per_task=2)
        self.assertEqual([t["id"] for t in trials], ["t1|v|1", "t1|v|2"])
        out = trials[1]["output"]
        # The agent sees the question and tags, never the reference or the unit.
        self.assertEqual(out["given"], {"id": "t1", "input": {"q": "hi"}, "tags": {"area": "x"}})
        self.assertEqual(out["env"]["EVALKIT_TASK_ID"], "t1")
        self.assertEqual(out["env"]["EVALKIT_VARIANT"], "v")
        self.assertEqual(out["env"]["EVALKIT_ATTEMPT"], "2")
        self.assertEqual(os.path.realpath(out["env"]["EVALKIT_WORKDIR"]), os.path.realpath(out["cwd"]))

    def test_variant_env_is_set_and_expanded(self):
        _, trials = self.run_agent("""
            import json, os
            print(json.dumps({"output": os.environ["FLAG"]}))
        """, variants=[{"name": "v", "command": self.command("agent.py"),
                        "env": {"FLAG": "{suite_dir}/data"}}])
        self.assertEqual(trials[0]["output"], self.dir + "/data")

    def test_every_trial_gets_a_fresh_directory(self):
        _, trials = self.run_agent("""
            import json, os
            existed = os.path.exists("marker.txt")
            open("marker.txt", "w").write("x")
            print(json.dumps({"output": {"existed": existed, "cwd": os.getcwd()}}))
        """, trials_per_task=3)
        self.assertEqual([t["output"]["existed"] for t in trials], [False, False, False])
        cwds = {t["output"]["cwd"] for t in trials}
        self.assertEqual(len(cwds), 3)
        for cwd in cwds:
            self.assertFalse(os.path.exists(cwd), "the working directory is removed afterwards")

    def test_outcome_metrics_and_inline_transcript(self):
        report, trials = self.run_agent("""
            import json
            print(json.dumps({"output": "x", "outcome": {"rows": 3}, "metrics": {"turns": 2},
                              "transcript": "step one\\nstep two\\n"}))
        """)
        t = trials[0]
        self.assertEqual((t["output"], t["outcome"], t["metrics"]), ("x", {"rows": 3}, {"turns": 2}))
        self.assertTrue(t["transcript"].startswith("artifacts/"))
        self.assertEqual(RunDir(self.path("run")).artifacts.get(t["transcript"]), b"step one\nstep two\n")
        self.assertEqual(report["variants"][0]["overall"]["metrics"]["turns"]["sum"], 2)

    def test_transcript_given_as_a_file_in_the_workdir(self):
        _, trials = self.run_agent("""
            import json
            open("log.txt", "w").write("from a file")
            print(json.dumps({"output": "x", "transcript": "log.txt"}))
        """)
        self.assertEqual(RunDir(self.path("run")).artifacts.get(trials[0]["transcript"]), b"from a file")

    def test_a_transcript_path_outside_the_workdir_is_text(self):
        _, trials = self.run_agent("""
            import json
            print(json.dumps({"output": "x", "transcript": "../../etc/hosts"}))
        """)
        self.assertEqual(RunDir(self.path("run")).artifacts.get(trials[0]["transcript"]),
                         b"../../etc/hosts")

    def test_a_transcript_that_is_not_text_makes_an_error_trial(self):
        _, trials = self.run_agent("""
            import json
            print(json.dumps({"output": "x", "transcript": 5}))
        """)
        self.assertEqual(trials[0]["error"], "the transcript must be text or a file path")


class RunnerFailureTest(ScriptTest):
    def one_trial(self, agent, **variant):
        variants = [dict({"name": "v", "command": self.command("agent.py"), "timeout_sec": 20}, **variant)]
        suite = self.agent_suite(agent, [task("t1", reference="x")], variants=variants)
        started = time.monotonic()
        report = runner.run_suite(suite, self.path("run"))
        self.assertLess(time.monotonic() - started, 15, "the run must not hang")
        trial, = self.trials(self.path("run"))
        return trial, report

    def test_non_zero_exit(self):
        trial, report = self.one_trial("""
            import sys
            sys.stderr.write("boom\\n")
            sys.exit(3)
        """)
        self.assertEqual(trial["error"], "exited with status 3: boom")
        self.assertNotIn("output", trial)
        o = report["variants"][0]["overall"]
        self.assertEqual((o["n_errors"], o["pass"]["pass_rate"]), (1, 0.0))

    def test_timeout_kills_the_agent_and_its_children(self):
        trial, _ = self.one_trial("""
            import subprocess, sys, time
            subprocess.Popen([sys.executable, "-c", "import time; time.sleep(60)"])
            time.sleep(60)
        """, timeout_sec=0.5)
        self.assertEqual(trial["error"], "timed out after 0.5 seconds")

    def test_timeout_with_a_descendant_that_left_the_process_group(self):
        # The grandchild has its own session, so killing the agent's group does not
        # reach it, and it holds the inherited stdout open. It exits by itself after 6s.
        started = time.monotonic()
        trial, _ = self.one_trial("""
            import subprocess, sys, time
            print("partial output", flush=True)
            subprocess.Popen([sys.executable, "-c", "import time; time.sleep(6)"],
                             start_new_session=True)
            time.sleep(60)
        """, timeout_sec=0.5)
        self.assertEqual(trial["error"], "timed out after 0.5 seconds")
        self.assertLess(time.monotonic() - started, 5, "the run must not wait for the grandchild")

    def test_unparseable_stdout(self):
        trial, _ = self.one_trial('print("not json")')
        self.assertTrue(trial["error"].startswith("stdout is not JSON: "), trial["error"])

    def test_stdout_without_an_output_field(self):
        trial, _ = self.one_trial('print("{\\"answer\\": 1}")')
        self.assertEqual(trial["error"], 'stdout is not a JSON object with an "output" field')

    def test_a_result_that_breaks_the_trial_contract(self):
        trial, _ = self.one_trial("""
            import json
            print(json.dumps({"output": "x", "metrics": {"turns": "many"}}))
        """)
        self.assertEqual(trial["error"], "the result is not a valid trial: metrics.turns: expected number")
        self.assertNotIn("metrics", trial)

    def test_a_command_that_cannot_start(self):
        suite = self.agent_suite("", [task("t1", reference="x")], variants=[
            {"name": "v", "command": [self.path("no-such-program")]}])
        runner.run_suite(suite, self.path("run"))
        self.assertTrue(self.trials(self.path("run"))[0]["error"].startswith("could not start "))

    def test_one_failing_trial_does_not_stop_the_others(self):
        suite = self.agent_suite("""
            import json, os, sys
            if os.environ["EVALKIT_ATTEMPT"] == "2":
                sys.exit(1)
            print(json.dumps({"output": "x"}))
        """, [task("t1", reference="x")], trials_per_task=3)
        report = runner.run_suite(suite, self.path("run"))
        trials = self.trials(self.path("run"))
        self.assertEqual([bool(t.get("error")) for t in trials], [False, True, False])
        self.assertEqual(report["variants"][0]["overall"]["n_errors"], 1)


class RunSuiteTest(ScriptTest):
    def test_order_is_stable_with_several_jobs(self):
        # The first task is the slowest, so with 3 jobs it finishes last.
        agent = """
            import json, os, sys, time
            time.sleep(0.3 if json.load(sys.stdin)["id"] == "a" else 0)
            print(json.dumps({"output": os.environ["EVALKIT_VARIANT"]}))
        """
        tasks = [task("a", reference="x"), task("b", reference="x"), task("c", reference="x")]
        variants = [{"name": "one", "command": self.command("agent.py")},
                    {"name": "two", "command": self.command("agent.py")}]
        suite = self.agent_suite(agent, tasks, variants=variants, trials_per_task=2)
        serial = runner.run_suite(suite, self.path("serial"), jobs=1)
        parallel = runner.run_suite(suite, self.path("parallel"), jobs=3)
        ids = [t["id"] for t in self.trials(self.path("parallel"))]
        self.assertEqual(len(ids), 12)
        self.assertEqual(ids, [t["id"] for t in self.trials(self.path("serial"))])
        self.assertEqual(ids, sorted(ids))
        self.assertEqual(serial, parallel)

    def test_run_writes_a_complete_run_directory(self):
        suite = self.agent_suite('import json; print(json.dumps({"output": "x"}))',
                                 [task("t1", reference="x")])
        out = self.path("deep", "run")
        runner.run_suite(suite, out)
        for name in ("tasks.jsonl", "trials.jsonl", "references.jsonl", "scores.jsonl",
                     "report.json", "run.json"):
            self.assertTrue(os.path.isfile(os.path.join(out, name)), name)
        self.assertEqual(self.read_json("deep", "run", "run.json")["suite_dir"], self.dir)

    def test_the_same_run_twice_has_the_same_run_id(self):
        suite = self.agent_suite('import json; print(json.dumps({"output": "x"}))',
                                 [task("t1", reference="x")])
        first = runner.run_suite(suite, self.path("one"))
        second = runner.run_suite(suite, self.path("two"))
        self.assertEqual(first["run_id"], second["run_id"])

    def test_cli_run_prints_the_report(self):
        suite = self.agent_suite('import json; print(json.dumps({"output": "x"}))',
                                 [task("t1", reference="x")])
        code, out, err = run_cli("run", suite, "--out", self.path("run"))
        self.assertEqual((code, err), (0, ""))
        self.assertIn("v: 1 units, 1 trials", out)
        code, out, _ = run_cli("run", suite, "--out", self.path("run2"), "--json", "--jobs", "2")
        self.assertEqual(code, 0)
        self.assertEqual(out, self.read_text(self.path("run2", "report.json")))

    def test_a_suite_without_variants_cannot_run(self):
        suite = self.write_suite({"graders": [{"type": "exact"}]}, [task("t1", reference="x")])
        code, _, err = run_cli("run", suite, "--out", self.path("run"))
        self.assertEqual(code, 2)
        self.assertEqual(err.strip(), "evalkit: suite.json: variants: the suite names no variants to run")

    def test_a_suite_with_trials_and_variants_cannot_run(self):
        suite = self.write_suite({"graders": [{"type": "exact"}], "variants": [
            {"name": "v", "command": ["true"]}]}, [task("t1", reference="x")], trials=[])
        code, _, err = run_cli("run", suite, "--out", self.path("run"))
        self.assertEqual(code, 2)
        self.assertIn("trials: a suite either runs variants or brings its own trials", err)

    def test_jobs_must_be_positive(self):
        suite = self.agent_suite("", [task("t1", reference="x")])
        code, _, err = run_cli("run", suite, "--out", self.path("run"), "--jobs", "0")
        self.assertEqual((code, err.strip()), (2, "evalkit: --jobs: must be at least 1"))

    def test_a_task_the_graders_cannot_check_is_reported_after_the_run(self):
        suite = self.agent_suite('import json; print(json.dumps({"output": "x"}))', [task("t1")])
        code, _, err = run_cli("run", suite, "--out", self.path("run"))
        self.assertEqual(code, 2)
        self.assertIn("needs a reference", err)

    def test_suite_dir_needs_a_recorded_folder(self):
        from evalkit.suite import Suite
        suite = Suite({"name": "s", "tasks": "t", "graders": [{"type": "exact"}]}, "run.json", None)
        self.assertEqual(suite.expand("plain"), "plain")
        with self.assertRaises(Exception) as caught:
            suite.expand("{suite_dir}/x")
        self.assertIn("{suite_dir} needs the suite's folder", str(caught.exception))


class ArtifactStoreConcurrencyTest(ScriptTest):
    def test_many_threads_storing_one_blob(self):
        store = ArtifactStore(self.path("artifacts"))
        with ThreadPoolExecutor(max_workers=8) as pool:
            names = list(pool.map(lambda _: store.put(b"same bytes", ".txt"), range(64)))
        self.assertEqual(len(set(names)), 1)
        self.assertEqual(store.get(names[0]), b"same bytes")
        self.assertEqual(len(os.listdir(self.path("artifacts"))), 1, "no temporary files are left")
