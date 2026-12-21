"""Finding the reference that applies to a trial."""
from __future__ import annotations

from typing import Any, Dict, List, Optional


class ReferenceIndex:
    """References keyed by trial and by task.

    For a trial, a trial-level reference wins over a task-level one, which
    wins over the task's static `reference` (treated as final).
    """

    def __init__(self, references: List[Dict[str, Any]]):
        self.by_trial = {r["trial_id"]: r for r in references if "trial_id" in r}
        self.by_task = {r["task_id"]: r for r in references if "task_id" in r}

    def resolve(self, task: Dict[str, Any], trial: Dict[str, Any]) -> Optional[Dict[str, Any]]:
        if trial["id"] in self.by_trial:
            return self.by_trial[trial["id"]]
        if task["id"] in self.by_task:
            return self.by_task[task["id"]]
        if "reference" in task:
            return {"status": "final", "value": task["reference"]}
        return None
