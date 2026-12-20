"""Errors that the CLI maps to exit codes."""
from __future__ import annotations

from typing import Optional


class InputError(Exception):
    """A usage, configuration or record error (exit code 2).

    The message names the file, the line (for JSONL files) and the field.
    """

    def __init__(self, message: str, file: Optional[str] = None,
                 line: Optional[int] = None, field: Optional[str] = None):
        self.file = file
        self.line = line
        self.field = field
        self.detail = message
        super().__init__(self._format())

    def _format(self) -> str:
        where = ""
        if self.file:
            where = self.file
            if self.line is not None:
                where += ":%d" % self.line
            where += ": "
        if self.field:
            where += self.field + ": "
        return where + self.detail
