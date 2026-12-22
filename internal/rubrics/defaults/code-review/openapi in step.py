import os
import shutil
import subprocess
import sys

if not (os.path.isdir("cmd/guild") and os.path.exists("api/openapi.json")):
    sys.exit(0)
if shutil.which("go") is None:
    print("go is not installed, so the API schema could not be checked")
    sys.exit(1)
out = subprocess.run(["go", "run", "./cmd/guild", "api-schema"], capture_output=True, text=True)
if out.returncode != 0:
    print("api-schema failed:\n" + out.stderr[-3000:])
    sys.exit(1)
current = open("api/openapi.json", encoding="utf-8").read()
if out.stdout.strip() != current.strip():
    print("api/openapi.json is out of date; run: go run ./cmd/guild api-schema > api/openapi.json")
    sys.exit(1)
