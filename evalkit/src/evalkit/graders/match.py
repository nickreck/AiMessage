"""Text and value matching: exact, regex, contains."""
from __future__ import annotations

import re
from typing import Any, Dict, List, Optional

from evalkit.errors import InputError
from evalkit.graders.base import MISSING, Grader, final_value, get_path


class _FieldGrader(Grader):
    """Reads `field` from the output and normalises text.

    Options: field (dotted path into the output; default the whole output),
    reference_field (dotted path into the reference value), strip (default
    true), collapse_whitespace and ignore_case (default false).
    """

    def __init__(self, config: Dict[str, Any], where: str):
        super().__init__(config, where)
        self.field = self.option("field", None, (str,))
        self.reference_field = self.option("reference_field", None, (str,))
        self.strip = self.option("strip", True, (bool,))
        self.collapse = self.option("collapse_whitespace", False, (bool,))
        self.ignore_case = self.option("ignore_case", False, (bool,))

    def normalise(self, value: Any) -> Any:
        if not isinstance(value, str):
            return value
        if self.collapse:
            value = " ".join(value.split())
        elif self.strip:
            value = value.strip()
        if self.ignore_case:
            value = value.casefold()
        return value

    def output_field(self, trial: Dict[str, Any]) -> Any:
        return get_path(trial.get("output"), self.field)

    def missing(self, trial: Dict[str, Any]) -> Dict[str, Any]:
        return self.verdict(trial, False, {"error": "output has no field %s" % (self.field or "(output)")})


class Exact(_FieldGrader):
    """Passes when the output field equals the reference (after normalisation)."""

    type = "exact"

    def grade(self, task, trial, reference):
        expected = get_path(final_value(reference), self.reference_field)
        if expected is MISSING:
            return []
        got = self.output_field(trial)
        if got is MISSING:
            return [self.missing(trial)]
        return [self.verdict(trial, self.normalise(got) == self.normalise(expected),
                             {"expected": expected, "got": got})]


class Regex(_FieldGrader):
    """Passes when the pattern is found in the output field (option: pattern)."""

    type = "regex"
    needs_reference = False

    def __init__(self, config: Dict[str, Any], where: str):
        super().__init__(config, where)
        flags = re.IGNORECASE if self.ignore_case else 0
        try:
            self.pattern = re.compile(self.option("pattern", kinds=(str,)), flags)
        except re.error as e:
            raise InputError("invalid regular expression: %s" % e, field=where + ".pattern")

    def grade(self, task, trial, reference):
        got = self.output_field(trial)
        if got is MISSING:
            return [self.missing(trial)]
        if not isinstance(got, str):
            return [self.verdict(trial, False, {"error": "output field is not text"})]
        return [self.verdict(trial, self.pattern.search(got) is not None,
                             {"pattern": self.pattern.pattern})]


class Contains(_FieldGrader):
    """Partial credit for each expected string found in the output field.

    The expected strings come from the option `values`, or else from the
    reference value (a string or a list of strings). value = share found;
    passed = all found.
    """

    type = "contains"

    def __init__(self, config: Dict[str, Any], where: str):
        super().__init__(config, where)
        self.values = self.option("values", None, (list,))
        if self.values is not None:
            if not self.values or not all(isinstance(v, str) for v in self.values):
                raise InputError("expected a non-empty list of strings", field=where + ".values")
            self.needs_reference = False

    def expected(self, reference: Optional[Dict[str, Any]]) -> Optional[List[str]]:
        if self.values is not None:
            return self.values
        value = get_path(final_value(reference), self.reference_field)
        if value is MISSING:
            return None
        if isinstance(value, str):
            return [value]
        if isinstance(value, list) and value and all(isinstance(v, str) for v in value):
            return value
        raise InputError("contains needs a string or a list of strings as reference")

    def grade(self, task, trial, reference):
        expected = self.expected(reference)
        if expected is None:
            return []
        got = self.output_field(trial)
        if got is MISSING:
            return [self.missing(trial)]
        if not isinstance(got, str):
            return [self.verdict(trial, False, {"error": "output field is not text"})]
        text = self.normalise(got)
        found = [v for v in expected if self.normalise(v) in text]
        missing = [v for v in expected if self.normalise(v) not in text]
        return [self.score(trial, len(found) / len(expected), not missing,
                           {"found": found, "missing": missing})]
