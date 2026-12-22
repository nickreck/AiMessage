#!/usr/bin/env bash
# Starts a throwaway guild (own HOME, own GUILD_HOME, three small demo git repos, a stand-in
# claude) and seeds it with demo errands, for screenshots and the GIF walkthroughs
# (docs/development.md, "Recording the GIF walkthroughs").
# Nothing here touches your real ~/.guild, ~/.claude or ~/.grok.
#
#   scripts/demo-env.sh up [path/to/Guild.app]     prints the env to eval, leaves the daemon running
#   scripts/demo-env.sh real [path/to/Guild.app]   restarts the demo daemon on the real claude, signed in
#                                                     inside the demo HOME first (HOME=$DEMO_DIR/home claude
#                                                     auth login): Haiku for every agent, a $1 budget per
#                                                     commission, only claude and the system tools on
#                                                     the agents' PATH
#   scripts/demo-env.sh down                        stops the daemon, signs the demo claude out and
#                                                     deletes the demo dir
#
# DEMO_DIR (default /tmp/ac-demo) must be an absolute path other than /. "down" deletes only a
# folder that "up" made (it has h/ and home/code/), and "up" replaces only such a folder or an
# empty one. scripts/record/test-demo-env.sh checks these guards.
set -euo pipefail
cd "$(dirname "$0")/.."
. scripts/record/demo-path.sh
dir=${DEMO_DIR-/tmp/ac-demo}
while [ "${dir%/}" != "$dir" ]; do dir=${dir%/}; done
case $dir in
/?*) ;;
*) echo "DEMO_DIR must be an absolute path other than /, not '${DEMO_DIR-}'" >&2; exit 2;;
esac
home="$dir/h"; sock="$home/daemon/daemon.sock"
app=${2:-/Applications/Guild.app}
cli="$app/Contents/MacOS/guild-cli"

# is_demo_dir: the folder is one that "up" made.
is_demo_dir() { [ -d "$dir/h" ] && [ -d "$dir/home/code" ]; }

quit_daemon() {
  if [ -S "$sock" ]; then
    curl -sS --unix-socket "$sock" -X POST -d '{}' http://guild/v1/quit >/dev/null 2>&1 || true
    sleep 1
  fi
}

# start_daemon runs the app's daemon with the environment exported so far and waits for it.
start_daemon() {
  (cd "$dir" && exec "$cli" daemon >>"$dir/daemon.out" 2>&1) &
  for _ in $(seq 1 100); do
    curl -fsS --unix-socket "$sock" http://guild/v1/health >/dev/null 2>&1 && return
    sleep 0.1
  done
  echo "the demo daemon did not start; see $dir/daemon.out" >&2
  exit 1
}

case ${1:-up} in
down)
  [ -e "$dir" ] || exit 0
  is_demo_dir || { echo "$dir is not a demo env (no h/ and home/code/ in it); nothing stopped or deleted" >&2; exit 2; }
  quit_daemon
  if [ -f "$dir/home/.claude/.credentials.json" ] && command -v claude >/dev/null; then
    HOME="$dir/home" claude auth logout >/dev/null 2>&1 || true
  fi
  # Only the agents the demo started: they run from its bin/ (stand-in) or realbin/ (real).
  pkill -f "$(printf '%s' "$dir" | sed 's/[][\.*^$+?(){}|]/\\&/g')/(bin|realbin)/claude( |$)" 2>/dev/null || true
  rm -rf "$dir"; exit 0;;
real)
  [ -x "$cli" ] || { echo "no such app: $app" >&2; exit 2; }
  [ -d "$dir/home" ] || { echo "no demo env in $dir; run scripts/demo-env.sh up first" >&2; exit 2; }
  claude=$(command -v claude) || { echo "claude is not installed" >&2; exit 2; }
  if ! HOME="$dir/home" "$claude" auth status 2>/dev/null | grep -q '"loggedIn": *true'; then
    echo "sign in inside the demo first: HOME=$dir/home claude auth login" >&2; exit 2
  fi
  quit_daemon
  agent_path=$(demo_agent_path "$dir" "$claude")
  export HOME="$dir/home" GUILD_NO_WIRE=1 GUILD_HOME="$home" GUILD_EMBEDDER=hash
  export GUILD_CLAUDE_BIN="$dir/realbin/claude" PATH="$agent_path"
  start_daemon
  for key in model work_planner_model work_manager_model work_worker_model work_reviewer_model; do
    "$cli" config set "$key" haiku >/dev/null
  done
  "$cli" config set work_reviewer_effort low >/dev/null
  "$cli" config set work_cost_cap_usd 1 >/dev/null
  haiku='[{"model":"haiku","effort":"low"}]'
  "$cli" config set work_routing "{\"1\":$haiku,\"2\":$haiku,\"3\":$haiku,\"4\":$haiku,\"5\":$haiku}" >/dev/null
  cat <<ENV
export HOME="$HOME" GUILD_NO_WIRE=1 GUILD_HOME="$home" GUILD_EMBEDDER=hash GUILD_CLAUDE_BIN="$GUILD_CLAUDE_BIN" PATH="$PATH"
ENV
  exit 0;;
