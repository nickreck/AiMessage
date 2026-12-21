"""The short plain-text form of a report."""
from __future__ import annotations

from typing import Any, Dict, List, Optional


def _num(value: Optional[float]) -> str:
    if value is None:
        return "n/a"
    return "{:,.4g}".format(value)


def _pct(value: Optional[float]) -> str:
    return "n/a" if value is None else "%.1f%%" % value


def _variant_lines(v: Dict[str, Any]) -> List[str]:
    o = v["overall"]
    lines = ["%s: %d units, %d trials (%d pending, %d excluded, %d failed to run)."
             % (v["variant"], o["n_units"], o["n_trials"], o["n_pending"], o["n_excluded"],
                o["n_errors"])]
    p = o.get("pass")
    if p and p["pass_rate"] is not None:
        line = ("Passed %s of judged trials (95%% interval %s to %s, %d units)."
                % (_pct(100 * p["pass_rate"]), _pct(100 * p["pass_rate_low"]),
                   _pct(100 * p["pass_rate_high"]), p["n_units"]))
        for k in sorted(p["pass_at_k"], key=int):
            line += " pass@%s %s, pass^%s %s." % (
                k, _pct(None if p["pass_at_k"][k] is None else 100 * p["pass_at_k"][k]),
                k, _pct(None if p["pass_pow_k"][k] is None else 100 * p["pass_pow_k"][k]))
        lines.append(line)
    f = o.get("forecast")
    if f and f["n_units"]:
        direction = "too high" if f["bias"] > 0 else "too low" if f["bias"] < 0 else "on target"
        lines.append("Bias %s (predicted %s on average), MAE %s, RMSE %s (%d units)."
                     % (_num(f["bias"]), direction, _num(f["mae"]), _num(f["rmse"]), f["n_units"]))
        if f["typical_ratio"] is not None:
            lines.append("Typically %sx the actual (%d units); percentage error %s, median %s (%d units)."
                         % (_num(f["typical_ratio"]), f["n_units_ratio"], _pct(f["mape_pct"]),
                            _pct(f["mdape_pct"]), f["n_units_pct"]))
    if f and f["n_units_interval"]:
        if f["coverage_pct"] is None:
            lines.append("Range coverage not shown: only %d units." % f["n_units_interval"])
        else:
            lines.append("The range held the actual %s of the time; mean width %s (%d units)."
                         % (_pct(f["coverage_pct"]), _num(f["mean_width"]), f["n_units_interval"]))
    for q in (f or {}).get("quantiles", []):
        if q["observed_pct"] is None:
            lines.append("%s: %d units known, %d still open; too few to judge calibration."
                         % (q["name"], q["n_units"], q["n_indeterminate"]))
        else:
            lines.append("%s held %s of the time, aiming for %s (95%% interval %s to %s, %d units)."
                         % (q["name"], _pct(q["observed_pct"]), _pct(100 * q["p"]),
                            _pct(q["observed_low_pct"]), _pct(q["observed_high_pct"]), q["n_units"]))
    for name, r in sorted((o.get("rubric") or {}).items()):
        lines.append("%s: mean %s; %d pass, %d fail, %d unknown."
                     % (name, _num(r["mean"]), r["pass"], r["fail"], r["unknown"]))
    return lines


def render(report: Dict[str, Any]) -> str:
    lines = ["Suite %s, run %s." % (report["suite"], report["run_id"])]
    for v in report["variants"]:
        lines.append("")
        lines.extend(_variant_lines(v))
    if report["comparisons"]:
        lines.append("")
    for c in report["comparisons"]:
        lines.append("%s against %s on %s (%s is better): better on %d of %d units, worse on %d, "
                     "%d tied; mean %s against %s (sign test p = %s)."
                     % (c["b"], c["a"], c["metric"], c["better"], c["wins_b"], c["n_units"],
                        c["losses_b"], c["ties"], _num(c["mean_b"]), _num(c["mean_a"]),
                        _num(c["sign_p"])))
    if report["notes"]:
        lines.append("")
        lines.extend(report["notes"])
    return "\n".join(lines) + "\n"
