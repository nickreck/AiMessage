"""Grader registry: suite.json names a grader by its `type`."""
from __future__ import annotations

from typing import Any, Dict, List, Type

from evalkit.errors import InputError
from evalkit.graders.base import Grader
from evalkit.graders.checks import MetricThreshold, OutcomeEquals
from evalkit.graders.forecast import Forecast
from evalkit.graders.match import Contains, Exact, Regex
from evalkit.graders.numeric import Numeric, NumericClaims
from evalkit.graders.rubric import Rubric

REGISTRY: Dict[str, Type[Grader]] = {}


def register(cls: Type[Grader]) -> Type[Grader]:
    """Make a grader class available to suites under cls.type."""
    REGISTRY[cls.type] = cls
    return cls


for _cls in (Exact, Regex, Contains, Numeric, NumericClaims, MetricThreshold,
             OutcomeEquals, Forecast, Rubric):
    register(_cls)


def build(configs: List[Dict[str, Any]], file: str) -> List[Grader]:
    """Instantiate the suite's graders, checking names and options."""
    graders = []
    names = set()
    for i, config in enumerate(configs):
        where = "graders[%d]" % i
        cls = REGISTRY.get(config["type"])
        if cls is None:
            raise InputError("unknown grader type %r (known: %s)"
                             % (config["type"], ", ".join(sorted(REGISTRY))),
                             file=file, field=where + ".type")
        try:
            grader = cls(config, where)
        except InputError as e:
            raise InputError(e.detail, file=file, field=e.field)
        if grader.name in names:
            raise InputError("two graders are named %r; give one a different name" % grader.name,
                             file=file, field=where + ".name")
        names.add(grader.name)
        graders.append(grader)
    for i, grader in enumerate(graders):
        for other in graders:
            if other is not grader and other.produces(grader.name):
                raise InputError("the name %r is also a score of grader %r; rename one"
                                 % (grader.name, other.name),
                                 file=file, field="graders[%d].name" % i)
    if sum(1 for g in graders if isinstance(g, Forecast)) > 1:
        raise InputError("a suite may have at most one forecast grader", file=file, field="graders")
    return graders
