"""Checks on what a trial did rather than what it said."""
from __future__ import annotations

from typing import Any, Dict

from evalkit.errors import InputError
from evalkit.graders.base import MISSING, Grader, final_value, get_path


class MetricThreshold(Grader):
    """Passes when a trial metric is within bounds.

    Options: metric (a key of the trial's metrics), max and/or min
    (inclusive). A trial without the metric fails.
    """

    type = "metric_threshold"
    needs_reference = False

    def __init__(self, config: Dict[str, Any], where: str):
        super().__init__(config, where)
        self.metric = self.option("metric", kinds=(str,))
        self.max = self.option("max", None, (int, float))
        self.min = self.option("min", None, (int, float))
        if self.max is None and self.min is None:
            raise InputError("set max, min or both", field=where)

    def grade(self, task, trial, reference):
        value = (trial.get("metrics") or {}).get(self.metric)
        if value is None:
            return [self.verdict(trial, False, {"error": "trial has no metric %s" % self.metric})]
        ok = ((self.max is None or value <= self.max) and
              (self.min is None or value >= self.min))
        detail = {"metric": self.metric, "actual": value}
        if self.max is not None:
            detail["max"] = self.max
        if self.min is not None:
            detail["min"] = self.min
        return [self.verdict(trial, ok, detail)]


class OutcomeEquals(Grader):
    """Passes when the trial's outcome (the final state of the environment,
    not what the agent said) equals the reference.

    Options: field (dotted path into the outcome), reference_field.
    """

    type = "outcome_equals"

    def __init__(self, config: Dict[str, Any], where: str):
        super().__init__(config, where)
        self.field = self.option("field", None, (str,))
        self.reference_field = self.option("reference_field", None, (str,))

    def grade(self, task, trial, reference):
        expected = get_path(final_value(reference), self.reference_field)
        if expected is MISSING:
            return []
        got = get_path(trial["outcome"], self.field) if "outcome" in trial else MISSING
        if got is MISSING:
            return [self.verdict(trial, False, {"error": "trial has no outcome %s" % (self.field or "(outcome)")})]
        return [self.verdict(trial, got == expected, {"expected": expected, "got": got})]
