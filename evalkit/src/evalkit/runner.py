"""Running the suite's agents: one fresh directory and one command per trial.

For each task x variant x attempt the runner makes an empty temporary
directory, runs the variant's command in it with the task on standard input,
and turns what the command printed into a trial. Nothing is shared between
trials, and nothing is retried: a failed attempt is a trial with an error.
"""
from __future__ import annotations

import json
import os
import shutil
import tempfile
from concurrent.futures import ThreadPoolExecutor
from typing import Any, Dict, Tuple

from evalkit import pipeline, schema
from evalkit.errors import InputError
from evalkit.jsonio import write_jsonl
from evalkit.process import run_command
from evalkit.store import TRIALS, ArtifactStore, RunDir
from evalkit.suite import Suite, load_suite, suite_inputs

DEFAULT_TIMEOUT_SEC = 300
_RESULT_KEYS = ("output", "outcome", "metrics", "transcript")


def run_suite(suite_path: str, out_dir: str, jobs: int = 1) -> Dict[str, Any]:
    """Run the suite's agents into out_dir, grade the trials and return the report."""
    if jobs < 1:
        raise InputError("must be at least 1", field="--jobs")
    suite = load_suite(suite_path)
    variants = suite.config.get("variants")
    if not variants:
        raise InputError("the suite names no variants to run", file=suite.file, field="variants")
    if "trials" in suite.config:
        raise InputError("a suite either runs variants or brings its own trials, not both",
                         file=suite.file, field="trials")
    tasks = suite_inputs(suite, require_trials=False).tasks
    run = RunDir(out_dir)
    os.makedirs(out_dir, exist_ok=True)
    attempts = range(1, suite.config.get("trials_per_task", 1) + 1)
    jobs_list = sorted(((task, variant, attempt) for task in tasks for variant in variants
                        for attempt in attempts),
                       key=lambda j: (j[0]["id"], j[1]["name"], j[2]))
    with ThreadPoolExecutor(max_workers=jobs) as pool:
        trials = list(pool.map(lambda j: run_trial(suite, j[0], j[1], j[2], run.artifacts),
                               jobs_list))
    trials_path = run.file(TRIALS)
    write_jsonl(trials_path, trials)
    # evaluate reads the trials before it writes the run's own copy back.
    return pipeline.evaluate(suite_path, out_dir, trials_path=trials_path)


def trial_id(task_id: str, variant: str, attempt: int) -> str:
    return "%s|%s|%d" % (task_id, variant, attempt)


def run_trial(suite: Suite, task: Dict[str, Any], variant: Dict[str, Any], attempt: int,
              artifacts: ArtifactStore) -> Dict[str, Any]:
    """One attempt: a trial, or a trial with `error` set when it broke."""
    trial = {"id": trial_id(task["id"], variant["name"], attempt), "task_id": task["id"],
             "variant": variant["name"], "attempt": attempt}
    workdir = tempfile.mkdtemp(prefix="evalkit-trial-")
    try:
        env = dict(os.environ)
        env.update({k: suite.expand(v) for k, v in variant.get("env", {}).items()})
        env.update({"EVALKIT_TASK_ID": task["id"], "EVALKIT_VARIANT": variant["name"],
                    "EVALKIT_ATTEMPT": str(attempt), "EVALKIT_WORKDIR": workdir})
        # The reference stays with the grader; the agent gets only the question.
        given = {"id": task["id"], "input": task["input"], "tags": task.get("tags", {})}
        result = run_command([suite.expand(a) for a in variant["command"]], json.dumps(given),
                             env, workdir, variant.get("timeout_sec", DEFAULT_TIMEOUT_SEC))
        if result.error:
            trial["error"] = result.error
            return trial
        try:
            produced = _parse(result.stdout)
            if "transcript" in produced:
                produced["transcript"] = artifacts.put(_transcript(produced["transcript"], workdir),
                                                       ".txt")
        except ValueError as e:
            trial["error"] = str(e)
            return trial
        trial.update(produced)
        problems = schema.errors(trial, schema.load_schema("trial"))
        if problems:
            return _invalid(trial, problems[0])
        return trial
    finally:
        shutil.rmtree(workdir, ignore_errors=True)


def _invalid(trial: Dict[str, Any], problem: Tuple[str, str]) -> Dict[str, Any]:
    kept = {k: trial[k] for k in ("id", "task_id", "variant", "attempt")}
    kept["error"] = "the result is not a valid trial: %s: %s" % problem
    return kept


def _parse(stdout: str) -> Dict[str, Any]:
    """The fields of a trial from what the command printed."""
    try:
        result = json.loads(stdout)
    except json.JSONDecodeError as e:
        raise ValueError("stdout is not JSON: %s" % e.msg)
    if not isinstance(result, dict) or "output" not in result:
        raise ValueError('stdout is not a JSON object with an "output" field')
    return {k: result[k] for k in _RESULT_KEYS if k in result}


def _transcript(value: Any, workdir: str) -> bytes:
    """A transcript given as text, or as the path of a file in the workdir."""
    if not isinstance(value, str):
        raise ValueError("the transcript must be text or a file path")
    root = os.path.realpath(workdir)
    path = os.path.realpath(os.path.join(root, value))
    if os.path.commonpath([root, path]) == root and os.path.isfile(path):
        with open(path, "rb") as f:
            return f.read()
    return value.encode("utf-8")
