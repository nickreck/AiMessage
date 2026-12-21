import os
import re
import subprocess
import sys

base = os.environ.get("GUILD_BASE", "")
diff = subprocess.run(["git", "diff", "-U0", "--diff-filter=d", f"{base}...HEAD", "--", "*_test.go"], capture_output=True, text=True)
if diff.returncode != 0:
    print("could not read the diff:", diff.stderr.strip())
    sys.exit(1)

problems = []
current = None
for line in diff.stdout.split("\n"):
    if line.startswith("+++ b/"):
        current = line[6:]
    elif line.startswith("+") and not line.startswith("+++") and current:
        added = line[1:]
        if re.search(r"\btime\.Sleep\(", added):
            problems.append(f"{current}: added time.Sleep; poll for the condition with a deadline of 15s or more")
        if "~/.guild" in added or "~/.claude" in added or "~/.grok" in added:
            problems.append(f"{current}: names the real home folder: {added.strip()}")

for path in sorted({p.split(":")[0] for p in problems} | set(re.findall(r"^\+\+\+ b/(.+)$", diff.stdout, re.M))):
    if not os.path.exists(path):
        continue
    text = open(path, encoding="utf-8", errors="replace").read()
    if "t.Parallel()" in text and "t.Setenv(" in text:
        problems.append(f"{path}: t.Parallel() and t.Setenv() in one file; t.Setenv panics in a parallel test")
    if "os.UserHomeDir" in text and 't.Setenv("HOME"' not in text:
        problems.append(f"{path}: reads the home folder without t.Setenv(\"HOME\", t.TempDir())")

if problems:
    print("\n".join(sorted(set(problems))))
    sys.exit(1)
