"""A stand-in for a real analyst agent. It returns canned analyses, two of
them flawed: d3 states a wrong number and d4 leaves one out.

The task arrives as JSON on standard input, as evalkit's runner sends it.
Replace this file's command in suite.json with your real agent to measure
something real.
"""
from __future__ import annotations

import json
import sys

ANALYSES = {
    "d1": "Q1 revenue was $1,380,000, up 15% from $1,200,000 in Q4.",
    "d2": "240 of 4,000 orders shipped late, which is 6% of all orders.",
    "d3": "Average order value fell from $52.40 in March to $45.10 in April, a drop of 8.2%.",
    "d4": "The north added 120 new customers and the south added 95; the west was quietest.",
    "d5": "Churn was 2.1% and NPS was 41, which is healthy by most standards.",
}


def main() -> None:
    task = json.load(sys.stdin)
    print(json.dumps({"output": {"analysis": ANALYSES[task["id"]]},
                      "metrics": {"turns": 1}}))


if __name__ == "__main__":
    main()
