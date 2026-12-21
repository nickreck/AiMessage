"""Running an external command with a time limit."""
from __future__ import annotations

import os
import signal
import subprocess
from typing import Dict, List, NamedTuple, Optional

_STDERR_TAIL = 300
# After a kill, how long to wait for the output pipes to close. A descendant
# that left the process group may keep them open for as long as it lives.
_DRAIN_SEC = 3


class CommandResult(NamedTuple):
    """What a command printed, and `error` (a plain sentence) when it could not
    start, ran out of time or exited with a non-zero status."""

    stdout: str
    stderr: str
    error: Optional[str]


def _kill(proc: "subprocess.Popen[bytes]") -> None:
    """Kill the command and everything it started."""
    if hasattr(os, "killpg"):
        try:
            os.killpg(proc.pid, signal.SIGKILL)
        except ProcessLookupError:
            pass
    else:
        proc.kill()


def run_command(args: List[str], stdin_text: str, env: Dict[str, str], cwd: Optional[str],
                timeout_sec: float) -> CommandResult:
    """Run args with stdin_text on standard input, in its own process group.

    When the time runs out the whole group is killed, so a command that
    started children cannot keep the call waiting. A descendant that left the
    group and still holds the output pipes is waited for only briefly; the
    output read so far is kept and the pipes are closed.
    """
    try:
        proc = subprocess.Popen(args, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                                stderr=subprocess.PIPE, env=env, cwd=cwd,
                                start_new_session=True)
    except OSError as e:
        return CommandResult("", "", "could not start %s: %s" % (args[0], e.strerror or e))
    timed_out = False
    try:
        stdout, stderr = proc.communicate(stdin_text.encode("utf-8"), timeout=timeout_sec)
    except subprocess.TimeoutExpired:
        timed_out = True
        _kill(proc)
        try:
            stdout, stderr = proc.communicate(timeout=_DRAIN_SEC)
        except subprocess.TimeoutExpired as e:
            stdout, stderr = e.stdout or b"", e.stderr or b""
            for pipe in (proc.stdout, proc.stderr):
                pipe.close()
            proc.wait()
    out = stdout.decode("utf-8", errors="replace")
    err = stderr.decode("utf-8", errors="replace")
    if timed_out:
        return CommandResult(out, err, "timed out after %g seconds" % timeout_sec)
    if proc.returncode != 0:
        tail = err.strip()[-_STDERR_TAIL:]
        return CommandResult(out, err, "exited with status %d%s" % (proc.returncode, ": " + tail if tail else ""))
    return CommandResult(out, err, None)
