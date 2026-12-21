"""How well a model judge agrees with human labels, per rubric dimension.

Agreement is measured on the trials a human labelled pass or fail and the
judge answered pass or fail. The judge's "unknown" answers are counted apart.
"""
from __future__ import annotations

from collections import defaultdict
from typing import Any, Dict, List, Optional, Tuple

from evalkit.jsonio import rounded
from evalkit.store import RunDir

Verdict = Tuple[str, str]  # (trial id, dimension)


def _verdict(score: Dict[str, Any]) -> Optional[bool]:
    """True for pass, False for fail, None for anything else."""
    if score.get("passed") is not None:
        return score["passed"]
    return {"pass": True, "fail": False}.get(score.get("label"))


def cohen_kappa(pairs: List[Tuple[bool, bool]]) -> Optional[float]:
    """Agreement beyond chance between two raters' pass/fail verdicts.

    None when chance agreement is total (both raters gave one answer every time),
    where the measure is undefined.
    """
    n = len(pairs)
    if n == 0:
        return None
    observed = sum(1 for a, b in pairs if a == b) / n
    a_pass = sum(1 for a, _ in pairs if a) / n
    b_pass = sum(1 for _, b in pairs if b) / n
    chance = a_pass * b_pass + (1 - a_pass) * (1 - b_pass)
    if chance == 1:
        return None
    return (observed - chance) / (1 - chance)


def judge_agreement(run_path: str) -> Dict[str, Any]:
    """Per dimension: n, agreement_pct, kappa and n_unknown, over the run's scores."""
    run = RunDir(run_path)
    run.require()
    scores = run.read_scores()
    human: Dict[Verdict, Optional[bool]] = {}
    for s in scores:  # sorted by trial, kind, grader, name: the first human grader wins
        if s["kind"] == "human":
            human.setdefault((s["trial_id"], s["name"]), _verdict(s))
    pairs: Dict[str, List[Tuple[bool, bool]]] = defaultdict(list)
    unknown: Dict[str, int] = defaultdict(int)
    for s in scores:
        key = (s["trial_id"], s["name"])
        if s["kind"] != "model" or human.get(key) is None:
            continue
        verdict = _verdict(s)
        if verdict is None:
            unknown[s["name"]] += 1
        else:
            pairs[s["name"]].append((verdict, human[key]))
    dimensions = []
    for name in sorted(set(pairs) | set(unknown)):
        p = pairs[name]
        dimensions.append({
            "name": name,
            "n": len(p),
            "agreement_pct": 100.0 * sum(1 for a, b in p if a == b) / len(p) if p else None,
            "kappa": cohen_kappa(p),
            "n_unknown": unknown[name],
        })
    return rounded({"dimensions": dimensions})


def render(agreement: Dict[str, Any]) -> str:
    """The agreement as short sentences."""
    if not agreement["dimensions"]:
        return "No trial has both a model score and a human label yet.\n"
    lines = []
    for d in agreement["dimensions"]:
        if d["n"]:
            kappa = "n/a" if d["kappa"] is None else "%.2f" % d["kappa"]
            line = ("%s: the judge and the human agreed on %.1f%% of %d trials (kappa %s)."
                    % (d["name"], d["agreement_pct"], d["n"], kappa))
        else:
            line = "%s: no trial has a pass or fail from both the judge and a human." % d["name"]
        if d["n_unknown"]:
            line += " The judge answered unknown on %d labelled trials." % d["n_unknown"]
        lines.append(line)
    return "\n".join(lines) + "\n"
