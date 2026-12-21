# Guild for Windows (desktop app)

The Mac app's main window rebuilt for Windows. It is a [Wails](https://wails.io) program: a small Go
host that opens a WebView2 window and draws a React UI. It talks to the same daemon as the Mac app
and the command line, over the same API, so it adds no new state of its own.

```
 guild-app.exe ── WebView2 window (frontend/, React + TypeScript)
       │                    │ fetch, EventSource, WebSocket (token)
       └── bridge (Go) ─────┘ 127.0.0.1:random
              │  /v1/*  → the daemon's socket (event stream included)
              │  /attach → a terminal attach, frames over a WebSocket
              └─ starts `guild daemon` when nothing answers
```

The daemon listens only on a Unix socket, which a web view cannot reach, so `bridge/` serves a
loopback HTTP server that forwards to it. Every request needs the random token the bridge starts
with; the Wails page gets it from the Go side (`window.go.main.App.Connection()`), and only the
Wails origin may call it from another origin.

## Layout

| Path | Contents |
| --- | --- |
| `main.go` | The Wails window (Windows only), the bound `App` and the single-instance lock |
| `toast_windows.go` | Desktop notifications (a toast through Windows PowerShell) |
| `bridge/` | The loopback bridge to the daemon, with tests |
| `cmd/guild-web/` | Serves the UI and the bridge to an ordinary browser, on any platform, for working on the UI |
| `frontend/src/logic/` | Ported from the Mac app's AgentKit: navigation and grouping (`nav.ts`), the chat state (`chat.ts`), the ledger's words (`work.ts`). Keep them in step with the Swift files they name |
| `frontend/src/pages/` | The work page, an errand (chat and terminal), a commission, the start bar and sheets, Settings |
| `frontend/src/api/schema.ts` | Types generated from `api/openapi.json` (`npm run types`) |

## Building

`scripts\windows\build.ps1` does all of this and installs the result. By hand:

```powershell
cd apps\windows\frontend
npm ci; npm test; npm run build
cd ..
go mod tidy
go build -tags desktop,production -ldflags "-H windowsgui" -o guild-app.exe .
```

The `desktop,production` tags are what `wails build` would pass; the Wails CLI is not needed. The app
looks for `guild.exe` next to itself first, then on PATH, to start the daemon.

## Working on the UI without Windows

```bash
cd apps/windows/frontend && npm ci && npm run build
cd .. && go run ./cmd/guild-web -dist frontend/dist
```

Open the address it prints. It uses your real daemon (`GUILD_HOME` is honoured), so point it at a
test home when you try things. `npm run dev` with `-origin http://localhost:5173` gives hot reload;
open the Vite page with `?bridge=<bridge address>&token=<token>`.
