"""The rubric grader: a model judges the quality of text, one question at a time.

Numbers are never judged this way; use the code-based graders for them.
"""
from __future__ import annotations

import json
import os
from collections import Counter
from typing import Any, Dict, List, Optional, Tuple

from evalkit.errors import InputError
from evalkit.graders.base import Grader
from evalkit.jsonio import dumps_pretty, sha256_hex
from evalkit.process import run_command

DEFAULT_TIMEOUT_SEC = 120
DEFAULT_SCALE = "0 (poor) to 1 (excellent)"
LABELS = ("pass", "fail", "unknown")
_JUDGE_KEYS = {"command", "model", "timeout_sec"}
_ANSWER_FORMAT = (
    'Reply with one JSON object and nothing else: {"score": <a number from 0 to 1, or null>, '
    '"label": "pass" or "fail" or "unknown", "reason": "<one or two sentences>"}. '
    'Answer "unknown" when the material does not let you decide. Do not guess.'
)


class Rubric(Grader):
    """Asks a judge command one question per dimension about each trial.

    Options: `judge` ({command: [program, args...], model?, timeout_sec?}; the
    prompt goes to standard input and {suite_dir} in the command is expanded),
    `dimensions` (a list of {name, question, scale?}) and `samples` (judge
    calls per dimension; the majority label wins, a tie is "unknown", and the
    score is the mean of the samples that agree). Each dimension is a score
    named after it. A failed, timed-out or unreadable judge call is an
    "unknown" answer with the error in the detail; it counts as neither pass
    nor fail. A pending reference gets no score.
    """

    type = "rubric"
    kind = "model"
    needs_reference = False

    def __init__(self, config: Dict[str, Any], where: str):
        super().__init__(config, where)
        judge = self.option("judge", kinds=(dict,))
        for key in sorted(set(judge) - _JUDGE_KEYS):
            raise InputError("unknown option", field="%s.judge.%s" % (where, key))
        self.command = judge.get("command")
        if (not isinstance(self.command, list) or not self.command or
                not all(isinstance(a, str) and a for a in self.command)):
            raise InputError("expected a non-empty list of strings", field=where + ".judge.command")
        self.model = judge.get("model")
        if self.model is not None and not isinstance(self.model, str):
            raise InputError("expected string", field=where + ".judge.model")
        self.timeout_sec = judge.get("timeout_sec", DEFAULT_TIMEOUT_SEC)
        if (not isinstance(self.timeout_sec, (int, float)) or isinstance(self.timeout_sec, bool)
                or self.timeout_sec <= 0):
            raise InputError("expected a number above 0", field=where + ".judge.timeout_sec")
        self.samples = self.option("samples", 1, (int,))
        if self.samples < 1:
            raise InputError("must be at least 1", field=where + ".samples")
        self.dimensions = self._dimensions(self.option("dimensions", kinds=(list,)))

    def _dimensions(self, raw: List[Any]) -> List[Dict[str, str]]:
        out, names = [], set()
        for i, d in enumerate(raw):
            field = "%s.dimensions[%d]" % (self.where, i)
            if not isinstance(d, dict):
                raise InputError("expected object", field=field)
            for key in ("name", "question"):
                if not isinstance(d.get(key), str) or not d[key]:
                    raise InputError("expected a non-empty string", field="%s.%s" % (field, key))
            if d["name"] in names:
                raise InputError("two dimensions are named %r" % d["name"], field=field + ".name")
            names.add(d["name"])
            out.append({"name": d["name"], "question": d["question"],
                        "scale": d.get("scale", DEFAULT_SCALE)})
        if not out:
            raise InputError("needs at least one dimension", field=self.where + ".dimensions")
        return out

    def produces(self, score_name: str) -> bool:
        return any(d["name"] == score_name for d in self.dimensions)

    def grade(self, task, trial, reference):
        if reference is not None and reference["status"] == "pending":
            return []
        return [self._grade_dimension(task, trial, reference, d) for d in self.dimensions]

    def _grade_dimension(self, task: Dict[str, Any], trial: Dict[str, Any],
                         reference: Optional[Dict[str, Any]], dimension: Dict[str, str]) -> Dict[str, Any]:
        prompt = build_prompt(task, trial, reference, dimension)
        answers = [self._ask(prompt) for _ in range(self.samples)]
        label, value = combine(answers)
        score = self.score(trial, value, {"pass": True, "fail": False}.get(label),
                           {"samples": answers}, name=dimension["name"], label=label)
        score["judge"] = {"command": self.command, "prompt_sha256": sha256_hex(prompt)}
        if self.model:
            score["judge"]["model"] = self.model
        return score

    def _ask(self, prompt: str) -> Dict[str, Any]:
        """One judge call: its label, score and reason, or the error that made it unknown."""
        if self.artifacts is None:
            raise RuntimeError("the rubric grader needs an artifact store to keep the judge's replies")
        env = dict(os.environ)
        if self.model:
            env["EVALKIT_JUDGE_MODEL"] = self.model
        result = run_command([self.expand(a) for a in self.command], prompt, env, None,
                             self.timeout_sec)
        answer: Dict[str, Any] = {"raw": self.artifacts.put(result.stdout.encode("utf-8"), ".txt")}
        error = result.error
        if error is None:
            try:
                answer.update(parse_reply(result.stdout))
                return answer
            except ValueError as e:
                error = "unreadable judge reply: %s" % e
        answer.update({"label": "unknown", "score": None, "error": error})
        return answer


