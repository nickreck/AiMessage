"""A small JSON Schema validator for evalkit's own contracts.

It supports the keywords the schemas in schemas/ use: type, required,
properties, additionalProperties, enum, const, items, minimum, maximum,
exclusiveMinimum, minItems, maxItems and minLength. Anything else in a schema
is ignored.
"""
from __future__ import annotations

import json
import os
from typing import Any, Dict, List, Optional, Tuple

from evalkit.errors import InputError

SCHEMA_DIR = os.path.join(os.path.dirname(os.path.abspath(__file__)), "schemas")

_cache: Dict[str, Dict[str, Any]] = {}


def load_schema(name: str) -> Dict[str, Any]:
    """Return the schema schemas/<name>.json (cached; schemas never change)."""
    if name not in _cache:
        with open(os.path.join(SCHEMA_DIR, name + ".json"), encoding="utf-8") as f:
            _cache[name] = json.load(f)
    return _cache[name]


def _type_ok(value: Any, kind: str) -> bool:
    if kind == "object":
        return isinstance(value, dict)
    if kind == "array":
        return isinstance(value, list)
    if kind == "string":
        return isinstance(value, str)
    if kind == "boolean":
        return isinstance(value, bool)
    if kind == "null":
        return value is None
    if kind == "integer":
        return isinstance(value, int) and not isinstance(value, bool)
    if kind == "number":
        return isinstance(value, (int, float)) and not isinstance(value, bool)
    raise ValueError("unsupported schema type %r" % kind)


def _join(path: str, key: Any) -> str:
    if isinstance(key, int):
        return "%s[%d]" % (path, key)
    return "%s.%s" % (path, key) if path else str(key)


def errors(value: Any, schema: Dict[str, Any], path: str = "") -> List[Tuple[str, str]]:
    """Return (field path, message) pairs; empty when value is valid."""
    out: List[Tuple[str, str]] = []
    where = path or "(record)"
    types = schema.get("type")
    if types is not None:
        kinds = types if isinstance(types, list) else [types]
        if not any(_type_ok(value, k) for k in kinds):
            out.append((where, "expected %s" % " or ".join(kinds)))
            return out
    if "const" in schema and value != schema["const"]:
        out.append((where, "must be %s" % json.dumps(schema["const"])))
    if "enum" in schema and value not in schema["enum"]:
        out.append((where, "must be one of %s" % ", ".join(json.dumps(e) for e in schema["enum"])))
    if isinstance(value, str) and len(value) < schema.get("minLength", 0):
        out.append((where, "must not be empty"))
    if isinstance(value, (int, float)) and not isinstance(value, bool):
        if "minimum" in schema and value < schema["minimum"]:
            out.append((where, "must be at least %s" % schema["minimum"]))
        if "maximum" in schema and value > schema["maximum"]:
            out.append((where, "must be at most %s" % schema["maximum"]))
        if "exclusiveMinimum" in schema and value <= schema["exclusiveMinimum"]:
            out.append((where, "must be greater than %s" % schema["exclusiveMinimum"]))
    if isinstance(value, dict):
        for key in schema.get("required", []):
            if key not in value:
                out.append((_join(path, key), "required field missing"))
        props = schema.get("properties", {})
        extra = schema.get("additionalProperties", True)
        for key in sorted(value):
            sub = _join(path, key)
            if key in props:
                out.extend(errors(value[key], props[key], sub))
            elif extra is False:
                out.append((sub, "unknown field"))
            elif isinstance(extra, dict):
                out.extend(errors(value[key], extra, sub))
    if isinstance(value, list):
        if len(value) < schema.get("minItems", 0):
            out.append((where, "needs at least %d item(s)" % schema["minItems"]))
        if "maxItems" in schema and len(value) > schema["maxItems"]:
            out.append((where, "allows at most %d item(s)" % schema["maxItems"]))
        if "items" in schema:
            for i, item in enumerate(value):
                out.extend(errors(item, schema["items"], _join(path, i)))
    return out


def check(value: Any, schema_name: str, file: Optional[str] = None,
          line: Optional[int] = None) -> None:
    """Raise InputError for the first problem found in value."""
    problems = errors(value, load_schema(schema_name))
    if problems:
        field, message = problems[0]
        raise InputError(message, file=file, line=line, field=field)
