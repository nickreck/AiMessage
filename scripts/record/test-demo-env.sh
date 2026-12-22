#!/usr/bin/env bash
# Checks the guards of scripts/demo-env.sh without the app, a login or the network:
#
#   scripts/record/test-demo-env.sh [path/to/demo-env.sh]
#
# "down" refuses a DEMO_DIR that is relative, empty, / or not a demo env, and kills and deletes
# nothing then; the PATH that "real" gives the agents finds no brew, npm or node, also in login
# shells. demo-env.sh runs with stand-in rm and pkill that only log their arguments, so even a
# broken guard deletes and kills nothing. The first failed check stops the run.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
script=$(cd "$(dirname "${1:-$here/../demo-env.sh}")" && pwd)/$(basename "${1:-demo-env.sh}")
tmp=$(mktemp -d)
trap '/bin/rm -rf "$tmp"' EXIT

fail() { echo "FAIL: $*" >&2; exit 1; }
pass() { echo "ok   $*"; }

# Stand-ins for rm and pkill: they log and do nothing.
mkdir -p "$tmp/stubs"
for tool in rm pkill; do
  printf '#!/bin/sh\necho "%s $*" >> "%s/calls"\n' "$tool" "$tmp" > "$tmp/stubs/$tool"
  chmod +x "$tmp/stubs/$tool"
done

# down_refuses NAME DEMO_DIR: "down" exits 2 and calls neither rm nor pkill.
down_refuses() {
  local name=$1 rc=0
  : > "$tmp/calls"
  DEMO_DIR=$2 PATH="$tmp/stubs:$PATH" "$script" down >"$tmp/out" 2>&1 || rc=$?
  [ "$rc" -eq 2 ] || fail "$name: down exited $rc, want 2 ($(cat "$tmp/out"))"
  [ ! -s "$tmp/calls" ] || fail "$name: down ran: $(tr '\n' ';' < "$tmp/calls")"
}

# (a) A folder that "up" did not make is left alone.
mkdir -p "$tmp/not-demo"; echo keep > "$tmp/not-demo/sentinel"
down_refuses "not a demo env" "$tmp/not-demo"
[ -f "$tmp/not-demo/sentinel" ] || fail "not a demo env: the sentinel file is gone"
pass "down refuses a folder without h/ and home/code/, and keeps it"

# (b) A relative DEMO_DIR.
down_refuses "relative" "relative/path"
pass "down refuses a relative DEMO_DIR"

# (c) / (with or without more slashes) and an empty DEMO_DIR.
down_refuses "root" "/"
down_refuses "root" "//"
down_refuses "empty" ""
pass "down refuses /, // and an empty DEMO_DIR"

# A real demo env is still taken down; a missing one is nothing to do.
mkdir -p "$tmp/demo/h" "$tmp/demo/home/code"
: > "$tmp/calls"
DEMO_DIR="$tmp/demo" PATH="$tmp/stubs:$PATH" "$script" down || fail "demo env: down exited $?"
grep -qx "rm -rf $tmp/demo" "$tmp/calls" || fail "demo env: down did not delete it ($(tr '\n' ';' < "$tmp/calls"))"
grep -q "^pkill -f /.*/(bin|realbin)/claude" "$tmp/calls" || fail "demo env: pkill pattern is not limited to the demo's claude"
DEMO_DIR="$tmp/missing" PATH="$tmp/stubs:$PATH" "$script" down || fail "missing: down exited $?"
pass "down deletes a demo env, kills only its claude, and does nothing for a missing one"

# (d) The agents' PATH finds claude and no brew, npm or node, in every kind of shell.
. "$here/demo-path.sh"
printf '#!/bin/sh\n' > "$tmp/claude"; chmod +x "$tmp/claude"
agent_path=$(demo_agent_path "$tmp/agents" "$tmp/claude")
for shell in "/bin/zsh" "/bin/zsh -l" "/bin/zsh -il" "/bin/bash -l" "/bin/sh -l"; do
  found=$(HOME="$tmp/agents/home" PATH="$agent_path" $shell -c 'command -v brew npm node' 2>/dev/null || true)
  [ -z "$found" ] || fail "$shell finds: $found"
  claude=$(HOME="$tmp/agents/home" PATH="$agent_path" $shell -c 'command -v claude' 2>/dev/null || true)
  [ "$claude" = "$tmp/agents/realbin/claude" ] || fail "$shell finds claude at '$claude'"
done
pass "the agents' PATH has claude and no brew, npm or node, also in login shells"
echo "all checks passed"
