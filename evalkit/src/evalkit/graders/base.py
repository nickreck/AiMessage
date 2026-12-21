"""The grader interface and the helpers every grader shares."""
from __future__ import annotations

from typing import Any, Callable, Dict, List, Optional, Tuple

from evalkit.errors import InputError
from evalkit.store import ArtifactStore

MISSING = object()


def get_path(value: Any, path: Optional[str]) -> Any:
    """Follow a dotted path through dicts (and list indexes); MISSING if absent."""
    if not path:
        return value
    for part in path.split("."):
        if isinstance(value, dict) and part in value:
            value = value[part]
        elif isinstance(value, list) and part.isdigit() and int(part) < len(value):
            value = value[int(part)]
        else:
            return MISSING
    return value


def is_number(value: Any) -> bool:
    return isinstance(value, (int, float)) and not isinstance(value, bool)


class Grader:
    """Turns one trial into zero or more scores.

    Subclasses set `type` (the name used in suite.json) and `kind` ("code",
    "model" or "human"), read their options in `__init__`, and implement
    `grade`. A grader returns no score when the reference is pending or
    excluded, unless it documents otherwise.
    """

    type = ""
    kind = "code"
    needs_reference = True

    def __init__(self, config: Dict[str, Any], where: str):
        self.config = config
        self.where = where
        self.name = config.get("name", self.type)
        self.artifacts: Optional[ArtifactStore] = None
        self.expand: Callable[[str], str] = str

    def bind(self, artifacts: Optional[ArtifactStore], expand: Callable[[str], str]) -> None:
        """Called before grading: where to store files, and how to expand
        {suite_dir} in command lines. Graders that need neither ignore it."""
        self.artifacts = artifacts
        self.expand = expand

    def option(self, key: str, default: Any = MISSING, kinds: Tuple[type, ...] = ()) -> Any:
        """Read an option, raising InputError when it is required or mistyped."""
        if key not in self.config:
            if default is MISSING:
                raise InputError("required option missing", field="%s.%s" % (self.where, key))
            return default
        value = self.config[key]
        if kinds and (not isinstance(value, kinds) or
                      (isinstance(value, bool) and bool not in kinds)):
            raise InputError("expected %s" % " or ".join(k.__name__ for k in kinds),
                             field="%s.%s" % (self.where, key))
        return value

    def produces(self, score_name: str) -> bool:
        """Whether this grader can emit a score with that name."""
        return score_name == self.name

    def check_trial(self, trial: Dict[str, Any]) -> Optional[str]:
        """Return a message when the trial is malformed for this grader."""
        return None

    def grade(self, task: Dict[str, Any], trial: Dict[str, Any],
              reference: Optional[Dict[str, Any]]) -> List[Dict[str, Any]]:
        raise NotImplementedError

    def score(self, trial: Dict[str, Any], value: Optional[float],
              passed: Optional[bool], detail: Optional[Dict[str, Any]] = None,
              name: Optional[str] = None, label: Optional[str] = None) -> Dict[str, Any]:
        out = {
            "trial_id": trial["id"],
            "grader": self.name,
            "kind": self.kind,
            "name": name or self.name,
            "value": value,
            "passed": passed,
            "detail": detail or {},
        }
        if label is not None:
            out["label"] = label
        return out

    def verdict(self, trial: Dict[str, Any], ok: bool,
                detail: Optional[Dict[str, Any]] = None) -> Dict[str, Any]:
        """A pass/fail score with value 1 or 0."""
        return self.score(trial, 1.0 if ok else 0.0, ok, detail)


def final_value(reference: Optional[Dict[str, Any]]) -> Any:
    """The reference value when it is final, else MISSING."""
    if reference is None or reference.get("status") != "final":
        return MISSING
    return reference.get("value")
