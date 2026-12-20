"""Run directories, the content-addressed artifact store and the runs index.

A run directory holds tasks.jsonl, trials.jsonl, references.jsonl,
scores.jsonl, report.json, run.json and artifacts/. The files are the truth;
the SQLite index over many run directories can always be rebuilt.
"""
from __future__ import annotations

import datetime
import hashlib
import json
import os
import sqlite3
import threading
from typing import Any, Dict, List, Optional

from evalkit.errors import InputError
from evalkit.jsonio import dumps_line, dumps_pretty, read_json, read_jsonl, records_digest, \
    sha256_hex, write_jsonl, write_text

TASKS, TRIALS, REFERENCES, SCORES = "tasks.jsonl", "trials.jsonl", "references.jsonl", "scores.jsonl"
REPORT, RUN = "report.json", "run.json"
INDEX = "runs.db"
RUN_ID_LENGTH = 16
_FILE_KEYS = ("tasks", "trials", "references")


def run_id(config: Dict[str, Any], tasks: List[Any], trials: List[Any],
           references: List[Any]) -> str:
    """First 16 hex characters of SHA-256 over the suite configuration
    (without its file paths, which the contents stand in for) and the input
    records' digests. Record order does not matter."""
    settings = {k: v for k, v in config.items() if k not in _FILE_KEYS}
    text = "\n".join([dumps_line(settings), records_digest(tasks), records_digest(trials),
                      records_digest(references)])
    return sha256_hex(text)[:RUN_ID_LENGTH]


class ArtifactStore:
    """Immutable blobs under <run>/artifacts/, named by their SHA-256.

    put never rewrites an existing blob; get and path take the returned name.
    """

    def __init__(self, root: str):
        self.root = root

    def put(self, data: bytes, suffix: str = "") -> str:
        """Store data and return its name (relative to the run directory)."""
        name = hashlib.sha256(data).hexdigest() + suffix
        path = os.path.join(self.root, name)
        if not os.path.exists(path):
            os.makedirs(self.root, exist_ok=True)
            tmp = "%s.%d.%d.tmp" % (path, os.getpid(), threading.get_ident())
            with open(tmp, "wb") as f:
                f.write(data)
            os.replace(tmp, path)
        return "artifacts/" + name

    def path(self, name: str) -> str:
        base = name[len("artifacts/"):] if name.startswith("artifacts/") else name
        if not base or os.sep in base or base.startswith("."):
            raise InputError("not an artifact name: %r" % name)
        return os.path.join(self.root, base)

    def get(self, name: str) -> bytes:
        with open(self.path(name), "rb") as f:
            return f.read()


class RunDir:
    """Reading and writing one run directory."""

    def __init__(self, path: str):
        self.path = path
        self.artifacts = ArtifactStore(os.path.join(path, "artifacts"))

    def file(self, name: str) -> str:
        return os.path.join(self.path, name)

    def exists(self) -> bool:
        return os.path.isfile(self.file(RUN))

    def require(self) -> None:
        if not self.exists():
            raise InputError("not a run directory (no %s)" % RUN, file=self.path)

    def write_inputs(self, tasks: List[Any], trials: List[Any], references: List[Any]) -> None:
        os.makedirs(self.path, exist_ok=True)
        write_jsonl(self.file(TASKS), tasks)
        write_jsonl(self.file(TRIALS), trials)
        write_jsonl(self.file(REFERENCES), references)

    def write_run(self, info: Dict[str, Any]) -> None:
        write_text(self.file(RUN), dumps_pretty(info))

    def read_run(self) -> Dict[str, Any]:
        self.require()
        return read_json(self.file(RUN))

    def write_scores(self, scores: List[Dict[str, Any]]) -> None:
        write_jsonl(self.file(SCORES), scores)

    def read_scores(self) -> List[Dict[str, Any]]:
        if not os.path.exists(self.file(SCORES)):
            return []
        return [record for _, record in read_jsonl(self.file(SCORES))]

    def write_report(self, report: Dict[str, Any]) -> None:
        write_text(self.file(REPORT), dumps_pretty(report))


def _created(run_json: str) -> str:
    stamp = os.stat(run_json).st_mtime
    return datetime.datetime.fromtimestamp(stamp, datetime.timezone.utc) \
        .strftime("%Y-%m-%dT%H:%M:%SZ")


def _summary(report_path: str) -> str:
    """The variants' overall blocks, compact, for listing and trends."""
    if not os.path.exists(report_path):
        return "{}"
    report = read_json(report_path)
    return dumps_line({v["variant"]: v["overall"] for v in report.get("variants", [])})


def index_runs(root: str) -> int:
    """Rebuild root/runs.db from the run directories directly under root.

    Returns the number of runs indexed.
    """
    if not os.path.isdir(root):
        raise InputError("not a directory", file=root)
    rows = []
    for name in sorted(os.listdir(root)):
        run = RunDir(os.path.join(root, name))
        if not run.exists():
            continue
        info = run.read_run()
        rows.append((info["run_id"], info["suite"]["name"], _created(run.file(RUN)),
                     name, _summary(run.file(REPORT))))
    tmp = os.path.join(root, INDEX + ".tmp")
    if os.path.exists(tmp):
        os.remove(tmp)
    db = sqlite3.connect(tmp)
    try:
        db.execute("CREATE TABLE runs (id TEXT NOT NULL, suite TEXT NOT NULL, created TEXT NOT NULL,"
                   " dir TEXT PRIMARY KEY, summary TEXT NOT NULL)")
        db.execute("CREATE INDEX runs_suite_created ON runs (suite, created)")
        db.executemany("INSERT INTO runs VALUES (?, ?, ?, ?, ?)", rows)
        db.commit()
    finally:
        db.close()
    os.replace(tmp, os.path.join(root, INDEX))
    return len(rows)


def list_runs(root: str, suite: Optional[str] = None) -> List[Dict[str, Any]]:
    """Runs from root/runs.db, oldest first."""
    path = os.path.join(root, INDEX)
    if not os.path.exists(path):
        raise InputError("no index here; run `evalkit runs index %s` first" % root, file=root)
    db = sqlite3.connect(path)
    try:
        query = "SELECT id, suite, created, dir, summary FROM runs"
        args: tuple = ()
        if suite:
            query += " WHERE suite = ?"
            args = (suite,)
        rows = db.execute(query + " ORDER BY created, dir", args).fetchall()
    finally:
        db.close()
    return [{"id": r[0], "suite": r[1], "created": r[2], "dir": r[3], "summary": json.loads(r[4])}
            for r in rows]
