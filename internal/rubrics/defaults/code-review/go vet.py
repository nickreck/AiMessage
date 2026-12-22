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
packages = sorted({"./" + (os.path.dirname(f) or ".") for f in diff.stdout.split("\n") if f.endswith(".go")})
if not packages:
    sys.exit(0)
if shutil.which("go") is None:
    print("go is not installed, so go vet could not run")
    sys.exit(1)
out = subprocess.run(["go", "vet", *packages], capture_output=True, text=True)
if out.returncode != 0:
    print(out.stdout + out.stderr)
    sys.exit(1)
