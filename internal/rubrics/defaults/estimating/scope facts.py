import json
import sys


def under(scope, *prefixes):
    return any(p.startswith(prefixes) for p in scope)


RULES = [
    ("needs_real_processes_timing_or_network", lambda s: under(s, "internal/daemon")),
    ("changes_stored_data_or_schema", lambda s: under(s, "internal/store")),
    ("changes_public_api_or_cli", lambda s: under(s, "internal/cli", "docs/command-line.md", "api/openapi.json")),
    ("spans_layers", lambda s: under(s, "apps/mac") and under(s, "internal/")),
    ("changes_sandbox_or_readonly_limits", lambda s: under(s, "internal/guard", "internal/hooks", "internal/readonly")),
    ("calls_network_or_third_party", lambda s: under(s, "internal/github", "internal/ship", "internal/remote")),
    ("irreversible_or_publishes_outside", lambda s: under(s, ".github/workflows", "Casks", "scripts/release-decide.sh", "scripts/bump-")),
    ("adds_or_removes_dependency", lambda s: under(s, "go.mod", "apps/mac/Package.swift")),
]

doc = json.load(sys.stdin)
known = {f["id"] for f in doc.get("facts", [])}
out = {}
for piece in doc.get("pieces", []):
    scope = [(p[2:] if p.startswith("./") else p) for p in piece.get("scope", [])]
    facts = [fact for fact, applies in RULES if fact in known and applies(scope)]
    if facts:
        out[piece["id"]] = facts
print(json.dumps(out))