esac

[ -x "$cli" ] || { echo "no such app: $app" >&2; exit 2; }
if [ -e "$dir" ] && ! is_demo_dir && [ -n "$(ls -A "$dir")" ]; then
  echo "$dir is not a demo env and not empty; choose another DEMO_DIR" >&2; exit 2
fi
rm -rf "$dir"; mkdir -p "$home" "$dir/bin" "$dir/home/code"

# A stand-in claude: identifies as claude, then draws a believable session and idles.
cat > "$dir/bin/claude" <<'STUB'
#!/bin/sh
case "$1" in
--version) echo "2.1.0 (Claude Code)"; exit;;
--help) echo "claude --model opus"; exit;;
auth) echo '{"loggedIn":true}'; exit;;
esac
for last; do :; done
b=$(printf '\033[1m'); d=$(printf '\033[2m'); g=$(printf '\033[32m'); c=$(printf '\033[36m'); r=$(printf '\033[0m')
printf '\n%s> %s%s\n\n' "$b" "$last" "$r"
sleep 1
case "$last" in
*flaky*) printf '%s●%s Read(%scheckout.test.ts%s)\n%s●%s Bash(%snpm test -- --repeat 50%s)\n  %s⎿  3 of 50 runs failed: timeout waiting for cart total%s\n%s●%s Update(%stests/checkout.test.ts%s)\n  %s⎿  Replaced the fixed sleep with waitFor(cartTotal)%s\n' $g $r $d $r $g $r $d $r $d $r $g $r $d $r $d $r;;
*retry*) printf '%s●%s Read(%ssrc/webhooks/sender.go%s)\n%s●%s I can retry with backoff, or move failed sends to a queue.\n\n  Which do you want?\n   1. Exponential backoff, 5 attempts\n   2. Dead-letter queue\n' $g $r $d $r $g $r;;
*dark*) printf '%s●%s Read(%ssrc/theme.css%s)\n%s●%s Update(%ssrc/theme.css%s)\n  %s⎿  Added prefers-color-scheme variables for text, surface and code blocks%s\n%s●%s Bash(%snpm run build%s)\n  %s⎿  built in 2.1s, 0 warnings%s\n' $g $r $d $r $g $r $d $r $d $r $g $r $d $r $d $r;;
*rate*) printf '%s●%s Read(%ssrc/middleware/auth.go%s)\n%s●%s Write(%ssrc/middleware/ratelimit.go%s)\n  %s⎿  Token bucket per API key, 100 requests a minute%s\n%s●%s Bash(%sgo test ./...%s)\n  %s⎿  ok  billing-api  0.41s%s\n' $g $r $d $r $g $r $d $r $d $r $g $r $d $r $d $r;;
*document*|*signing*) printf '%s●%s Read(%sdocs/webhooks.md%s)\n%s●%s Update(%sdocs/webhooks.md%s)\n  %s⎿  Added a section on verifying HMAC signatures, with a worked example%s\n' $g $r $d $r $g $r $d $r $d $r;;
*) printf '%s●%s Working on it...\n' $g $r;;
esac
sleep 3600
STUB
chmod +x "$dir/bin/claude"

export HOME="$dir/home" GUILD_NO_WIRE=1 GUILD_HOME="$home" GUILD_EMBEDDER=hash
export GUILD_CLAUDE_BIN="$dir/bin/claude" PATH="$dir/bin:$PATH"
git config --global user.name Demo; git config --global user.email demo@example.com
git config --global init.defaultBranch main

for r in storefront billing-api docs-site; do
  p="$dir/home/code/$r"; mkdir -p "$p"; (cd "$p" && git init -q && echo "# $r" > README.md && git add . && git commit -qm "Initial commit")
done
# Some text for a real agent (see "real") to edit: demo tasks stay Markdown, so no agent
# reaches for a toolchain.
code="$dir/home/code"
printf '# docs-site\n\nThe docs for the storefront.\n\n## Reading it\n\nOpen index.html in a browser.\n' > "$code/docs-site/README.md"
(cd "$code/docs-site" && git commit -qam "Docs intro")

start_daemon
"$cli" repo add "$dir/home/code/storefront" storefront >/dev/null
"$cli" repo add "$dir/home/code/billing-api" billing-api >/dev/null
"$cli" repo add "$dir/home/code/docs-site" docs-site >/dev/null

new() { "$cli" new -d -r "$1" -n "$2" -t claude "$3" >/dev/null; }
new storefront "Fix flaky checkout test" "fix the flaky checkout test"
new billing-api "Webhook retries" "add retry to the webhook sender"
new docs-site "Dark mode" "add dark mode to the docs site"
sleep 3
cat <<ENV
export HOME="$dir/home" GUILD_NO_WIRE=1 GUILD_HOME="$home" GUILD_EMBEDDER=hash GUILD_CLAUDE_BIN="$dir/bin/claude" PATH="$dir/bin:\$PATH"
ENV
