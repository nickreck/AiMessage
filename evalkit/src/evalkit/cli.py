"""Command line: evalkit <command> ... (also python3 -m evalkit).

Exit codes: 0 ok, 2 usage or validation error, 1 anything else.
"""
from __future__ import annotations

import argparse
import json
import sys
from typing import List, Optional

from evalkit import __version__, judge_agreement, pipeline, runner, store, text
from evalkit.errors import InputError
from evalkit.jsonio import dumps_pretty
from evalkit.labels import import_labels
from evalkit.suite import load_suite, suite_inputs


def _print_report(report, as_json: bool) -> None:
    sys.stdout.write(dumps_pretty(report) if as_json else text.render(report))


def cmd_validate(args) -> None:
    inputs = suite_inputs(load_suite(args.suite), require_trials=False)
    print("%s is valid: %d tasks, %d trials, %d references."
          % (args.suite, len(inputs.tasks), len(inputs.trials), len(inputs.references)))


def cmd_eval(args) -> None:
    _print_report(pipeline.evaluate(args.suite, args.out), args.json)


def cmd_run(args) -> None:
    _print_report(runner.run_suite(args.suite, args.out, args.jobs), args.json)


def cmd_judge_agreement(args) -> None:
    agreement = judge_agreement.judge_agreement(args.dir)
    sys.stdout.write(dumps_pretty(agreement) if args.json else judge_agreement.render(agreement))


def cmd_grade(args) -> None:
    _print_report(pipeline.grade_dir(args.dir), args.json)


def cmd_report(args) -> None:
    _print_report(pipeline.report_dir(args.dir), args.json)


def cmd_labels_import(args) -> None:
    n = import_labels(args.dir, args.file)
    print("Imported %d labels into %s." % (n, args.dir))


def cmd_runs_index(args) -> None:
    n = store.index_runs(args.dir)
    print("Indexed %d runs in %s." % (n, args.dir))


def cmd_runs_list(args) -> None:
    runs = store.list_runs(args.dir, args.suite)
    if args.json:
        sys.stdout.write(json.dumps(runs, indent=2, sort_keys=True) + "\n")
        return
    for run in runs:
        print("%s  %s  %s  %s" % (run["created"], run["id"], run["suite"], run["dir"]))


def _add_format(parser: argparse.ArgumentParser) -> None:
    group = parser.add_mutually_exclusive_group()
    group.add_argument("--json", action="store_true", help="print the report as JSON")
    group.add_argument("--text", dest="json", action="store_false",
                       help="print the report as short sentences (default)")


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(prog="evalkit", description="Evaluate agents and forecasts.")
    parser.add_argument("--version", action="version", version="evalkit " + __version__)
    commands = parser.add_subparsers(dest="command", metavar="COMMAND")
    commands.required = True

    p = commands.add_parser("validate", help="check a suite and its files against the schemas")
    p.add_argument("suite")
    p.set_defaults(func=cmd_validate)

    p = commands.add_parser("eval", help="grade brought-in trials and write a run directory")
    p.add_argument("suite")
    p.add_argument("--out", required=True, help="run directory to write")
    _add_format(p)
    p.set_defaults(func=cmd_eval)

    p = commands.add_parser("run", help="run the suite's agents, grade their trials and report")
    p.add_argument("suite")
    p.add_argument("--out", required=True, help="run directory to write")
    p.add_argument("--jobs", type=int, default=1, help="trials to run at once (default 1)")
    _add_format(p)
    p.set_defaults(func=cmd_run)

    p = commands.add_parser("grade", help="re-grade a run directory and rebuild its report")
    p.add_argument("dir")
    _add_format(p)
    p.set_defaults(func=cmd_grade)

    p = commands.add_parser("report", help="rebuild a run directory's report from its scores")
    p.add_argument("dir")
    _add_format(p)
    p.set_defaults(func=cmd_report)

    p = commands.add_parser("judge-agreement",
                            help="compare a model judge's labels with human labels")
    p.add_argument("dir")
    p.add_argument("--json", action="store_true")
    p.set_defaults(func=cmd_judge_agreement)

    labels = commands.add_parser("labels", help="human labels").add_subparsers(
        dest="labels_command", metavar="COMMAND")
    labels.required = True
    p = labels.add_parser("import", help="add human labels (JSONL) to a run directory")
    p.add_argument("dir")
    p.add_argument("file")
    p.set_defaults(func=cmd_labels_import)

    runs = commands.add_parser("runs", help="index and list many run directories").add_subparsers(
        dest="runs_command", metavar="COMMAND")
    runs.required = True
    p = runs.add_parser("index", help="rebuild DIR/runs.db from the run directories in DIR")
    p.add_argument("dir")
    p.set_defaults(func=cmd_runs_index)
    p = runs.add_parser("list", help="list the runs in DIR/runs.db, oldest first")
    p.add_argument("dir")
    p.add_argument("--suite", help="only runs of this suite")
    p.add_argument("--json", action="store_true")
    p.set_defaults(func=cmd_runs_list)
    return parser


def main(argv: Optional[List[str]] = None) -> int:
    parser = build_parser()
    try:
        args = parser.parse_args(argv)
    except SystemExit as e:
        return int(e.code or 0)
    try:
        args.func(args)
    except InputError as e:
        sys.stderr.write("evalkit: %s\n" % e)
        return 2
    except Exception as e:  # noqa: BLE001 - every other failure is exit code 1 with its message
        sys.stderr.write("evalkit: error: %s\n" % e)
        return 1
    return 0
