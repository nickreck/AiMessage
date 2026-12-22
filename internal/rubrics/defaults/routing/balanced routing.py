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
# Nothing else picks a builder, so every piece gets one. If the model wanted cannot run, the next
# stronger one that can is used; a weaker one never is, so the piece is left for the owner instead.
LADDER = ["haiku", "sonnet", "opus"]


def effort(model, tier):
    if model == "haiku":
        return "low" if tier <= 1 else "medium"
    if model == "sonnet":
        return "low" if tier <= 2 else "medium" if tier == 3 else "high"
    if model == "opus":
        return "medium" if tier <= 4 else "high"
    return "medium"


def runnable(wanted, models):
    if wanted == "fable":
        if "fable" in models:
            return "fable"
        wanted = "opus"
    for m in LADDER[LADDER.index(wanted):]:
        if m in models:
            return m
    return None


doc = json.load(sys.stdin)
models = set(doc.get("models", []))
out = {}
for piece in doc.get("pieces", []):
    facts = set(piece.get("facts", []))
    tier = piece.get("tier", 0)
    scope = piece.get("scope", [])
    docs_only = bool(scope) and all(p.startswith("docs/") or p.endswith(".md") for p in scope)
    hard = bool(facts & HARD)
    if docs_only and not hard:
        wanted = "haiku"
    elif piece.get("kind") == "docs" and piece.get("grade", 5) <= 2 and not hard:
        wanted = "haiku"
    elif tier >= 5 and facts & {"no_precedent", "goal_has_open_questions"}:
        wanted = "fable"
    elif hard or tier >= 4:
        wanted = "opus"
    else:
        wanted = "sonnet"
    builder = runnable(wanted, models)
    if builder is None:
        continue
    reviewer = "sonnet" if builder in ("haiku", "sonnet") else builder
    if hard and builder in ("haiku", "sonnet"):
        reviewer = "opus"
    choice = {"builder": builder, "effort": effort(builder, tier)}
    if reviewer in models:
        choice["reviewer"] = reviewer
    out[piece["id"]] = choice
print(json.dumps(out))
