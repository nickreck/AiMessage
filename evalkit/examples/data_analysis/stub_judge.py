"""A stand-in for a real judge. It reads the prompt on standard input and
prints one JSON object {"score", "label", "reason"}.

grounded: passes when every number in the analysis also appears in the task
input or the reference. answers_question: passes when the analysis states at
least as many numbers as the reference has values, and answers "unknown" when
the task input is marked ambiguous. Replace it with a command that asks a real
model (see the README) to get a real judgement.
"""
from __future__ import annotations

import json
import re
import sys

NUMBER = re.compile(r"\d[\d,]*(?:\.\d+)?")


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


def numbers(text: str) -> set:
    return {float(n.replace(",", "")) for n in NUMBER.findall(text)}


def verdict(passed: bool, reason: str) -> dict:
    return {"score": 1.0 if passed else 0.1, "label": "pass" if passed else "fail", "reason": reason}


def main() -> None:
    parts = sections(sys.stdin.read())
    analysis = json.loads(parts["Output to grade"])["analysis"]
    stated = numbers(analysis)
    if parts["Question"].startswith("Is every number"):
        known = numbers(parts["Task input"]) | numbers(parts["Reference"])
        unsupported = sorted(stated - known)
        reply = verdict(not unsupported, "Unsupported numbers: %s." % unsupported if unsupported
                        else "Every number is in the data.")
    elif json.loads(parts["Task input"]).get("ambiguous"):
        reply = {"score": None, "label": "unknown", "reason": "The question can be read several ways."}
    else:
        wanted = len(json.loads(parts["Reference"]))
        reply = verdict(len(stated) >= wanted, "States %d of %d wanted numbers." % (len(stated), wanted))
    print(json.dumps(reply))


if __name__ == "__main__":
    main()
