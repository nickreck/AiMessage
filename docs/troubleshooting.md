# Troubleshooting

Start with:

```bash
aimessage doctor
aimessage status
aimessage tools
aimessage memory status
```

Doctor marks each check with a tick or a cross: `git`, `gh`, `claude`, `grok` (path and signed in or out), `memory` (and the embedder), `log` (the daemon log path) and `lazygit` (optional).

## An agent is "not found"

AiMessage looks at the `claude_path` or `grok_path` setting, then `AIMESSAGE_CLAUDE_BIN` or `AIMESSAGE_GROK_BIN`, then the names `claude`, `claude-code`, `grok`, `grok-build` on the daemon's path. A binary that does not identify as that product, and any binary named `agent`, is skipped; the error lists what was tried. Fix with `aimessage config set claude_path /full/path/claude`. Sign in with `claude auth login` or `grok login`.

## The daemon does not start

Every command that needs the daemon starts it on demand and waits about five seconds. If you see `daemon did not start`, run it in the foreground to read its errors:

```bash
aimessage daemon
```

The daemon logs to `~/.aimessage/logs/daemon.log` (`aimessage doctor` prints the path). The file is private (mode 0600), capped at 2 MB, and the two previous files are kept as `daemon.log.1` and `daemon.log.2`. It records startup and shutdown, session restore problems, usage-limit fallbacks and notification errors. A common message is `daemon already running`: another daemon owns the socket; `aimessage quit` stops it. Stale socket files are replaced automatically.

### Socket path too long

Unix socket paths are limited to 103 bytes on macOS. The socket is `<home>/daemon/daemon.sock`, so a long `AIMESSAGE_HOME` fails with `socket path is too long`. Use a shorter folder:

```bash
export AIMESSAGE_HOME=/tmp/aimessage
```

Set it everywhere you run AiMessage, including for the Mac app, or the app and the command line will talk to different daemons.

## Sessions show the wrong status

A status with source `fallback` (see `aimessage ls --json`) means the agent's hooks did not report. AiMessage guesses from output: recent output is `working`, silence is `waiting`. Hooks come from a per-session settings file passed to Claude with `--settings`. Check that:

- the agent is a recent Claude Code that supports hook settings, and your own settings do not disable hooks;
- the `aimessage` binary path in the hook command still exists (reinstalling or moving the app changes it; start a new session);
- for Grok, `aimessage memory wire` was run (Grok reads `~/.grok/hooks/aimessage.json`).

Hooks always fail open: a missing daemon never blocks the agent.

## The daemon is still running after I closed the app

You probably chose Quit When Finished: AiMessage stops once every session is done or waiting for you, and a session waiting for approval keeps it running until you answer. Run `aimessage quit --cancel` to keep it running, or `aimessage quit` to stop it now.

## Notifications do not appear

Check `notify` is true, that the app is allowed to notify in System Settings, and that you are not looking at the session (the focused session never notifies). When the Mac app is not running (no client on the events stream), the daemon posts the notification itself through `osascript`, honoring `notify` the same way; if that fails, `~/.aimessage/logs/daemon.log` says why. macOS may ask you to allow notifications from Script Editor or osascript the first time.

## Memory

- `aimessage memory status` shows `mode`. `read-only` means the database cannot be written; the reason is given and writes wait in `spool.jsonl` until it recovers. See [Memory](memory.md).
- Search finds only exact words: the hash embedder is active. Look at `embedder_detail` in the status for the `stage` and `reason`.
- **Embeddings stuck downloading or failed.** The model is about 137 MB and is fetched by the daemon in the background to `~/.aimessage/memory/models/nomic-embed-text-v1.5-q8-512/`. If `reason` says the runtime was not found, install or point at it with `AIMESSAGE_ONNXRUNTIME`. If the download failed (offline, proxy), it retries every 10 minutes; check the network, or download the two files elsewhere and set `AIMESSAGE_ONNX_MODEL_DIR`. `AIMESSAGE_NO_MODEL_DOWNLOAD` turns downloading off, and `AIMESSAGE_EMBEDDER=hash` turns ONNX off. A partial download is verified by checksum and discarded if wrong. Restart the daemon (`aimessage quit`) to retry at once.
- Hooks not wired: run `aimessage memory wire`. Look for `aimessage` entries in `~/.claude/settings.json` and `~/.grok/hooks/aimessage.json`.
- A project is ignored: `aimessage memory projects` prints `ignored: yes` when a `.memoryignore` or `projects.toml` rule matches.

## Budgets and spend

- Spend shows `unavailable`, or a total ends in `+`: a model has no price in the built-in list (`aimessage cost` names it). This is deliberate; it is never $0, and the tokens are still counted. For Grok, add a rate to `~/.aimessage/pricing.json`, see [Models and budget](models-and-budget.md). Token budgets work without prices.
- A budget never triggers: a value of 0 means no limit; keys must be `claude`, `grok` or `all`; only sessions started by AiMessage are counted.
- Starting a session says over budget: confirm to continue, or raise the limit with `aimessage config set monthly_budget.claude 100`.

## Shipping

`gh` must be signed in (`gh auth status`). Pull requests target the session's base branch, then the repository's default branch; pass `--base BRANCH` to choose another. Ship without `-m` needs a terminal to confirm, or `--yes` to take the draft.

## Analytics look empty

Live time needs `activity_log` on. History needs repos you added (`repo add`); run `aimessage analytics import` and see the counts it prints. Check `--idle` and `--no-history`.

## Where to look

| Thing | Location |
| --- | --- |
| Data folder | `~/.aimessage` (or `AIMESSAGE_HOME`) |
| Daemon log | `~/.aimessage/logs/daemon.log` (and `.1`, `.2`); `aimessage doctor` prints the path. Startup failures print to the terminal when you run `aimessage daemon` |
| Hook state | `~/.aimessage/state/` (per-session hook settings and rules files) |
| Claude transcripts | `~/.claude/projects/` |
| Memory spool and backups | `~/.aimessage/memory/` |
| Issue images | `~/.aimessage/issues/` |

To start completely fresh, `aimessage quit`, then move `~/.aimessage` aside. Worktrees live inside it, so commit or push first.

## Known limits

- **History import is Claude Code and Grok only.** AiMessage runs only those two agents, so history comes from Claude Code transcripts, Grok prompt logs and git, and only for repos you added with `repo add` or `repo clone`. Cursor history is not imported.
- **Issue images need a release upload.** They go to the `feedback-attachments` prerelease with `gh release upload`. If that fails the issue is still filed, but lists the images' local paths, which other people cannot open.
- **Search starts out simpler.** Memory uses the 8-bit quantized nomic-embed-text v1.5 at 512 dimensions. Until the runtime and the roughly 137 MB model are present, search uses hash embeddings plus full-text.
- **The automatic fallback model needs the agent to exit.** A session that prints a usage-limit message and stays open is not switched. Use Retry, or `aimessage switch`.
