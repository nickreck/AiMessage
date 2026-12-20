"""Shared test helpers: suites in temporary directories and CLI runs."""
from __future__ import annotations

import contextlib
import io
import json
import os
import tempfile
import unittest
from typing import Any, Dict, List, Optional, Tuple

from evalkit.cli import main

FIXTURES = os.path.join(os.path.dirname(os.path.abspath(__file__)), "fixtures")


def write_jsonl(path: str, records: List[Any]) -> None:
    with open(path, "w", encoding="utf-8") as f:
        for r in records:
            f.write(json.dumps(r) + "\n")


def run_cli(*argv: str) -> Tuple[int, str, str]:
    """Run the CLI in-process; return (exit code, stdout, stderr)."""
    out, err = io.StringIO(), io.StringIO()
    with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
        code = main(list(argv))
    return code, out.getvalue(), err.getvalue()


class TempDirTest(unittest.TestCase):
    """Gives each test its own temporary directory, removed afterwards."""

    def setUp(self) -> None:
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.dir = tmp.name

    def path(self, *parts: str) -> str:
        return os.path.join(self.dir, *parts)

    def write_suite(self, suite: Dict[str, Any], tasks: List[Dict[str, Any]],
                    trials: Optional[List[Dict[str, Any]]] = None,
                    references: Optional[List[Dict[str, Any]]] = None) -> str:
        """Write suite.json and its files into the temp dir; return its path."""
        config = dict(suite)
        config.setdefault("name", "test")
        config["tasks"] = "tasks.jsonl"
        write_jsonl(self.path("tasks.jsonl"), tasks)
        if trials is not None:
            config["trials"] = "trials.jsonl"
            write_jsonl(self.path("trials.jsonl"), trials)
        if references is not None:
            config["references"] = "references.jsonl"
            write_jsonl(self.path("references.jsonl"), references)
        path = self.path("suite.json")
        with open(path, "w", encoding="utf-8") as f:
            json.dump(config, f)
        return path

    def read_json(self, *parts: str) -> Any:
        with open(self.path(*parts), encoding="utf-8") as f:
            return json.load(f)


def trial(id: str, task_id: str, output: Any = None, variant: str = "v", attempt: int = 1,
          **extra: Any) -> Dict[str, Any]:
    t = {"id": id, "task_id": task_id, "variant": variant, "attempt": attempt, "output": output}
    t.update(extra)
    return t


def task(id: str, **extra: Any) -> Dict[str, Any]:
    t = {"id": id, "input": {}}
    t.update(extra)
    return t
