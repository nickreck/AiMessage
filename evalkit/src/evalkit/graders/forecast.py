"""Scores a numeric forecast against the actual value once it is known."""
from __future__ import annotations

import re
from typing import Any, Dict, List, Optional

from evalkit.errors import InputError
from evalkit.graders.base import Grader, is_number

# Scores this grader emits besides the per-quantile ones.
POINT_SCORES = ("error", "abs_error", "ratio", "interval_hit")
_QUANTILE_SCORE = re.compile(r"^q\d+_(hit|pinball)$")
_P_TOLERANCE = 1e-9


def quantile_name(p: float) -> str:
    """q50 for p = 0.5; callers check first that p * 100 is whole."""
    return "q%d" % round(p * 100)


def _percent_is_whole(p: float) -> bool:
    return abs(p * 100 - round(p * 100)) < _P_TOLERANCE * 100


class Forecast(Grader):
    """Scores an output {point?, low?, high?, quantiles?[{p, value}]}.

    With a final reference (the actual, a number):
      error = predicted - actual (positive: predicted too high), abs_error,
      ratio = predicted / actual (only when both are above zero), where
      predicted is `point`, or else the 0.5 quantile (detail.point_source);
      interval_hit = 1 when low <= actual <= high (detail: low, high, width);
      per quantile p: q<P>_hit = 1 when actual <= value, q<P>_pinball =
      the pinball (quantile) loss.
    With a pending reference carrying lower_bound: q<P>_hit = 0 when the
    bound already exceeds the quantile's value (a known miss, detail.known_miss);
    nothing else. Otherwise nothing. No score has a pass verdict.
    """

    type = "forecast"

    def produces(self, score_name: str) -> bool:
        return score_name in POINT_SCORES or bool(_QUANTILE_SCORE.match(score_name))

    def check_trial(self, trial: Dict[str, Any]) -> Optional[str]:
        if trial.get("error"):
            return None
        output = trial.get("output")
        if not isinstance(output, dict):
            return "forecast output must be an object"
        for key in ("point", "low", "high"):
            if output.get(key) is not None and not is_number(output[key]):
                return "forecast output %s must be a number" % key
        if output.get("low") is not None and output.get("high") is not None and output["low"] > output["high"]:
            return "forecast output low must not exceed high"
        quantiles = output.get("quantiles") or []
        if not isinstance(quantiles, list):
            return "forecast output quantiles must be a list"
        seen = set()
        for q in quantiles:
            if not (isinstance(q, dict) and is_number(q.get("p")) and is_number(q.get("value"))):
                return "each quantile needs numbers p and value"
            if not 0 < q["p"] < 1:
                return "quantile p must be between 0 and 1"
            if not _percent_is_whole(q["p"]):
                return "quantile p must be a whole percent (0.85, not 0.855)"
            name = quantile_name(q["p"])
            if name in seen:
                return "quantile %s appears twice" % name
            seen.add(name)
        return None

    def grade(self, task, trial, reference):
        if reference is None:
            return []
        output = trial["output"]
        quantiles = sorted(output.get("quantiles") or [], key=lambda q: q["p"])
        status = reference["status"]
        if status == "final":
            actual = reference.get("value")
            if not is_number(actual):
                raise InputError("forecast needs a number as final reference value")
            return self._final(trial, output, quantiles, actual)
        if status == "pending" and is_number(reference.get("lower_bound")):
            bound = reference["lower_bound"]
            return [self.score(trial, 0.0, None, {"p": q["p"], "value": q["value"],
                                                  "known_miss": True, "lower_bound": bound},
                               name=quantile_name(q["p"]) + "_hit")
                    for q in quantiles if bound > q["value"]]
        return []

    def _final(self, trial, output, quantiles, actual) -> List[Dict[str, Any]]:
        out = []
        predicted, source = output.get("point"), "point"
        if predicted is None:
            median = [q for q in quantiles if abs(q["p"] - 0.5) < _P_TOLERANCE]
            predicted, source = (median[0]["value"], "p50") if median else (None, None)
        if predicted is not None:
            detail = {"predicted": predicted, "actual": actual, "point_source": source}
            error = predicted - actual
            out.append(self.score(trial, error, None, detail, name="error"))
            out.append(self.score(trial, abs(error), None, detail, name="abs_error"))
            if predicted > 0 and actual > 0:
                out.append(self.score(trial, predicted / actual, None, detail, name="ratio"))
        low, high = output.get("low"), output.get("high")
        if low is not None and high is not None:
            hit = low <= actual <= high
            out.append(self.score(trial, 1.0 if hit else 0.0, None,
                                  {"low": low, "high": high, "width": high - low, "actual": actual},
                                  name="interval_hit"))
        for q in quantiles:
            p, value = q["p"], q["value"]
            name = quantile_name(p)
            detail = {"p": p, "value": value, "actual": actual}
            out.append(self.score(trial, 1.0 if actual <= value else 0.0, None, detail,
                                  name=name + "_hit"))
            loss = p * (actual - value) if actual >= value else (1 - p) * (value - actual)
            out.append(self.score(trial, loss, None, detail, name=name + "_pinball"))
        return out
