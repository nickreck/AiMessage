"""Builds the report from tasks, trials, references and scores.

Everything here is deterministic: trials are visited in id order, sums use
math.fsum, and nothing reads the clock or a random source. Every unit (a
task's `unit`, default its id) weighs 1 within a metric, split equally over
its trials that enter that metric.
"""
from __future__ import annotations

import math
from collections import defaultdict
from typing import Any, Dict, List, Optional, Sequence, Tuple

from evalkit.graders.forecast import Forecast, quantile_name
from evalkit.stats import sign_test, unit_weights, weighted_mean, weighted_quantile, wilson
from evalkit.suite import Inputs, Suite

REPORT_SCHEMA_VERSION = 1
_TIE = 1e-12

Entries = List[Tuple[str, float]]  # (unit, value)


def _mean(entries: Entries) -> Optional[float]:
    return weighted_mean(unit_weights(entries))


def _quantile(entries: Entries, q: float) -> Optional[float]:
    """A quantile over trials, each unit's weight of 1 split across its
    trials. This is not a quantile of unit means (unlike _mean, which is the
    mean of unit means), so for a unit with several trials a median can land
    on one of its trials' values rather than on its mean. Used for median,
    p85 and mdape_pct."""
    return weighted_quantile(unit_weights(entries), q)


def _units(entries: Entries) -> int:
    return len({unit for unit, _ in entries})


def _count(n: int, one: str, many: str) -> str:
    return "%d %s" % (n, one if n == 1 else many)


def _describe(entries: Entries) -> Dict[str, Any]:
    """mean is the mean of unit means; median and p85 are quantiles over
    trials with each unit's weight split across its trials (see _quantile);
    sum and n are raw totals over the trials."""
    return {
        "mean": _mean(entries),
        "median": _quantile(entries, 0.5),
        "p85": _quantile(entries, 0.85),
        "sum": math.fsum(v for _, v in entries),
        "n": len(entries),
        "n_units": _units(entries),
    }


class _Trial:
    """A trial with what aggregation needs precomputed."""

    def __init__(self, trial: Dict[str, Any], inputs: Inputs, scores: List[Dict[str, Any]],
                 passed: Optional[bool]):
        self.raw = trial
        self.id = trial["id"]
        self.task_id = trial["task_id"]
        self.variant = trial["variant"]
        self.attempt = trial["attempt"]
        self.unit = inputs.unit_of(trial)
        self.error = bool(trial.get("error"))
        reference = inputs.reference_for(trial)
        self.status = reference["status"] if reference else None
        self.excluded = self.status == "excluded"
        self.scores = [s for s in scores if s["kind"] != "human"]
        self.by_name = {s["name"]: s for s in self.scores}
        self.passed = passed
        task_tags = inputs.task_by_id[self.task_id].get("tags") or {}
        self.tags = dict(task_tags)
        self.tags.update(trial.get("tags") or {})

    def value(self, name: str) -> Optional[float]:
        score = self.by_name.get(name)
        return None if score is None else score.get("value")


def _passed(suite: Suite, trial: Dict[str, Any], scores: List[Dict[str, Any]]) -> Optional[bool]:
    """The trial's pass verdict: None when it has none.

    A trial with an error fails. Only scores whose `passed` is not null take
    part (an "unknown" judge answer has none); human labels never do.
    """
    mode = suite.pass_rule["mode"]
    if mode == "none":
        return None
    if trial.get("error"):
        return False
    verdicts = [s for s in scores if s["kind"] != "human" and s.get("passed") is not None]
    if not verdicts:
        return None
    if mode == "all":
        return all(s["passed"] for s in verdicts)
    weights = suite.pass_rule["weights"]
    pairs = [(weights.get(s["grader"], 1.0), s["value"] if s.get("value") is not None
              else float(s["passed"])) for s in verdicts]
    mean = weighted_mean(pairs)
    return mean is not None and mean >= suite.pass_rule["threshold"] - _TIE


