"""A stand-in for a real judge. It reads the prompt on standard input and
prints one JSON object {"score", "label", "reason"}.

It passes an output whose answer equals the reference and fails any other.
Replace it with a command that asks a real model (see the README) to get
a real judgement.
"""
from __future__ import annotations

import json
import sys


def sections(prompt: str) -> dict:
    """The prompt's "## Title" sections, by title."""
    found, title, lines = {}, None, []
    for line in prompt.splitlines():
        if line.startswith("## "):
            if title:
                found[title] = "\n".join(lines).strip()
            title, lines = line[3:], []
        else:
            lines.append(line)
    if title:
        found[title] = "\n".join(lines).strip()
    return found


def main() -> None:
    parts = sections(sys.stdin.read())
    answer = json.loads(parts["Output to grade"])["answer"]
    reference = json.loads(parts["Reference"])
    if answer == reference:
        print(json.dumps({"score": 1.0, "label": "pass", "reason": "The answer matches."}))
    else:
        print(json.dumps({"score": 0.1, "label": "fail", "reason": "The answer is wrong."}))


if __name__ == "__main__":
    main()
