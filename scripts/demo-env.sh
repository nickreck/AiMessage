#!/usr/bin/env bash
# Starts a throwaway aimessage (own HOME, own AIMESSAGE_HOME, three demo git repos, a stand-in
# claude) and seeds it with demo sessions, for README screenshots and recordings.
# Nothing here touches your real ~/.aimessage, ~/.claude or ~/.grok.
#
#   scripts/demo-env.sh up [path/to/AiMessage.app]   prints the env to eval, leaves the daemon running
#   scripts/demo-env.sh down                        stops the daemon and deletes the demo dir
set -euo pipefail
cd "$(dirname "$0")/.."
dir=${DEMO_DIR:-/tmp/ac-demo}

case ${1:-up} in
down)
  if [ -S "$dir/h/daemon/daemon.sock" ]; then
    curl -sS --unix-socket "$dir/h/daemon/daemon.sock" -X POST -d '{}' http://aimessage/v1/quit >/dev/null 2>&1 || true
    sleep 1
  fi
  pkill -f "$dir/" 2>/dev/null || true
  rm -rf "$dir"; exit 0;;
esac

app=${2:-/Applications/AiMessage.app}
cli="$app/Contents/MacOS/aimessage-cli"
home="$dir/h"; sock="$home/daemon/daemon.sock"
[ -x "$cli" ] || { echo "no such app: $app" >&2; exit 2; }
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

export HOME="$dir/home" AIMESSAGE_NO_WIRE=1 AIMESSAGE_HOME="$home" AIMESSAGE_EMBEDDER=hash
export AIMESSAGE_CLAUDE_BIN="$dir/bin/claude" PATH="$dir/bin:$PATH"
git config --global user.name Demo; git config --global user.email demo@example.com
git config --global init.defaultBranch main

for r in storefront billing-api docs-site; do
  p="$dir/home/code/$r"; mkdir -p "$p"; (cd "$p" && git init -q && echo "# $r" > README.md && git add . && git commit -qm "Initial commit")
done

(cd "$dir" && exec "$cli" daemon >"$dir/daemon.out" 2>&1) &
for _ in $(seq 1 100); do curl -fsS --unix-socket "$sock" http://aimessage/v1/health >/dev/null 2>&1 && break; sleep 0.1; done

api() { curl -sS --unix-socket "$sock" -X "$1" -H 'Content-Type: application/json' ${3:+-d "$3"} "http://aimessage$2"; }
"$cli" repo add "$dir/home/code/storefront" storefront >/dev/null
"$cli" repo add "$dir/home/code/billing-api" billing-api >/dev/null
"$cli" repo add "$dir/home/code/docs-site" docs-site >/dev/null

new() { "$cli" new -d -r "$1" -n "$2" -t claude "$3" >/dev/null; }
new storefront "Fix flaky checkout test" "fix the flaky checkout test"
new billing-api "Webhook retries" "add retry to the webhook sender"
new docs-site "Dark mode" "add dark mode to the docs site"
# The newer UIs: a read-only session and a Quick session.
# Older builds ignore or reject these fields, so a failure here must not stop the demo.
api POST /v1/sessions '{"repo":"storefront","name":"Audit checkout (read-only)","tool":"claude","policy":"readonly","prompt":"flaky review of the checkout code"}' >/dev/null 2>&1 || echo "demo: read-only session not seeded" >&2
api POST /v1/sessions '{"name":"Quick question","tool":"claude","role":"quick","no_repo":true,"prompt":"document webhook signing"}' >/dev/null 2>&1 || echo "demo: quick session not seeded" >&2
sleep 3
cat <<ENV
export HOME="$dir/home" AIMESSAGE_NO_WIRE=1 AIMESSAGE_HOME="$home" AIMESSAGE_EMBEDDER=hash AIMESSAGE_CLAUDE_BIN="$dir/bin/claude" PATH="$dir/bin:\$PATH"
ENV
