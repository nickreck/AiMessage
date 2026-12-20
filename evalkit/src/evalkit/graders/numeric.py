"""Numeric graders: one number against a reference, and numbers stated in text."""
from __future__ import annotations

import re
from typing import Any, Dict, List

from evalkit.errors import InputError
from evalkit.graders.base import MISSING, final_value, get_path, is_number
from evalkit.graders.match import _FieldGrader

# Absorbs float representation error so a difference exactly at the tolerance
# passes (96.124991 - 96.12 is 0.004991000000001).
_EPSILON = 1e-12


class _Tolerant(_FieldGrader):
    """Options: abs_tol and rel_tol (default 0); a value matches the reference
    when |value - reference| <= max(abs_tol, rel_tol * |reference|)."""

    def __init__(self, config: Dict[str, Any], where: str):
        super().__init__(config, where)
        self.abs_tol = self.option("abs_tol", 0.0, (int, float))
        self.rel_tol = self.option("rel_tol", 0.0, (int, float))
        if self.abs_tol < 0 or self.rel_tol < 0:
            raise InputError("tolerances must not be negative", field=where)

    def matches(self, value: float, reference: float) -> bool:
        tol = max(self.abs_tol, self.rel_tol * abs(reference))
        return abs(value - reference) <= tol + _EPSILON * max(1.0, abs(reference))


class Numeric(_Tolerant):
    """Passes when the output number matches the reference number."""

    type = "numeric"

    def grade(self, task, trial, reference):
        expected = get_path(final_value(reference), self.reference_field)
        if expected is MISSING:
            return []
        if not is_number(expected):
            raise InputError("numeric needs a number as reference")
        got = self.output_field(trial)
        if got is MISSING:
            return [self.missing(trial)]
        if not is_number(got):
            return [self.verdict(trial, False, {"error": "output field is not a number"})]
        return [self.verdict(trial, self.matches(got, expected),
                             {"got": got, "expected": expected, "abs_diff": abs(got - expected)})]


# A number as written in prose: optional sign and currency, thousands
# separators or plain digits, decimals, then an optional percent sign or
# magnitude (k, K, M, thousand, million, billion). It does not start inside a
# word or right after a digit or a dot, so "v2" and the second year of
# "2020-2024" with its dash are read sensibly.
_NUMBER = re.compile(
    r"(?<![\w.])"
    r"(?P<sign>[-+−])?"
    r"(?P<currency>[$€£])?"
    r"(?P<digits>\d{1,3}(?:,\d{3})+(?:\.\d+)?|\d+(?:\.\d+)?|\.\d+)"
    r"(?:\s?(?P<suffix>%|k\b|K\b|M\b|thousand\b|million\b|billion\b))?"
)
_MAGNITUDE = {"k": 1e3, "K": 1e3, "thousand": 1e3, "M": 1e6, "million": 1e6, "billion": 1e9}


def extract_numbers(text: str) -> List[float]:
    """Numbers stated in text, in order. Percentages keep their written value
    (12.5% is 12.5); magnitudes are applied (1.2k is 1200)."""
    out = []
    for m in _NUMBER.finditer(text):
        value = float(m.group("digits").replace(",", ""))
        value *= _MAGNITUDE.get(m.group("suffix") or "", 1.0)
        if m.group("sign") in ("-", "−"):
            value = -value
        out.append(value)
    return out


class NumericClaims(_Tolerant):
    """Checks that each named reference value is stated in a text output.

    The reference value (at reference_field) is an object of name -> number.
    value = share of reference values found within tolerance; passed when the
    share reaches pass_share (default 1). The detail lists the names found and
    missing and the numbers in the text that match no reference value.
    """

    type = "numeric_claims"

    def __init__(self, config: Dict[str, Any], where: str):
        super().__init__(config, where)
        self.pass_share = self.option("pass_share", 1.0, (int, float))

    def grade(self, task, trial, reference):
        expected = get_path(final_value(reference), self.reference_field)
        if expected is MISSING:
            return []
        if (not isinstance(expected, dict) or not expected or
                not all(is_number(v) for v in expected.values())):
            raise InputError("numeric_claims needs an object of name -> number as reference")
        got = self.output_field(trial)
        if got is MISSING:
            return [self.missing(trial)]
        if not isinstance(got, str):
            return [self.verdict(trial, False, {"error": "output field is not text"})]
        stated = extract_numbers(got)
        found = sorted(k for k, v in expected.items() if any(self.matches(n, v) for n in stated))
        missing = sorted(k for k in expected if k not in found)
        unmatched = [n for n in stated if not any(self.matches(n, v) for v in expected.values())]
        share = len(found) / len(expected)
        return [self.score(trial, share, share >= self.pass_share - _EPSILON,
                           {"found": found, "missing": missing, "unmatched_numbers": unmatched})]
