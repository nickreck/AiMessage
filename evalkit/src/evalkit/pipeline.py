"""The evaluation steps the CLI runs: evaluate, re-grade, rebuild a report."""
from __future__ import annotations

import os
from typing import Any, Dict, List, Optional, Tuple

from evalkit import __version__, schema
from evalkit.aggregate import build_report
from evalkit.errors import InputError
from evalkit.grading import grade
from evalkit.jsonio import read_jsonl, records_digest
from evalkit.store import REFERENCES, SCORES, TASKS, TRIALS, RunDir, run_id
from evalkit.suite import Inputs, Suite, load_inputs, load_suite, suite_inputs


def _human(scores: List[Dict[str, Any]]) -> List[Dict[str, Any]]:
    return [s for s in scores if s["kind"] == "human"]


def evaluate(suite_path: str, out_dir: str, trials_path: Optional[str] = None) -> Dict[str, Any]:
    """Grade the suite's trials (or trials_path) into out_dir; return the report."""
    suite = load_suite(suite_path)
    return evaluate_inputs(suite, suite_inputs(suite, trials_path), out_dir)


def evaluate_inputs(suite: Suite, inputs: Inputs, out_dir: str) -> Dict[str, Any]:
    """Write the run directory: inputs, scores, report and run.json.

    Human labels already in out_dir are kept when the run id is unchanged.
    """
    rid = run_id(suite.config, inputs.tasks, inputs.trials, inputs.references)
    run = RunDir(out_dir)
    keep = []
    if run.exists() and run.read_run().get("run_id") == rid:
        keep = _human(run.read_scores())
    run.write_inputs(inputs.tasks, inputs.trials, inputs.references)
    scores = grade(suite, inputs, keep, run.artifacts)
    run.write_scores(scores)
    run.write_run({
        "run_id": rid,
        "suite": suite.config,
        "suite_dir": suite.base_dir,
        "evalkit_version": __version__,
        "inputs": {
            TASKS: records_digest(inputs.tasks),
            TRIALS: records_digest(inputs.trials),
            REFERENCES: records_digest(inputs.references),
        },
    })
    report = build_report(suite, inputs, scores, rid)
    run.write_report(report)
    return report


def load_run(path: str) -> Tuple[RunDir, Dict[str, Any], Suite, Inputs]:
    """Open a run directory: its run.json, suite and inputs."""
    run = RunDir(path)
    info = run.read_run()
    suite = Suite(info["suite"], os.path.join(path, "run.json"), info.get("suite_dir"))
    inputs = load_inputs(suite, run.file(TASKS), run.file(TRIALS), run.file(REFERENCES))
    return run, info, suite, inputs


def read_checked_scores(run: RunDir, inputs: Inputs) -> List[Dict[str, Any]]:
    """scores.jsonl, each line checked against the score schema."""
    path = run.file(SCORES)
    if not os.path.exists(path):
        return []
    trial_ids = {t["id"] for t in inputs.trials}
    scores = []
    for line, score in read_jsonl(path):
        schema.check(score, "score", file=SCORES, line=line)
        if score["trial_id"] not in trial_ids:
            raise InputError("no trial has id %r" % score["trial_id"], file=SCORES, line=line,
                             field="trial_id")
        scores.append(score)
    return scores


def grade_dir(path: str) -> Dict[str, Any]:
    """Re-grade a run directory (keeping human labels) and rebuild its report."""
    run, info, suite, inputs = load_run(path)
    scores = grade(suite, inputs, _human(read_checked_scores(run, inputs)), run.artifacts)
    run.write_scores(scores)
    report = build_report(suite, inputs, scores, info["run_id"])
    run.write_report(report)
    return report


def report_dir(path: str) -> Dict[str, Any]:
    """Rebuild report.json from the stored scores, without grading."""
    run, info, suite, inputs = load_run(path)
    report = build_report(suite, inputs, read_checked_scores(run, inputs), info["run_id"])
    run.write_report(report)
    return report
