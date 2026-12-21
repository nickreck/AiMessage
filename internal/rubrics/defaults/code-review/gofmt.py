import os
import shutil
import subprocess
import sys

if not os.path.exists("go.mod"):
    sys.exit(0)
base = os.environ.get("GUILD_BASE", "")
diff = subprocess.run(["git", "diff", "--name-only", "--diff-filter=d", f"{base}...HEAD"], capture_output=True, text=True)
if diff.returncode != 0:
    print("could not list changed files:", diff.stderr.strip())
    sys.exit(1)
files = [f for f in diff.stdout.split("\n") if f.endswith(".go")]
if not files:
    sys.exit(0)
if shutil.which("gofmt") is None:
    print("gofmt is not installed, so formatting could not be checked")
    sys.exit(1)
out = subprocess.run(["gofmt", "-l", *files], capture_output=True, text=True)
if out.stdout.strip() or out.returncode != 0:
    print("not gofmt clean:\n" + out.stdout + out.stderr)
    sys.exit(1)
