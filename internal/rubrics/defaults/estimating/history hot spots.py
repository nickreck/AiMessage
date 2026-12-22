import fnmatch
import json
import re
import subprocess
import sys

WINDOW = "90.days"
SKIP_SUBJECT = re.compile(r"^(Release|Casks:)")
FIX = re.compile(r"^(fix\b|fix[:(])", re.I)
REVERT = re.compile(r"^revert\b", re.I)
IGNORED_FILE = re.compile(r"(_test\.go$|Tests?/|^docs/|\.md$|^api/openapi\.json$|go\.sum$|Package\.resolved$)")

doc = json.load(sys.stdin)
known = {f["id"] for f in doc.get("facts", [])}
wanted = {"touches_hot_spot", "touches_reverted_hot_spot"} & known
if not wanted:
    print("{}")
    sys.exit(0)

log = subprocess.run(
    ["git", "-C", doc["repo"], "log", f"--since={WINDOW}", "--name-only", "--format=@@%s"],
    capture_output=True, text=True,
)
if log.returncode != 0:
    print("{}")
    sys.exit(0)

commits, fixes, reverts = {}, {}, {}
subject = None
for line in log.stdout.split("\n"):
    if line.startswith("@@"):
        subject = line[2:]
    elif line and subject is not None and not SKIP_SUBJECT.match(subject) and not IGNORED_FILE.search(line):
        commits[line] = commits.get(line, 0) + 1
        if FIX.match(subject):
            fixes[line] = fixes.get(line, 0) + 1
        if REVERT.match(subject):
            reverts[line] = reverts.get(line, 0) + 1

tracked = subprocess.run(["git", "-C", doc["repo"], "ls-files"], capture_output=True, text=True)
existing = set(tracked.stdout.split("\n"))

hot = {}
for path, n in commits.items():
    if path not in existing:
        continue
    trouble = fixes.get(path, 0) + 2 * reverts.get(path, 0)
    if trouble >= 2 and trouble * 2 >= n:
        hot[path] = reverts.get(path, 0) > 0


def covers(entry, path):
    entry = entry[2:] if entry.startswith("./") else entry
    if any(ch in entry for ch in "*?["):
        return fnmatch.fnmatch(path, entry.replace("**", "*"))
    return path == entry or path.startswith(entry.rstrip("/") + "/")


out = {}
for piece in doc.get("pieces", []):
    touched = [p for p in hot if any(covers(e, p) for e in piece.get("scope", []))]
    facts = []
    if touched and "touches_hot_spot" in wanted:
        facts.append("touches_hot_spot")
    if any(hot[p] for p in touched) and "touches_reverted_hot_spot" in wanted:
        facts.append("touches_reverted_hot_spot")
    if facts:
        out[piece["id"]] = facts
print(json.dumps(out))
