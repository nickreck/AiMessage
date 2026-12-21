"""Running the suite's graders over the trials."""
from __future__ import annotations

from typing import Any, Dict, List, Optional

from evalkit import schema
from evalkit.errors import InputError
from evalkit.jsonio import rounded
from evalkit.store import ArtifactStore
from evalkit.suite import Inputs, Suite


def score_key(score: Dict[str, Any]):
    return (score["trial_id"], score["kind"], score["grader"], score["name"])


def grade(suite: Suite, inputs: Inputs, keep: List[Dict[str, Any]] = (),
          artifacts: Optional[ArtifactStore] = None) -> List[Dict[str, Any]]:
    """Grade every trial and return the scores, sorted.

    Trials with an error and trials whose reference is excluded get no
    scores. Graders that keep files (raw judge replies) need `artifacts`.
    `keep` holds scores to carry over unchanged (human labels).
    Scores are rounded as they will be stored, so a report built from these
    scores equals one rebuilt from scores.jsonl.
    """
    for grader in suite.graders:
        grader.bind(artifacts, suite.expand)
    scores = list(keep)
    for trial in inputs.trials:
        if trial.get("error"):
            continue
        reference = inputs.reference_for(trial)
        if reference is not None and reference["status"] == "excluded":
            continue
        task = inputs.task_by_id[trial["task_id"]]
        for grader in suite.graders:
            try:
                produced = grader.grade(task, trial, reference)
            except InputError as e:
                raise InputError(e.detail, field="trial %s, grader %s" % (trial["id"], grader.name))
            for score in produced:
                score = rounded(score)
                problems = schema.errors(score, schema.load_schema("score"))
                if problems:
                    raise RuntimeError("grader %s produced an invalid score: %s: %s"
                                       % (grader.name, problems[0][0], problems[0][1]))
                scores.append(score)
    return sorted(scores, key=score_key)
