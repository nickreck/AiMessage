package daemon

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode"

	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/sessions"
)

// notifyWorthy reports whether the daemon should post a desktop notification
// itself: the setting is on, no app is connected to the events stream (the app
// posts its own), and the session is waiting, needs approval, or finished. The
// session manager has already left out sessions the user is viewing.
func notifyWorthy(cfg config.Config, appClients int32, status string) bool {
	if !cfg.Notify || appClients > 0 {
		return false
	}
	switch status {
	case sessions.StatusWaiting, sessions.StatusApproval, sessions.StatusFinished:
		return true
	}
	return false
}

// notifyText is the notification's title and body for a session status.
func notifyText(name, status string) (title, body string) {
	if name = cleanNotifyText(name, 80); name == "" {
		name = "A session"
	}
	switch status {
	case sessions.StatusApproval:
		return "Needs approval", name + " is waiting for your approval"
	case sessions.StatusFinished:
		return "Finished", name + " has finished"
	}
	return "Needs you", name + " is waiting for you"
}

// cleanNotifyText drops control characters and caps the length.
func cleanNotifyText(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > max {
		s = string(r[:max]) + "…"
	}
	return s
}

// osascriptNotify shows a macOS notification. The text goes to AppleScript as
// run-handler arguments, never spliced into script source, so it cannot be
// interpreted as code.
func osascriptNotify(title, body string) error {
	if runtime.GOOS == "windows" {
		return toastNotify(title, body)
	}
	if runtime.GOOS != "darwin" {
		return nil
	}
	if err := appNotify(title, body); err == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "osascript",
		"-e", "on run argv",
		"-e", "display notification (item 2 of argv) with title (item 1 of argv)",
		"-e", "end run",
		"--", title, body).Run()
}

// toastScript shows a Windows toast notification. The title and body arrive in
// environment variables and are XML-escaped inside PowerShell, never spliced
// into the script, so they cannot run as code. It borrows PowerShell's app id,
// which every Windows 10 and 11 install registers.
const toastScript = `$ErrorActionPreference = 'Stop'
[Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime] | Out-Null
[Windows.Data.Xml.Dom.XmlDocument, Windows.Data.Xml.Dom.XmlDocument, ContentType = WindowsRuntime] | Out-Null
$t = [System.Security.SecurityElement]::Escape($env:GUILD_NOTIFY_TITLE)
$b = [System.Security.SecurityElement]::Escape($env:GUILD_NOTIFY_BODY)
$xml = New-Object Windows.Data.Xml.Dom.XmlDocument
$xml.LoadXml("<toast><visual><binding template='ToastGeneric'><text>$t</text><text>$b</text></binding></visual></toast>")
$app = '{1AC14E77-02E7-4E5D-B744-2EB1AE5198B7}\WindowsPowerShell\v1.0\powershell.exe'
[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier($app).Show([Windows.UI.Notifications.ToastNotification]::new($xml))`

// toastNotify shows a Windows notification through Windows PowerShell (the
// WinRT types it needs are not loadable from PowerShell 7).
func toastNotify(title, body string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", toastScript)
	cmd.Env = append(os.Environ(), "GUILD_NOTIFY_TITLE="+title, "GUILD_NOTIFY_BODY="+body)
	return cmd.Run()
}

// appNotify posts through the Mac app's own binary so the notification carries the app icon.
// It fails (and the caller falls back to osascript) when the daemon is not running from an app bundle.
func appNotify(title, body string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	// The daemon is usually started through the symlink Homebrew puts on the path; follow it into the bundle.
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	app := filepath.Join(filepath.Dir(exe), "Guild")
	if _, err := os.Stat(app); err != nil || !strings.Contains(app, ".app/Contents/MacOS/") {
		return errors.New("not running from an app bundle")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, app, "--post-notification", title, body).Run()
}

// notifyLoop posts notifications for sessions that need attention while no
// app is connected. post is osascriptNotify outside tests.
func (s *Server) notifyLoop(post func(title, body string) error) {
	ch, unsub := s.bus.Subscribe()
	defer unsub()
	for {
		select {
		case <-s.quit:
			return
		case ev, ok := <-ch:
			if !ok {
				return
			}
			if ev.Type != "notify" {
				continue
			}
			data, _ := ev.Data.(map[string]string)
			cfg, err := s.store.LoadConfig()
			if err != nil || !notifyWorthy(cfg, s.apps.Load(), data["status"]) {
				continue
			}
			title, body := notifyText(data["name"], data["status"])
			if err := post(title, body); err != nil {
				slog.Warn("desktop notification failed", "err", err)
			}
		}
	}
}
