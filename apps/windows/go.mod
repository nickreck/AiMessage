module github.com/nickreck/guild/apps/windows

go 1.26.0

require (
	github.com/coder/websocket v1.8.17
	github.com/nickreck/guild v0.0.0
	github.com/wailsapp/wails/v2 v2.17.4
)

replace github.com/nickreck/guild => ../..