def build_prompt(task: Dict[str, Any], trial: Dict[str, Any], reference: Optional[Dict[str, Any]],
                 dimension: Dict[str, str]) -> str:
    """The text one judge call receives: the question and the material it needs."""
    sections: List[Tuple[str, str]] = [
        ("Task input", dumps_pretty(task["input"])),
        ("Output to grade", dumps_pretty(trial["output"])),
    ]
    if reference is not None and reference["status"] == "final":
        sections.append(("Reference", dumps_pretty(reference.get("value"))))
    sections += [("Question", dimension["question"]), ("Scale", dimension["scale"]),
                 ("Answer format", _ANSWER_FORMAT)]
    return ("You are one judge in an evaluation. Grade one aspect of one output, and only that "
            "aspect.\n\n" + "\n\n".join("## %s\n%s" % (title, body.strip()) for title, body in sections)
            + "\n")


def parse_reply(text: str) -> Dict[str, Any]:
    """{label, score, reason} from a judge's reply; ValueError says what is wrong.

    The reply is one JSON object, possibly with text or a code fence around it.
    """
    start, end = text.find("{"), text.rfind("}")
    if start < 0 or end < start:
        raise ValueError("no JSON object found")
    try:
        reply = json.loads(text[start:end + 1])
    except json.JSONDecodeError as e:
        raise ValueError("invalid JSON: %s" % e.msg)
    label = reply.get("label")
    if label not in LABELS:
        raise ValueError('"label" must be one of %s' % ", ".join(LABELS))
    score = reply.get("score")
    if score is not None and (not isinstance(score, (int, float)) or isinstance(score, bool)
                              or not 0 <= score <= 1):
        raise ValueError('"score" must be a number from 0 to 1, or null')
    reason = reply.get("reason", "")
    if not isinstance(reason, str):
        raise ValueError('"reason" must be text')
    return {"label": label, "score": score, "reason": reason}


def combine(answers: List[Dict[str, Any]]) -> Tuple[str, Optional[float]]:
    """The label with the most votes ("unknown" on a tie) and the mean score of
    the answers that gave it. Unknown answers have no score."""
    votes = Counter(a["label"] for a in answers)
    ranked = votes.most_common()
    label = "unknown" if len(ranked) > 1 and ranked[0][1] == ranked[1][1] else ranked[0][0]
    scores = [a["score"] for a in answers if a["label"] == label and a["score"] is not None]
    if label == "unknown" or not scores:
        return label, None
    return label, sum(scores) / len(scores)
