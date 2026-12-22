//go:build windows

// Command guild-app is Guild's desktop app for Windows: the Mac app's main
// window drawn in a WebView2 window by Wails, talking to the same daemon.
package main

import (
	"context"
	"embed"
	"errors"
	"log"
	"os"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/nickreck/guild/apps/windows/bridge"
)

//go:embed all:frontend/dist
var assets embed.FS

// App is bound into the page as window.go.main.App.
type App struct {
	ctx    context.Context
	bridge *bridge.Bridge
}

// Connection tells the page where the bridge listens and its token.
func (a *App) Connection() map[string]string {
	return map[string]string{"url": a.bridge.URL, "token": a.bridge.Token}
}

// ChooseFolder opens Windows' folder picker and returns the folder chosen, or "" when the person cancels.
// start is where it opens; it is ignored when it does not exist.
func (a *App) ChooseFolder(title, start string) (string, error) {
	if a.ctx == nil {
		return "", errors.New("the window is not ready yet")
	}
	if st, err := os.Stat(start); err != nil || !st.IsDir() {
		start = ""
	}
	return wruntime.OpenDirectoryDialog(a.ctx, wruntime.OpenDialogOptions{Title: title, DefaultDirectory: start, CanCreateDirectories: true})
}

// SetTitle changes the window title (the open commission or errand).
func (a *App) SetTitle(title string) {
	if a.ctx != nil {
		wruntime.WindowSetTitle(a.ctx, title)
	}
}

func main() {
	b, err := bridge.Start(bridge.Options{
		Origins: []string{"http://wails.localhost", "https://wails.localhost", "wails://wails", "wails://wails.localhost"},
		Notify:  toast,
	})
	if err != nil {
		log.Fatal(err)
	}
	defer b.Close()
	app := &App{bridge: b}
	err = wails.Run(&options.App{
		Title:            "Guild",
		Width:            1320,
		Height:           860,
		MinWidth:         860,
		MinHeight:        560,
		BackgroundColour: &options.RGBA{R: 243, G: 243, B: 243, A: 255},
		AssetServer:      &assetserver.Options{Assets: assets},
		OnStartup:        func(ctx context.Context) { app.ctx = ctx; go func() { _ = b.EnsureDaemon() }() },
		Bind:             []any{app},
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId: "com.nickreck.guild.app",
			OnSecondInstanceLaunch: func(options.SecondInstanceData) {
				if app.ctx != nil {
					wruntime.WindowUnminimise(app.ctx)
					wruntime.WindowShow(app.ctx)
				}
			},
		},
		Windows: &windows.Options{
			Theme:        windows.SystemDefault,
			BackdropType: windows.Mica,
		},
	})
	if err != nil {
		log.Fatal(err)
	}
}
