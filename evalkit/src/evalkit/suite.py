"""Loading and checking a suite and its input files."""
from __future__ import annotations

import copy
import os
from typing import Any, Dict, List, Optional, Tuple

from evalkit import graders as grader_registry
from evalkit import schema
from evalkit.errors import InputError
from evalkit.graders.base import Grader
from evalkit.jsonio import read_json, read_jsonl
from evalkit.references import ReferenceIndex

SUITE_DIR = "{suite_dir}"

REPORT_DEFAULTS: Dict[str, Any] = {
    "min_units": 10,
    "pct_floor": 0,
    "segments": [],
    "k": [1],
    "where": {},
    "pair_by": None,
    "compare": [],
    "compare_metrics": [],
}


class Suite:
    """A checked suite configuration with defaults filled in.

    `config` is the configuration as written (what the run id hashes);
    `report` and `pass_rule` hold it with defaults applied.
    """

    def __init__(self, config: Dict[str, Any], file: str, base_dir: Optional[str]):
        schema.check(config, "suite", file=file)
        self.config = config
        self.file = file
        self.base_dir = base_dir
        self.name = config["name"]
        self.graders: List[Grader] = grader_registry.build(config["graders"], file)
        self.pass_rule = {"mode": "all", "threshold": None, "weights": {}}
        self.pass_rule.update(config.get("pass", {}))
        self.report = copy.deepcopy(REPORT_DEFAULTS)
        self.report.update(copy.deepcopy(config.get("report", {})))
        for metric in self.report["compare_metrics"]:
            metric.setdefault("source", "score")
            if metric["source"] == "pass":
                metric.setdefault("name", "pass")
        self._check_pass_rule()
        self._check_compare_metrics()

    def _check_pass_rule(self) -> None:
        rule = self.pass_rule
        if rule["mode"] == "weighted" and rule["threshold"] is None:
            raise InputError("weighted mode needs a threshold", file=self.file, field="pass.threshold")
        names = {g.name for g in self.graders}
        for key in sorted(rule["weights"]):
            if key not in names:
                raise InputError("no grader is named %r" % key, file=self.file,
                                 field="pass.weights.%s" % key)

    def _check_compare_metrics(self) -> None:
        for i, metric in enumerate(self.report["compare_metrics"]):
            field = "report.compare_metrics[%d]" % i
            if "name" not in metric:
                raise InputError("required field missing", file=self.file, field=field + ".name")
            if metric["source"] == "score" and not any(g.produces(metric["name"]) for g in self.graders):
                raise InputError("no grader produces a score named %r" % metric["name"],
                                 file=self.file, field=field + ".name")
            if metric["source"] == "pass" and self.pass_rule["mode"] == "none":
                raise InputError("pass comparisons need a pass mode other than none",
                                 file=self.file, field=field + ".source")

    def path(self, key: str) -> Optional[str]:
        """Absolute path of an input file named in the suite, or None."""
        if key not in self.config:
            return None
        return os.path.join(self.base_dir or "", self.config[key])

    def expand(self, text: str) -> str:
        """Replace {suite_dir} (the folder holding suite.json) in a command line."""
        if SUITE_DIR not in text:
            return text
        if self.base_dir is None:
            raise InputError("%s needs the suite's folder, which this run does not record" % SUITE_DIR,
                             file=self.file)
        return text.replace(SUITE_DIR, self.base_dir)

    def has_kind(self, kind: str) -> bool:
        return any(g.kind == kind for g in self.graders)


def load_suite(path: str) -> Suite:
    config = read_json(path)
    if not isinstance(config, dict):
        raise InputError("expected an object", file=os.path.basename(path))
    return Suite(config, os.path.basename(path), os.path.dirname(os.path.abspath(path)))


class Inputs:
    """The tasks, trials and references of one evaluation, checked."""

    def __init__(self, tasks: List[Dict[str, Any]], trials: List[Dict[str, Any]],
                 references: List[Dict[str, Any]]):
        self.tasks = sorted(tasks, key=lambda t: t["id"])
        self.trials = sorted(trials, key=lambda t: t["id"])
        self.references = sorted(references, key=_reference_key)
        self.task_by_id = {t["id"]: t for t in self.tasks}
        self.reference_index = ReferenceIndex(self.references)

    def reference_for(self, trial: Dict[str, Any]) -> Optional[Dict[str, Any]]:
        return self.reference_index.resolve(self.task_by_id[trial["task_id"]], trial)

    def unit_of(self, trial: Dict[str, Any]) -> str:
        task = self.task_by_id[trial["task_id"]]
        return task.get("unit", task["id"])


def _reference_key(ref: Dict[str, Any]) -> Tuple[str, str]:
    return ("trial", ref["trial_id"]) if "trial_id" in ref else ("task", ref["task_id"])


