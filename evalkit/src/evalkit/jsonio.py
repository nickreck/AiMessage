"""Reading and writing JSON and JSONL, canonical forms and digests.

Canonical output sorts keys and rounds floats to 6 decimals, so the same data
always gives the same bytes.
"""
from __future__ import annotations

import hashlib
import json
import math
import os
from typing import Any, Iterable, List, Tuple

from evalkit.errors import InputError

FLOAT_DECIMALS = 6


def rounded(value: Any) -> Any:
    """Return value with every float rounded to FLOAT_DECIMALS.

    NaN and infinities become None, and -0.0 becomes 0.0, so the result is
    valid, stable JSON.
    """
    if isinstance(value, bool) or value is None:
        return value
    if isinstance(value, float):
        if math.isnan(value) or math.isinf(value):
            return None
        r = round(value, FLOAT_DECIMALS)
        return 0.0 if r == 0 else r
    if isinstance(value, dict):
        return {k: rounded(v) for k, v in value.items()}
    if isinstance(value, (list, tuple)):
        return [rounded(v) for v in value]
    return value


def dumps_pretty(value: Any) -> str:
    """Rounded, key-sorted, indented JSON with a trailing newline."""
    return json.dumps(rounded(value), sort_keys=True, indent=2,
                      ensure_ascii=False, allow_nan=False) + "\n"


def dumps_line(value: Any) -> str:
    """Compact, key-sorted JSON on one line (no rounding, no newline)."""
    return json.dumps(value, sort_keys=True, separators=(",", ":"),
                      ensure_ascii=False, allow_nan=False)


def sha256_hex(text: str) -> str:
    return hashlib.sha256(text.encode("utf-8")).hexdigest()


def records_digest(records: Iterable[Any]) -> str:
    """Digest of a set of records that does not depend on their order."""
    lines = sorted(dumps_line(r) for r in records)
    return sha256_hex("\n".join(lines))


def read_json(path: str) -> Any:
    name = os.path.basename(path)
    try:
        with open(path, encoding="utf-8") as f:
            return json.load(f)
    except FileNotFoundError:
        raise InputError("file not found", file=path)
    except json.JSONDecodeError as e:
        raise InputError("invalid JSON: %s" % e.msg, file=name, line=e.lineno)


def read_jsonl(path: str) -> List[Tuple[int, Any]]:
    """Return (line number, record) pairs; blank lines are skipped."""
    name = os.path.basename(path)
    out = []
    try:
        with open(path, encoding="utf-8") as f:
            for n, line in enumerate(f, start=1):
                if not line.strip():
                    continue
                try:
                    out.append((n, json.loads(line)))
                except json.JSONDecodeError as e:
                    raise InputError("invalid JSON: %s" % e.msg, file=name, line=n)
    except FileNotFoundError:
        raise InputError("file not found", file=path)
    return out


def write_text(path: str, text: str) -> None:
    """Write text atomically (temp file then rename)."""
    tmp = path + ".tmp"
    with open(tmp, "w", encoding="utf-8") as f:
        f.write(text)
    os.replace(tmp, path)


def write_jsonl(path: str, records: Iterable[Any]) -> None:
    write_text(path, "".join(dumps_line(r) + "\n" for r in records))
