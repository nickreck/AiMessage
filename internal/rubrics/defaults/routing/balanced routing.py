import json
import sys

HARD = {
    "touches_auth_or_permissions",
    "handles_secrets_or_credentials",
    "changes_sandbox_or_readonly_limits",
    "changes_stored_data_or_schema",
    "changes_concurrency_or_locking",
    "cannot_be_undone",
    "failure_gives_wrong_output_silently",
    "touches_reverted_hot_spot",
}
STRONGER = {"haiku": "sonnet", "sonnet": "opus", "opus": "opus", "fable": "fable"}

doc = json.load(sys.stdin)
models = set(doc.get("models", []))
out = {}
for piece in doc.get("pieces", []):
    facts = set(piece.get("facts", []))
    builder = None
    scope = piece.get("scope", [])
    docs_only = bool(scope) and all(p.startswith("docs/") or p.endswith(".md") for p in scope)
    if docs_only and not facts & HARD:
        builder = "haiku"
    elif piece.get("kind") == "docs" and piece.get("grade", 5) <= 2 and not facts & HARD:
        builder = "haiku"
    elif piece.get("tier", 0) >= 5 and facts & {"no_precedent", "goal_has_open_questions"}:
        builder = "fable"
    elif facts & HARD or piece.get("tier", 0) >= 4:
        builder = "opus"
    if builder is None or builder not in models:
        continue
    reviewer = "sonnet" if builder in ("haiku", "sonnet") else STRONGER[builder]
    if facts & HARD and builder in ("haiku", "sonnet"):
        reviewer = "opus"
    choice = {"builder": builder}
    if reviewer in models:
        choice["reviewer"] = reviewer
    out[piece["id"]] = choice
print(json.dumps(out))
