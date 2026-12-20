"""Importing human labels as scores of kind human."""
from __future__ import annotations

import os
from typing import Any, Dict

from evalkit import schema
from evalkit.aggregate import build_report
from evalkit.errors import InputError
from evalkit.grading import score_key
from evalkit.jsonio import read_jsonl
from evalkit.pipeline import load_run, read_checked_scores


def import_labels(run_path: str, labels_path: str) -> int:
    """Add the labels in labels_path to the run's scores and rebuild the report.

    A label replaces an earlier human score for the same trial, grader and
    name, so importing the same file twice changes nothing. Returns the
    number of distinct labels imported.
    """
    run, info, suite, inputs = load_run(run_path)
    trial_ids = {t["id"] for t in inputs.trials}
    name = os.path.basename(labels_path)
    labels: Dict[Any, Dict[str, Any]] = {}
    for line, label in read_jsonl(labels_path):
        schema.check(label, "label", file=name, line=line)
        if label["trial_id"] not in trial_ids:
            raise InputError("no trial has id %r" % label["trial_id"], file=name, line=line,
                             field="trial_id")
        score = {
            "trial_id": label["trial_id"],
            "grader": label.get("grader", "human"),
            "kind": "human",
            "name": label["name"],
            "value": label.get("value"),
            "passed": label.get("passed"),
            "detail": label.get("detail", {}),
        }
        if label.get("label") is not None:
            score["label"] = label["label"]
        labels[score_key(score)] = score
    scores = {score_key(s): s for s in read_checked_scores(run, inputs)}
    scores.update(labels)
    merged = [scores[k] for k in sorted(scores)]
    run.write_scores(merged)
    run.write_report(build_report(suite, inputs, merged, info["run_id"]))
    return len(labels)
