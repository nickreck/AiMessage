#!/bin/bash
# Moves this Mac from the app under its earlier name to Guild, keeping everything:
# sessions, commissions, to-dos, memory, settings, worktrees and the repository checkout.
#
#   DRY_RUN=1 scripts/migrate-to-guild.sh     print the plan, change nothing
#   scripts/migrate-to-guild.sh               do it (waits $DELAY seconds first, default 20)
#
# Run it from a normal Terminal, not from inside a Guild session: it stops the daemon, and that ends
# the sessions running under it. Everything it does is written to ~/.guild-migration.log. The
# databases are copied to ~/guild-migration-backup-<time>/ before any change, so nothing is lost
# if a step fails; a failing step stops the script before the next one.
#
# Skill secrets in the Keychain need no step: Guild copies each one to its new name the first time
# it reads it. macOS permissions (Screen Recording, Accessibility, notifications) belong to the
# app's identity and have to be granted to Guild once.
set -u
DRY="${DRY_RUN:-0}"
LOG="$HOME/.guild-migration.log"
[ "$DRY" = 1 ] || exec > >(tee -a "$LOG") 2>&1

OLD="$HOME/.aimessage"
NEW="$HOME/.guild"
OLD_PREVIEW="$HOME/.aimessage-preview"
NEW_PREVIEW="$HOME/.guild-preview"
OLD_BUNDLE="com.nickreck.aimessage"
NEW_BUNDLE="com.nickreck.guild"
# The checkout of the repository. Set CHECKOUT_OLD/CHECKOUT_NEW if yours is somewhere else.
CHECKOUT_OLD="${CHECKOUT_OLD:-$HOME/gh/aimessage}"
CHECKOUT_NEW="${CHECKOUT_NEW:-$HOME/gh/guild}"
REMOTE_NEW="${REMOTE_NEW:-https://github.com/nickreck/Guild.git}"
OLD_KEY="github.com/nickreck/aimessage"
NEW_KEY="github.com/nickreck/guild"
BK="$HOME/guild-migration-backup-$(date +%Y%m%d-%H%M%S)"