def _read_records(path: str, kind: str) -> List[Tuple[int, Dict[str, Any]]]:
    name = os.path.basename(path)
    rows = read_jsonl(path)
    for line, record in rows:
        schema.check(record, kind, file=name, line=line)
    return rows


def _unique(rows: List[Tuple[int, Dict[str, Any]]], file: str) -> None:
    seen = set()
    for line, record in rows:
        if record["id"] in seen:
            raise InputError("duplicate id %r" % record["id"], file=file, line=line, field="id")
        seen.add(record["id"])


def suite_inputs(suite: Suite, trials_path: Optional[str] = None,
                 require_trials: bool = True) -> Inputs:
    """Read and check the input files the suite names.

    trials_path overrides the suite's `trials` (the runner passes the trials
    it produced). Without require_trials a suite with no trials file gives
    inputs with no trials.
    """
    trials_path = trials_path or suite.path("trials")
    if trials_path is None and require_trials:
        raise InputError("the suite names no trials file", file=suite.file, field="trials")
    return load_inputs(suite, suite.path("tasks"), trials_path, suite.path("references"))


def load_inputs(suite: Suite, tasks_path: str, trials_path: Optional[str],
                refs_path: Optional[str]) -> Inputs:
    """Read tasks, trials (optional) and references (optional) and check them
    together."""
    task_rows = _read_records(tasks_path, "task")
    trial_rows = _read_records(trials_path, "trial") if trials_path else []
    ref_rows = _read_records(refs_path, "reference") if refs_path else []
    tasks_file = os.path.basename(tasks_path)
    trials_file = os.path.basename(trials_path) if trials_path else ""
    _unique(task_rows, tasks_file)
    _unique(trial_rows, trials_file)
    task_ids = {t["id"] for _, t in task_rows}
    trial_ids = {t["id"] for _, t in trial_rows}
    if refs_path:
        _check_references(ref_rows, os.path.basename(refs_path), task_ids, trial_ids)
    inputs = Inputs([t for _, t in task_rows], [t for _, t in trial_rows], [r for _, r in ref_rows])
    _check_trials(suite, inputs, trial_rows, trials_file, task_ids)
    return inputs


def _check_references(rows, file: str, task_ids, trial_ids) -> None:
    seen = set()
    for line, ref in rows:
        if ("task_id" in ref) == ("trial_id" in ref):
            raise InputError("set exactly one of task_id and trial_id", file=file, line=line,
                             field="task_id")
        if "trial_id" in ref and ref["trial_id"] not in trial_ids:
            raise InputError("no trial has id %r" % ref["trial_id"], file=file, line=line,
                             field="trial_id")
        if "task_id" in ref and ref["task_id"] not in task_ids:
            raise InputError("no task has id %r" % ref["task_id"], file=file, line=line,
                             field="task_id")
        if ref["status"] == "final" and "value" not in ref:
            raise InputError("a final reference needs a value", file=file, line=line, field="value")
        key = _reference_key(ref)
        if key in seen:
            raise InputError("a second reference for %s %r" % key, file=file, line=line,
                             field=key[0] + "_id")
        seen.add(key)


def _check_trials(suite: Suite, inputs: Inputs, rows, file: str, task_ids) -> None:
    variants = set()
    for line, trial in rows:
        variants.add(trial["variant"])
        if trial["task_id"] not in task_ids:
            raise InputError("no task has id %r" % trial["task_id"], file=file, line=line,
                             field="task_id")
        if "output" not in trial and not trial.get("error"):
            raise InputError("a trial needs an output or an error", file=file, line=line,
                             field="output")
        for grader in suite.graders:
            problem = grader.check_trial(trial)
            if problem:
                raise InputError(problem, file=file, line=line, field="output")
            if (grader.needs_reference and not trial.get("error") and
                    inputs.reference_for(trial) is None):
                raise InputError("grader %r needs a reference and this trial has none" % grader.name,
                                 file=file, line=line, field="task_id")
    if not rows:
        # Nothing to run against yet: compare against the configured variants.
        variants = {v["name"] for v in suite.config.get("variants", [])}
    for i, pair in enumerate(suite.report["compare"]):
        for name in pair:
            if name not in variants:
                raise InputError("no trial or variant is named %r" % name, file=suite.file,
                                 field="report.compare[%d]" % i)
    for i, metric in enumerate(suite.report["compare_metrics"]):
        if rows and metric["source"] == "metric" and not any(
                metric["name"] in (t.get("metrics") or {}) for _, t in rows):
            raise InputError("no trial has a metric named %r" % metric["name"],
                             file=suite.file, field="report.compare_metrics[%d].name" % i)