class _Builder:
    def __init__(self, suite: Suite, inputs: Inputs, scores: List[Dict[str, Any]]):
        self.suite = suite
        self.options = suite.report
        self.min_units = self.options["min_units"]
        self.has_forecast = any(isinstance(g, Forecast) for g in suite.graders)
        self.has_model = suite.has_kind("model")
        by_trial: Dict[str, List[Dict[str, Any]]] = defaultdict(list)
        for score in scores:
            by_trial[score["trial_id"]].append(score)
        self.trials = [_Trial(t, inputs, by_trial.get(t["id"], []),
                              _passed(suite, t, by_trial.get(t["id"], [])))
                       for t in inputs.trials]

    # ---- filtering -------------------------------------------------------

    def _kept(self, trial: _Trial, ignore: Optional[str] = None) -> bool:
        return all(trial.tags.get(tag) in values
                   for tag, values in self.options["where"].items() if tag != ignore)

    # ---- one group of trials --------------------------------------------

    def group(self, trials: List[_Trial]) -> Dict[str, Any]:
        active = [t for t in trials if not t.excluded]
        n_units = len({t.unit for t in active})
        out: Dict[str, Any] = {
            "n_units": n_units,
            "n_tasks": len({t.task_id for t in active}),
            "n_trials": len(trials),
            "n_errors": sum(1 for t in trials if t.error),
            "n_pending": sum(1 for t in trials if t.status == "pending"),
            "n_excluded": len(trials) - len(active),
            "n_unknown": sum(1 for t in active for s in t.scores if s.get("label") == "unknown"),
            "low_sample": n_units < self.min_units,
            "scores": self._score_stats(active),
            "metrics": self._metric_stats(active),
        }
        if self.suite.pass_rule["mode"] != "none":
            out["pass"] = self._pass_block(active)
        if self.has_forecast:
            out["forecast"] = self._forecast_block(active)
        if self.has_model:
            out["rubric"] = self._rubric_block(active)
        return out

    def _score_stats(self, trials: List[_Trial]) -> Dict[str, Any]:
        entries: Dict[str, Entries] = defaultdict(list)
        for t in trials:
            for s in t.scores:
                if s.get("value") is not None:
                    entries[s["name"]].append((t.unit, s["value"]))
        return {name: _describe(e) for name, e in entries.items()}

    def _metric_stats(self, trials: List[_Trial]) -> Dict[str, Any]:
        entries: Dict[str, Entries] = defaultdict(list)
        for t in trials:
            for name, value in sorted((t.raw.get("metrics") or {}).items()):
                entries[name].append((t.unit, value))
        return {name: _describe(e) for name, e in entries.items()}

    def _pass_block(self, trials: List[_Trial]) -> Dict[str, Any]:
        judged = [t for t in trials if t.passed is not None]
        entries = [(t.unit, 1.0 if t.passed else 0.0) for t in judged]
        rate = _mean(entries)
        n_units = _units(entries)
        low, high = wilson(rate, n_units) if rate is not None else (None, None)
        per_task: Dict[str, List[_Trial]] = defaultdict(list)
        for t in judged:
            per_task[t.task_id].append(t)
        at_k, pow_k = {}, {}
        for k in sorted(set(self.options["k"])):
            any_entries, all_entries = [], []
            for task_id in sorted(per_task):
                ordered = sorted(per_task[task_id], key=lambda t: (t.attempt, t.id))
                if len(ordered) < k:
                    continue
                first = [t.passed for t in ordered[:k]]
                any_entries.append((ordered[0].unit, 1.0 if any(first) else 0.0))
                all_entries.append((ordered[0].unit, 1.0 if all(first) else 0.0))
            at_k[str(k)] = _mean(any_entries)
            pow_k[str(k)] = _mean(all_entries)
        return {"pass_rate": rate, "pass_rate_low": low, "pass_rate_high": high,
                "n_units": n_units, "n_trials": len(judged),
                "pass_at_k": at_k, "pass_pow_k": pow_k}

    def _forecast_block(self, trials: List[_Trial]) -> Dict[str, Any]:
        errors, abs_errors, squares, pct, logs, hits, widths = [], [], [], [], [], [], []
        floor = self.options["pct_floor"]
        for t in trials:
            error = t.by_name.get("error")
            if error is not None:
                errors.append((t.unit, error["value"]))
                abs_errors.append((t.unit, t.value("abs_error")))
                squares.append((t.unit, error["value"] ** 2))
                actual = error["detail"]["actual"]
                if actual > 0 and actual >= floor:
                    pct.append((t.unit, 100.0 * abs(error["value"]) / actual))
            ratio = t.value("ratio")
            if ratio is not None:
                logs.append((t.unit, math.log(ratio)))
            interval = t.by_name.get("interval_hit")
            if interval is not None:
                hits.append((t.unit, interval["value"]))
                widths.append((t.unit, interval["detail"]["width"]))
        mean_square = _mean(squares)
        mean_log = _mean(logs)
        coverage = _mean(hits)
        covered = _units(hits) >= self.min_units
        return {
            "n_units": _units(errors),
            "bias": _mean(errors),
            "mae": _mean(abs_errors),
            "rmse": math.sqrt(mean_square) if mean_square is not None else None,
            "mape_pct": _mean(pct),
            "mdape_pct": _quantile(pct, 0.5),
            "n_units_pct": _units(pct),
            "typical_ratio": math.exp(mean_log) if mean_log is not None else None,
            "n_units_ratio": _units(logs),
            "coverage_pct": 100.0 * coverage if coverage is not None and covered else None,
            "mean_width": _mean(widths),
            "n_units_interval": _units(hits),
            "quantiles": self._quantiles(trials),
        }

    def _quantiles(self, trials: List[_Trial]) -> List[Dict[str, Any]]:
        stated: Dict[str, Dict[str, float]] = {}  # trial id -> quantile name -> p
        for t in trials:
            if not t.error:
                stated[t.id] = {quantile_name(q["p"]): q["p"]
                                for q in t.raw["output"].get("quantiles") or []}
        ps = {}
        for names in stated.values():
            ps.update(names)
        out = []
        for name in sorted(ps, key=lambda n: ps[n]):
            hits, losses, indeterminate = [], [], set()
            for t in trials:
                if name not in stated.get(t.id, {}):
                    continue
                hit = t.value(name + "_hit")
                if hit is not None:
                    hits.append((t.unit, hit))
                elif t.status == "pending":
                    indeterminate.add(t.unit)
                loss = t.value(name + "_pinball")
                if loss is not None:
                    losses.append((t.unit, loss))
            share = _mean(hits)
            n_units = _units(hits)
            shown = share is not None and n_units >= self.min_units
            low, high = wilson(share, n_units) if shown else (None, None)
            out.append({
                "p": ps[name],
                "name": name,
                "observed_pct": 100.0 * share if shown else None,
                "observed_low_pct": 100.0 * low if low is not None else None,
                "observed_high_pct": 100.0 * high if high is not None else None,
                "pinball": _mean(losses),
                "n_units": n_units,
                "n_indeterminate": len(indeterminate),
            })
        return out

    def _rubric_block(self, trials: List[_Trial]) -> Dict[str, Any]:
        entries: Dict[str, Entries] = defaultdict(list)
        counts: Dict[str, Dict[str, int]] = defaultdict(lambda: {"pass": 0, "fail": 0, "unknown": 0})
        for t in trials:
            for s in t.scores:
                if s["kind"] != "model":
                    continue
                c = counts[s["name"]]
                if s.get("passed") is True:
                    c["pass"] += 1
                elif s.get("passed") is False:
                    c["fail"] += 1
                elif s.get("label") == "unknown":
                    c["unknown"] += 1
                if s.get("value") is not None:
                    entries[s["name"]].append((t.unit, s["value"]))
        return {name: dict(counts[name], mean=_mean(entries.get(name, [])),
                           n_units=_units(entries.get(name, [])))
                for name in counts}

    # ---- variants, segments, comparisons ------------------------------------

    def variant(self, name: str) -> Dict[str, Any]:
        trials = [t for t in self.trials if t.variant == name]
        kept = [t for t in trials if self._kept(t)]
        by = {}
        for key in self.options["segments"]:
            buckets: Dict[Optional[str], List[_Trial]] = defaultdict(list)
            for t in trials:
                if self._kept(t, ignore=key):
                    buckets[t.tags.get(key)].append(t)
            by[key] = [dict(self.group(buckets[k]), key=k)
                       for k in sorted(buckets, key=lambda k: (k is None, k or ""))]
        return {"variant": name, "n_filtered_out": len(trials) - len(kept),
                "overall": self.group(kept), "by": by}

    def _metric_value(self, trial: _Trial, metric: Dict[str, Any]) -> Optional[float]:
        source = metric["source"]
        if source == "pass":
            return None if trial.passed is None else (1.0 if trial.passed else 0.0)
        if source == "metric":
            return (trial.raw.get("metrics") or {}).get(metric["name"])
        return trial.value(metric["name"])

    def _pair_key(self, trial: _Trial) -> Optional[str]:
        pair_by = self.options["pair_by"]
        return trial.tags.get(pair_by) if pair_by else str(trial.attempt)

    def compare(self, a: str, b: str, metric: Dict[str, Any]) -> Dict[str, Any]:
        sides: Dict[str, Dict[Tuple[str, str], List[float]]] = {a: defaultdict(list), b: defaultdict(list)}
        unit_of: Dict[str, str] = {}
        for t in self.trials:
            if t.variant not in sides or t.excluded or not self._kept(t):
                continue
            key, value = self._pair_key(t), self._metric_value(t, metric)
            if key is None or value is None:
                continue
            sides[t.variant][(t.task_id, key)].append(value)
            unit_of[t.task_id] = t.unit
        per_unit: Dict[str, Tuple[List[float], List[float]]] = defaultdict(lambda: ([], []))
        n_pairs = 0
        for pair in sorted(set(sides[a]) & set(sides[b])):
            va, vb = sides[a][pair], sides[b][pair]
            per_unit[unit_of[pair[0]]][0].append(math.fsum(va) / len(va))
            per_unit[unit_of[pair[0]]][1].append(math.fsum(vb) / len(vb))
            n_pairs += 1
        means = [(math.fsum(xa) / len(xa), math.fsum(xb) / len(xb))
                 for _, (xa, xb) in sorted(per_unit.items())]
        lower_better = metric["better"] == "lower"
        wins = losses = ties = 0
        for ma, mb in means:
            if abs(mb - ma) <= _TIE:
                ties += 1
            elif (mb < ma) == lower_better:
                wins += 1
            else:
                losses += 1
        n = len(means)
        mean_a = math.fsum(m[0] for m in means) / n if n else None
        mean_b = math.fsum(m[1] for m in means) / n if n else None
        return {
            "a": a, "b": b, "metric": metric["name"], "source": metric["source"],
            "better": metric["better"], "n_units": n, "n_pairs": n_pairs,
            "mean_a": mean_a, "mean_b": mean_b,
            "mean_diff": mean_b - mean_a if n else None,
            "wins_b": wins, "losses_b": losses, "ties": ties,
            "sign_p": sign_test(wins, losses), "low_sample": n < self.min_units,
        }

    # ---- notes -------------------------------------------------------------

    def notes(self, variants: List[Dict[str, Any]], comparisons: List[Dict[str, Any]]) -> List[str]:
        notes = []
        for tag, values in sorted(self.options["where"].items()):
            notes.append("Only trials whose %s is %s are counted, except in the table by %s."
                         % (tag, " or ".join(values), tag))
        for v in variants:
            name, o = v["variant"], v["overall"]
            if v["n_filtered_out"]:
                notes.append("%s: %s left out by that filter." % (name, _count(v["n_filtered_out"], "trial was", "trials were")))
            if o["low_sample"]:
                notes.append("%s: only %s, below the minimum of %d; treat the numbers as a first look."
                             % (name, _count(o["n_units"], "unit", "units"), self.min_units))
            if o["n_pending"] or o["n_excluded"]:
                notes.append("%s: %s still pending (actual not known yet) and %d excluded."
                             % (name, _count(o["n_pending"], "trial is", "trials are"), o["n_excluded"]))
            if o["n_errors"]:
                notes.append("%s: %s to run and count as failed."
                             % (name, _count(o["n_errors"], "trial failed", "trials failed")))
            if o["n_unknown"]:
                notes.append("%s: the judge answered unknown %s; those count as neither pass nor fail."
                             % (name, _count(o["n_unknown"], "time", "times")))
        for c in comparisons:
            if c["low_sample"]:
                notes.append("%s against %s on %s: only %s, too few to conclude."
                             % (c["b"], c["a"], c["metric"], _count(c["n_units"], "paired unit", "paired units")))
        return notes


def build_report(suite: Suite, inputs: Inputs, scores: Sequence[Dict[str, Any]],
                 run_id: str) -> Dict[str, Any]:
    """The report for one run. The same inputs always give the same report."""
    builder = _Builder(suite, inputs, list(scores))
    variants = [builder.variant(name) for name in sorted({t.variant for t in builder.trials})]
    comparisons = [builder.compare(a, b, metric)
                   for a, b in builder.options["compare"]
                   for metric in builder.options["compare_metrics"]]
    return {
        "schema_version": REPORT_SCHEMA_VERSION,
        "suite": suite.name,
        "run_id": run_id,
        "variants": variants,
        "comparisons": comparisons,
        "notes": builder.notes(variants, comparisons),
    }