say() { echo "[$(date +%T)] $*"; }
fail() { say "STOP: $*"; say "Nothing after this step was changed. Your backup is in $BK (if it was made)."; exit 1; }
do_() { if [ "$DRY" = 1 ]; then say "would run: $*"; else "$@" || fail "$* failed"; fi; }
daemon_up() { curl -s --max-time 1 --unix-socket "$1" http://x/v1/health >/dev/null 2>&1; }

command -v sqlite3 >/dev/null || fail "sqlite3 is not installed"
command -v brew >/dev/null || fail "Homebrew is not installed"

say "==== Guild migration (dry run: $DRY) ===="
[ "$DRY" = 1 ] || sleep "${DELAY:-20}"

if [ ! -d "$OLD" ] && [ -d "$NEW" ]; then
  say "$NEW already exists and $OLD does not: the data is already moved"
elif [ ! -d "$OLD" ]; then
  fail "$OLD does not exist: there is nothing to migrate"
elif [ -e "$NEW" ] && [ ! -L "$NEW" ]; then
  fail "$NEW already exists next to $OLD: move one of them away first, so no data is overwritten"
fi

# 1. stop the daemon and the app: they own the databases
for sock in "$OLD/daemon/daemon.sock" "$OLD_PREVIEW/daemon/daemon.sock"; do
  [ -S "$sock" ] || continue
  if [ "$DRY" = 1 ]; then say "would stop the daemon on $sock"; continue; fi
  say "stopping the daemon on $sock"
  curl -s --max-time 5 --unix-socket "$sock" -X POST -H 'Content-Type: application/json' -d '{"when":"now"}' http://x/v1/quit >/dev/null
  for _ in $(seq 1 120); do daemon_up "$sock" || break; sleep 0.5; done
  daemon_up "$sock" && fail "the daemon on $sock would not stop"
done
if [ "$DRY" != 1 ]; then
  osascript -e "tell application id \"$OLD_BUNDLE\" to quit" >/dev/null 2>&1 || true
  osascript -e "tell application id \"$OLD_BUNDLE.preview\" to quit" >/dev/null 2>&1 || true
  sleep 2
fi

# 2. back up before touching anything
if [ -d "$OLD" ]; then
  if [ "$DRY" = 1 ]; then
    say "would copy the databases, memory/projects.toml and the app settings to $BK"
  else
    mkdir -p "$BK" || fail "cannot make $BK"
    for f in aimessage.db memory/memory.db; do
      [ -f "$OLD/$f" ] || continue
      sqlite3 "$OLD/$f" ".backup '$BK/$(basename "$f")'" || fail "backup of $f failed"
    done
    [ ! -f "$OLD/memory/projects.toml" ] || cp "$OLD/memory/projects.toml" "$BK/"
    defaults export "$OLD_BUNDLE" "$BK/app-settings.plist" 2>/dev/null || true
    say "backed up to $BK"
  fi
fi

# 3. the data folder, and the database named after the product (with the files SQLite keeps beside it)
move_home() { # old new
  local o="$1" n="$2"
  [ -d "$o" ] && [ ! -L "$o" ] || return 0
  do_ mv "$o" "$n"
  for suffix in "" -wal -shm; do
    if [ -f "$n/aimessage.db$suffix" ] && [ ! -e "$n/guild.db$suffix" ]; then do_ mv "$n/aimessage.db$suffix" "$n/guild.db$suffix"; fi
  done
  [ "$DRY" = 1 ] || say "moved $o -> $n"
}
move_home "$OLD" "$NEW"
move_home "$OLD_PREVIEW" "$NEW_PREVIEW"
# The worktree folders are named after the repository.
if [ -d "$NEW/worktrees/aimessage" ] && [ ! -e "$NEW/worktrees/guild" ]; then do_ mv "$NEW/worktrees/aimessage" "$NEW/worktrees/guild"; fi

# 4. the checkout and the links of every worktree that belongs to it
moved=0
if [ -d "$CHECKOUT_OLD" ] && [ ! -e "$CHECKOUT_NEW" ]; then
  do_ mv "$CHECKOUT_OLD" "$CHECKOUT_NEW" && moved=1 && { [ "$DRY" = 1 ] || say "renamed $CHECKOUT_OLD -> $CHECKOUT_NEW"; }
elif [ ! -e "$CHECKOUT_OLD" ] && [ -d "$CHECKOUT_NEW" ]; then
  moved=1; say "$CHECKOUT_NEW is already in place"
else
  say "not renaming the checkout: $CHECKOUT_OLD and $CHECKOUT_NEW are not in the expected state"
fi
if [ "$moved" = 1 ] && [ "$DRY" != 1 ]; then
  (cd "$CHECKOUT_NEW" && git remote set-url origin "$REMOTE_NEW") && say "origin is now $REMOTE_NEW"
  dirs=$(find "$NEW/worktrees/guild" -mindepth 1 -maxdepth 1 -type d 2>/dev/null)
  # shellcheck disable=SC2086
  (cd "$CHECKOUT_NEW" && git worktree repair $dirs) && say "worktrees repaired"
elif [ "$DRY" = 1 ]; then
  say "would set origin to $REMOTE_NEW and run git worktree repair for every folder in $NEW/worktrees/guild"
fi

# 5. what the app remembers: paths into the data folder and the checkout, repository names, the issue repository
DB="$NEW/guild.db"
if [ -f "$DB" ] || [ "$DRY" = 1 ]; then
  if [ "$DRY" = 1 ]; then
    say "would rewrite paths and repository names in $DB"
  else
    sqlite3 -cmd ".timeout 20000" "$DB" <<SQL || fail "the app database could not be updated"
BEGIN;
UPDATE sessions SET worktree = replace(replace(worktree, '/.aimessage/', '/.guild/'), '/worktrees/aimessage/', '/worktrees/guild/');
UPDATE sessions SET repo_path = replace(repo_path, '$CHECKOUT_OLD', '$CHECKOUT_NEW');
UPDATE work SET integration_worktree = replace(replace(integration_worktree, '/.aimessage/', '/.guild/'), '/worktrees/aimessage/', '/worktrees/guild/');
UPDATE work_pieces SET worktree = replace(replace(worktree, '/.aimessage/', '/.guild/'), '/worktrees/aimessage/', '/worktrees/guild/');
UPDATE history_files SET path = replace(path, '$CHECKOUT_OLD', '$CHECKOUT_NEW');
UPDATE sessions SET repo='guild' WHERE repo='aimessage';
UPDATE activity SET repo='guild' WHERE repo='aimessage';
UPDATE todos SET repo='guild' WHERE repo='aimessage';
UPDATE history_activity SET repo='guild' WHERE repo='aimessage';
UPDATE facts SET repo='guild' WHERE repo='aimessage';
UPDATE memory_events SET repo='guild' WHERE repo='aimessage';
UPDATE meetings SET repo='guild' WHERE repo='aimessage';
UPDATE work SET repo='guild' WHERE repo='aimessage';
UPDATE dismissed_issues SET repo='nickreck/Guild' WHERE repo='nickreck/AiMessage';
UPDATE kv SET value = replace(value, 'nickreck/AiMessage', 'nickreck/Guild') WHERE key = 'config';
COMMIT;
SQL
    say "app database updated: $(sqlite3 "$DB" 'select count(*) from sessions') sessions"
  fi
fi

# 6. memory: the project key follows the repository's new address, and the old address stays part of the same project
MEM="$NEW/memory/memory.db"
TOML="$NEW/memory/projects.toml"
if [ "$DRY" = 1 ]; then
  say "would move the memory project $OLD_KEY to $NEW_KEY in $MEM and projects.toml"
elif [ -f "$MEM" ]; then
  sqlite3 -cmd ".timeout 20000" "$MEM" "UPDATE OR IGNORE nodes SET project_key='$NEW_KEY' WHERE project_key='$OLD_KEY'; UPDATE OR IGNORE excerpts SET project_key='$NEW_KEY' WHERE project_key='$OLD_KEY';" \
    || fail "the memory database could not be updated"
  say "memory: $(sqlite3 "$MEM" "select count(*) from nodes where project_key='$NEW_KEY'") records under $NEW_KEY, $(sqlite3 "$MEM" "select count(*) from nodes where project_key='$OLD_KEY'") left under the old key"
  if [ -f "$TOML" ] && grep -q "\"$OLD_KEY\"" "$TOML" && ! grep -q "key = \"$NEW_KEY\"" "$TOML"; then
    sed -i '' -E -e "s#^key = \"$OLD_KEY\"#key = \"$NEW_KEY\"#" -e 's#^name = "aimessage"#name = "guild"#' \
      -e "s#^(repos = \\[.*)\\]#\\1, \"$NEW_KEY\"]#" "$TOML" && say "projects.toml: the old and the new address are one project"
  elif [ ! -f "$TOML" ] || ! grep -q "\"$NEW_KEY\"" "$TOML"; then
    cat >>"$TOML" <<TOML

# The repository was renamed to Guild: its old and new addresses are one project.
[[project]]
key = "$NEW_KEY"
name = "guild"
repos = ["$OLD_KEY", "$NEW_KEY"]
TOML
    say "projects.toml maps the old address to the new project"
  fi
fi

# 7. the app's own settings (window sizes, key style, last selections), stored per bundle id
for pair in "$OLD_BUNDLE:$NEW_BUNDLE" "$OLD_BUNDLE.preview:$NEW_BUNDLE.preview"; do
  o="${pair%%:*}"; n="${pair#*:}"
  defaults read "$o" >/dev/null 2>&1 || continue
  if defaults read "$n" >/dev/null 2>&1; then say "app settings for $n exist already: left alone"; continue; fi
  if [ "$DRY" = 1 ]; then say "would copy the app settings $o -> $n"; else
    defaults export "$o" - | defaults import "$n" - && say "app settings copied $o -> $n"
  fi
done

# 8. swap the app. Never use --zap: it deletes the data folders.
if brew list --cask aimessage >/dev/null 2>&1; then do_ brew uninstall --cask aimessage; fi
if brew tap | grep -qx "nickreck/aimessage"; then do_ brew untap nickreck/aimessage; fi
brew tap | grep -qx "nickreck/guild" || do_ brew tap nickreck/guild https://github.com/nickreck/Guild
do_ brew install --cask nickreck/guild/guild

# 9. wire memory for Guild (removes the old hooks and MCP entries), then check
if [ "$DRY" = 1 ]; then
  say "would run: guild setup --yes, then check the install"
else
  guild setup --yes || fail "guild setup failed; run it by hand"
  guild version
  guild doctor || true
  left=$(grep -l "aimessage" "$HOME/.claude/settings.json" "$HOME/.claude.json" "$HOME/.grok/mcp.json" "$HOME/.grok/hooks/"*.json 2>/dev/null | wc -l | tr -d ' ')
  say "config files that still mention the old name: $left (0 is right; project paths in ~/.claude.json history may remain)"
  # The old location is a link to the new folder until nothing needs it. Remove it when you are happy.
  [ -d "$NEW" ] && [ ! -e "$OLD" ] && ln -s "$NEW" "$OLD" && say "left a link $OLD -> $NEW for agents that are still running; remove it once they are closed"
  open -a Guild
  say "done. Grant Guild the macOS permissions it asks for (Screen Recording, Accessibility, notifications)."
fi
exit 0
