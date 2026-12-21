"""A stand-in for a real agent. It returns canned answers and token counts.

Usage: stub_agent.py --memory on|off. The task arrives as JSON on standard
input, as evalkit's runner sends it. With memory on the agent uses about half
the tokens and gets one more task right. Replace this file's command in
suite.json with your real agent to measure something real.
"""
from __future__ import annotations

import json
import os
import sys

# Answers by task. memory_off is right on m5 only on the second attempt.
CORRECT = {"m1": "8443", "m2": "Priya", "m3": "release/stable", "m4": "900", "m5": "eu-west-2"}
WRONG = {"m5": "us-east-1", "m6": "blue"}
INPUT_TOKENS = {"m1": 1500, "m2": 1800, "m3": 2100, "m4": 2600, "m5": 2000, "m6": 1700}
OUTPUT_TOKENS = 120
PRICE_PER_INPUT_TOKEN = 3e-6
PRICE_PER_OUTPUT_TOKEN = 15e-6


def main() -> None:
    memory_on = sys.argv[1:] == ["--memory", "on"]
    task = json.load(sys.stdin)
    task_id = task["id"]
    attempt = int(os.environ["EVALKIT_ATTEMPT"])
    right = task_id in CORRECT and (memory_on or task_id != "m5" or attempt == 2)
    answer = CORRECT[task_id] if right else WRONG[task_id]
    input_tokens = INPUT_TOKENS[task_id] // 2 if memory_on else INPUT_TOKENS[task_id]
    print(json.dumps({
        "output": {"answer": answer},
        "metrics": {
            "input_tokens": input_tokens,
            "output_tokens": OUTPUT_TOKENS,
            "cost_usd": input_tokens * PRICE_PER_INPUT_TOKEN + OUTPUT_TOKENS * PRICE_PER_OUTPUT_TOKEN,
            "turns": 2 if memory_on else 4,
        },
        "transcript": "memory %s\nquestion: %s\nanswer: %s\n" % (
            "on" if memory_on else "off", task["input"]["question"], answer),
    }))


if __name__ == "__main__":
    main()
