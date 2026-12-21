# Guild on Windows

The command line, the daemon and a desktop app run on Windows 10 (version 1809 or later) and Windows 11. The desktop app is the Mac app's main window rebuilt for Windows; start it from the Start menu (Guild) or by running `guild` with nothing after it.

## What you need

| Tool | Why | Installed by |
| --- | --- | --- |
| Git for Windows | Worktrees and branches; Claude Code also uses its Git Bash | `winget install Git.Git` |
| Go 1.26 or later | Builds `guild.exe` (there is no Windows release yet) | `winget install GoLang.Go` |
| GitHub CLI | Pull requests from `guild ship` | `winget install GitHub.cli` |
| Claude Code | The agent | `irm https://claude.ai/install.ps1 \| iex` |
| Node.js LTS | Builds the desktop app's UI | `winget install OpenJS.NodeJS.LTS` |
| WebView2 runtime | Draws the desktop app (built into Windows 11) | `winget install Microsoft.EdgeWebView2Runtime` |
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

`build.ps1` builds `guild.exe` and `guild-app.exe` into `%LOCALAPPDATA%\Programs\Guild`, adds that folder to your user PATH, adds Guild to the Start menu and runs the Windows tests. `-SkipApp` builds only the command line. Run it again after pulling to update; quit the app and stop the daemon first (end `guild.exe` in Task Manager), because Windows will not replace a running program.

## The desktop app

It has the Mac app's one window, laid out the same way and drawn with Windows 11's fonts and controls:

- **The work page**: every commission and errand, Needs me first, grouped by project, with the Show, Kind and Project filters, cards or a list, and the New commission, Quick errand and New errand buttons.
- **The work bar**: one pill per open item under the toolbar, with a filter button, while something is open.
- **Errands**: the conversation (your messages on the right, tool calls as rows you can open, Allow or Deny cards, question cards) with the model, permission mode, cost, tokens and context in the header; or the agent's own terminal. Ctrl+Shift+E switches between them.
- **Commissions**: decisions to make (answer a question, You decide, approve the plan or send it back), progress with the phase stepper, the deliverable, the agents, spend and budget, how involved to be, a message to the master and the activity; a Master page with the plan and its earlier versions; one page per piece; and the chat with the master in a side panel.
- **Settings**: General (engineer or domain expert, default model, chat or terminal, notifications), Appearance (the colour schemes) and Projects.

Keys are the Mac app's with Ctrl for Cmd: Ctrl+] and Ctrl+[ walk the bar, Ctrl+1 to Ctrl+9 jump, Ctrl+\ goes back to the work page, N starts an errand. A domain expert sees no key hints, as on the Mac.

Not in the app yet: Analytics, To-dos, History, the command palette, Memory, Mend a PR, Attach bug, the Ship sheet, compare and side-by-side lanes, attachments, the setup wizard and the Skills, Rubrics and Routing settings. Use the command line for those (`guild ship`, `guild todos`, `guild memory search`, `guild setup`).

How it is built is in [apps/windows/README.md](https://github.com/nickreck/Guild/blob/master/apps/windows/README.md).

## How it differs from macOS

| Area | macOS | Windows |
| --- | --- | --- |
| Front end | Mac app and command line | Desktop app (main window) and command line |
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

- The desktop app covers the main window only (see the list above).
- Only the platform packages (`engine`, `procgroup`, `shell`, `ipc`) and the app run their tests on Windows in CI. Much of the rest of the test suite still starts `/bin/sh` and needs work before it runs there.
- An agent started on Windows is ended by force; it gets no chance to save state first.
