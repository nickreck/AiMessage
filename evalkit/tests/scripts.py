"""Helpers for tests that run stub agents and judges as real commands."""
from __future__ import annotations

import json
import os
import sys
import textwrap
from typing import Any, Dict, List

from tests.helpers import TempDirTest

PYTHON = sys.executable


class ScriptTest(TempDirTest):
    """A temporary directory where tests write small Python scripts to run."""

    def script(self, name: str, body: str) -> str:
        """Write a script into the temp dir and return its path."""
        path = self.path(name)
        with open(path, "w", encoding="utf-8") as f:
            f.write(textwrap.dedent(body))
        return path

    def command(self, name: str, *args: str) -> List[str]:
        """A command line that runs a script from the suite's folder."""
        return [PYTHON, "{suite_dir}/" + name] + list(args)

    def agent_suite(self, agent: str, tasks: List[Dict[str, Any]], variants: Any = None,
                    **extra: Any) -> str:
        """Write agent.py and a suite that runs it; return the suite path."""
        self.script("agent.py", agent)
        suite = {"graders": [{"type": "exact"}], "variants": variants or [
            {"name": "v", "command": self.command("agent.py"), "timeout_sec": 20}]}
        suite.update(extra)
        return self.write_suite(suite, tasks)

    @staticmethod
    def read_text(path: str) -> str:
        with open(path, encoding="utf-8") as f:
            return f.read()

    def trials(self, out: str) -> List[Dict[str, Any]]:
        return [json.loads(line) for line in self.read_text(os.path.join(out, "trials.jsonl")).splitlines()]
