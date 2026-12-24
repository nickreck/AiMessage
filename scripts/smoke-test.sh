#!/usr/bin/env bash
# Functional smoke test for a built app bundle. Runs the bundle's own daemon against a
# throwaway GUILD_HOME, never your real ~/.guild, then launches the GUI binary.
#
#   scripts/smoke-test.sh [path/to/Some.app]     default: dist/Guild.app
#
# Environment:
#   EXPECT_VERSION   fail unless the daemon reports exactly this version
#   EXPECT_CLOUD_URL fail unless the daemon reports exactly this cloud address
#   SMOKE_GUI=0      skip the GUI launch check (no window server)
#   SMOKE_GUI_SECONDS  how long the GUI must stay alive (default 10)
set -euo pipefail
cd "$(dirname "$0")/.."

app=${1:-dist/Guild.app}
[ -d "$app" ] || { echo "no such app: $app" >&2; exit 2; }
app=$(cd "$app" && pwd)
cli="$app/Contents/MacOS/guild-cli"
gui="$app/Contents/MacOS/Guild"
[ -x "$cli" ] && [ -x "$gui" ] || { echo "$app is missing its binaries" >&2; exit 2; }

# Unix socket paths top out near 104 bytes, so the home lives directly under /tmp.
dir=$(mktemp -d /tmp/ac-smoke.XXXXXX)
home="$dir/h"
mkdir -p "$home" "$dir/bin" "$dir/w"
sock="$home/daemon/daemon.sock"
gui_pid=""

# A stand-in claude, as in DaemonFixture: reports signed in and idles when launched.
cat > "$dir/bin/claude" <<'STUB'
#!/bin/sh
case "$1" in
--version) echo claude 9.9.9;;
--help) echo "claude --model opus";;
auth) echo '{"loggedIn":true}';;
*) echo ready; sleep 60;;
esac
STUB
chmod +x "$dir/bin/claude"

# The daemon must never touch the real ~/.claude, ~/.claude.json or ~/.grok.
mkdir -p "$dir/home"
export HOME="$dir/home" GUILD_NO_WIRE=1
export GUILD_HOME="$home" GUILD_EMBEDDER=hash GUILD_CLAUDE_BIN="$dir/bin/claude"
export PATH="$dir/bin:/usr/bin:/bin:/usr/sbin:/sbin:$PATH"

api() { # method path [json-body]; prints the body, fails on a non-2xx status
  local method=$1 path=$2 body=${3:-} out code
  out=$(curl -sS --unix-socket "$sock" -X "$method" -H 'Content-Type: application/json' \
    ${body:+-d "$body"} -w '\n%{http_code}' "http://guild$path") || return 1
  code=${out##*$'\n'}
  [ "${code:0:1}" = 2 ] || { echo "FAIL $method $path -> $code: ${out%$'\n'*}" >&2; return 1; }
  printf '%s' "${out%$'\n'*}"
}
wait_healthy() {
  for _ in $(seq 1 100); do
    api GET /v1/health >/dev/null 2>&1 && return 0
    sleep 0.1
  done
  return 1
}
stop_daemon() {
  api POST /v1/quit '{}' >/dev/null 2>&1 || true
  for _ in $(seq 1 50); do
    api GET /v1/health >/dev/null 2>&1 || return 0
    sleep 0.1
  done
  echo "warning: the daemon in $home did not quit" >&2
}
cleanup() {
  [ -z "$gui_pid" ] || kill "$gui_pid" 2>/dev/null || true
  stop_daemon
  [ "${KEEP_SMOKE_DIR:-0}" = 1 ] && return 0
  # A process the app or daemon started (brew writes its cache under the temp
  # HOME) can still be writing as the daemon quits, which makes rm fail with
  # "Directory not empty". Retry, and never let tidying up fail a test that
  # passed: under `set -e` a failing rm here would turn the exit status to 1.
  for _ in 1 2 3 4 5 6 7 8 9 10; do
    rm -rf "$dir" 2>/dev/null && return 0
    sleep 0.5
  done
  echo "warning: could not remove $dir" >&2
  return 0
}
trap cleanup EXIT

fail=0
step() { echo "== $*"; }
check() { # description command...
  local what=$1; shift
  if "$@" >/dev/null; then echo "ok   $what"; else echo "FAIL $what" >&2; fail=1; fi
}

step "daemon ($cli)"
(cd "$dir/w" && exec "$cli" daemon >"$dir/daemon.out" 2>&1) &
daemon_pid=$!
if ! wait_healthy; then
  echo "FAIL the daemon did not become healthy" >&2
  cat "$dir/daemon.out" >&2 || true
  exit 1
fi
echo "ok   daemon healthy (pid $daemon_pid)"

health=$(api GET /v1/health)
version=$(printf '%s' "$health" | jq -r .version)
echo "     version $version"
if [ -n "${EXPECT_VERSION:-}" ]; then
  [ "$version" = "$EXPECT_VERSION" ] && echo "ok   version is $EXPECT_VERSION" || { echo "FAIL version $version, expected $EXPECT_VERSION" >&2; fail=1; }
fi
if [ -n "${EXPECT_CLOUD_URL:-}" ]; then
  cloud_address=$(api GET /v1/cloud | jq -r .url) || cloud_address="(no answer)"
  [ "$cloud_address" = "$EXPECT_CLOUD_URL" ] && echo "ok   cloud address is $EXPECT_CLOUD_URL" || { echo "FAIL cloud address $cloud_address, expected $EXPECT_CLOUD_URL" >&2; fail=1; }
fi
check "GET /v1/models" api GET /v1/models
check "GET /v1/repos" api GET /v1/repos
check "GET /v1/sessions" api GET /v1/sessions
check "GET /v1/settings" api GET /v1/settings
pre=$(api POST /v1/sessions/preflight '{"repo":"","model":"opus","tool":"claude","name":"smoke","no_repo":true,"new_branch":true,"confirm_budget":false}') || { echo "FAIL preflight" >&2; fail=1; }
[ -z "${pre:-}" ] || echo "ok   POST /v1/sessions/preflight (no repo)"
check "guild-cli doctor" "$cli" doctor
check "guild-cli version" "$cli" version

step "stop the daemon"
stop_daemon
wait "$daemon_pid" 2>/dev/null || true
echo "ok   daemon stopped"

if [ "${SMOKE_GUI:-1}" = 1 ]; then
  secs=${SMOKE_GUI_SECONDS:-10}
  step "launch the GUI for ${secs}s"
  "$gui" >"$dir/gui.out" 2>&1 &
  gui_pid=$!
  alive=1
  for _ in $(seq 1 "$secs"); do
    sleep 1
    kill -0 "$gui_pid" 2>/dev/null || { alive=0; break; }
  done
  if [ "$alive" = 1 ]; then
    echo "ok   GUI still running after ${secs}s"
    # The app starts its own daemon from the bundle when none is running.
    if api GET /v1/health >/dev/null 2>&1; then echo "ok   the GUI started its daemon in the temp home"
    else echo "FAIL the GUI did not start a daemon" >&2; fail=1; fi
  else
    echo "FAIL the GUI exited early" >&2; tail -20 "$dir/gui.out" >&2; fail=1
  fi
  kill "$gui_pid" 2>/dev/null || true
  wait "$gui_pid" 2>/dev/null || true
  gui_pid=""
else
  echo "-- GUI launch skipped"
fi

if [ "$fail" != 0 ]; then echo "smoke test FAILED" >&2; exit 1; fi
echo "smoke test passed"
