package daemon

import (
	"os"
	"path/filepath"
)

// chromeStoreURL is where the Claude in Chrome extension is installed from.
const chromeStoreURL = "https://chromewebstore.google.com/detail/claude/fcoeoabgfenejglbffodgkkbkcdhcgfn"

// ChromeStatus is what the setup wizard shows about Claude in Chrome.
type ChromeStatus struct {
	// Browser is the first Chromium browser found ("" when none is installed).
	Browser string `json:"browser"`
	// HostReady is true once Claude Code has written its native messaging host file for a
	// browser, which it does the first time Chrome is enabled. It means Chrome has been
	// connected before, not that the extension is running right now.
	HostReady bool `json:"host_ready"`
	// Enabled is whether new Claude sessions start with Chrome on.
	Enabled  bool   `json:"enabled"`
	StoreURL string `json:"store_url"`
}

// systemApps is where applications live besides the user's own ~/Applications. A variable so
// tests never look at the real machine.
var systemApps = "/Applications"

// chromiumBrowsers are the browsers Claude in Chrome works with: app name, and the folder in
// ~/Library/Application Support that holds its NativeMessagingHosts.
var chromiumBrowsers = []struct{ name, app, support string }{
	{"Google Chrome", "Google Chrome.app", "Google/Chrome"},
	{"Microsoft Edge", "Microsoft Edge.app", "Microsoft Edge"},
	{"Brave", "Brave Browser.app", "BraveSoftware/Brave-Browser"},
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// chromeStatus looks for a Chromium browser and Claude Code's native messaging host file.
func chromeStatus(enabled bool) ChromeStatus {
	st := ChromeStatus{Enabled: enabled, StoreURL: chromeStoreURL}
	home, _ := os.UserHomeDir()
	for _, b := range chromiumBrowsers {
		if exists(filepath.Join(systemApps, b.app)) || (home != "" && exists(filepath.Join(home, "Applications", b.app))) {
			if st.Browser == "" {
				st.Browser = b.name
			}
		}
		if home != "" && exists(filepath.Join(home, "Library", "Application Support", b.support,
			"NativeMessagingHosts", "com.anthropic.claude_code_browser_extension.json")) {
			st.HostReady = true
			if st.Browser == "" {
				st.Browser = b.name
			}
		}
	}
	return st
}
