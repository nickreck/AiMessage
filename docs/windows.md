# Guild on Windows

The command line and the daemon run on Windows 10 (version 1809 or later) and Windows 11. The Mac app does not: on Windows you work from the terminal. Running `guild` with nothing after it prints the commands to use instead of opening an app.

## What you need

| Tool | Why | Installed by |
| --- | --- | --- |
| Git for Windows | Worktrees and branches; Claude Code also uses its Git Bash | `winget install Git.Git` |
| Go 1.26 or later | Builds `guild.exe` (there is no Windows release yet) | `winget install GoLang.Go` |
| GitHub CLI | Pull requests from `guild ship` | `winget install GitHub.cli` |
| Claude Code | The agent | `irm https://claude.ai/install.ps1 \| iex` |
| Python 3 (optional) | Only for commission checks | `winget install Python.Python.3.13` |

`scripts\windows\install-deps.ps1` checks each one and installs what is missing.

## Build and install

From the repository root, in PowerShell:

```powershell
powershell -ExecutionPolicy Bypass -File scripts\windows\install-deps.ps1
# open a new PowerShell window so the new tools are on PATH
powershell -ExecutionPolicy Bypass -File scripts\windows\build.ps1
guild setup
guild doctor
```

`build.ps1` builds `guild.exe` into `%LOCALAPPDATA%\Programs\Guild`, adds that folder to your user PATH and runs the Windows platform tests. Run it again after pulling to update; stop the daemon first (end `guild.exe` in Task Manager), because Windows will not replace a running program.

## How it differs from macOS

| Area | macOS | Windows |
| --- | --- | --- |
| Front end | Mac app and command line | Command line only |
| Terminals | PTY | ConPTY pseudoconsole |
| Daemon socket | `~/.guild/daemon/daemon.sock`, mode 0600 | Same path (Windows has Unix sockets since 10 1803); protected by your profile's permissions |
| Stopping an agent | Hang up, then kill its process group | Ends the whole process tree at once (`taskkill /T /F`) |
| Notifications | Notification Center | A Windows toast, shown as Windows PowerShell |
| Shell for installers and the shell helper | `/bin/sh`, `$SHELL` | PowerShell 7 if installed, else Windows PowerShell |
| Updates | `guild update` (Homebrew) | Pull and run `build.ps1` again |
| Skill secrets | Keychain (`keychain:`) | Use `env:` references |
| Memory embeddings | ONNX Runtime when bundled | Hash embeddings (ONNX Runtime is not wired up on Windows yet) |
| Grok Build | Homebrew cask | No installer; install it yourself and set its path |

The data folder is `%USERPROFILE%\.guild`. Keep `GUILD_HOME` short if you move it: the socket path must stay under 108 bytes.

## Known gaps

- No desktop app. The daemon's HTTP API (see [Daemon API](api.md)) is the same on every platform, so a Windows front end can be built on it later.
- Only the platform packages (`engine`, `procgroup`, `shell`, `ipc`) run their tests on Windows in CI. Much of the rest of the test suite still starts `/bin/sh` and needs work before it runs there.
- An agent started on Windows is ended by force; it gets no chance to save state first.
