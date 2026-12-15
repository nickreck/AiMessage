package memory

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const appCLI = "/Applications/AiMessage.app/Contents/MacOS/aimessage-cli"

// Unstable reports whether a binary path is one that will not outlive the
// current process or build: a temp dir, a Go build dir, a translocated app, or
// a test binary. Config files must never point at such a path.
func Unstable(path string) bool {
	if path == "" {
		return true
	}
	p := filepath.Clean(path)
	if strings.HasSuffix(filepath.Base(p), ".test") {
		return true
	}
	if strings.Contains(p, "/AppTranslocation/") || strings.Contains(p, "/go-build") {
		return true
	}
	roots := []string{os.TempDir(), "/tmp", "/private/tmp", "/var/folders", "/private/var/folders"}
	for _, r := range roots {
		r = filepath.Clean(r)
		if r == "/" || r == "." {
			continue
		}
		if p == r || strings.HasPrefix(p, r+"/") {
			return true
		}
	}
	return false
}

// StableExe returns a path to the aimessage binary that is safe to write into
// user config: the running executable when it is stable. Only a translocated
// copy of the app (Gatekeeper runs quarantined apps from a random read-only
// path) falls back to aimessage on PATH, then the installed app's CLI. A temp or
// test build gets an error, so it can never wire the user's real install from a
// throwaway process.
func StableExe() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	if !Unstable(exe) {
		return exe, nil
	}
	if !strings.Contains(exe, "/AppTranslocation/") {
		return "", errors.New("not wiring from a temp or test build: " + exe)
	}
	if p, err := exec.LookPath("aimessage"); err == nil {
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		}
		if r, err := filepath.EvalSymlinks(p); err == nil && !Unstable(r) {
			return p, nil
		}
	}
	if _, err := os.Stat(appCLI); err == nil {
		return appCLI, nil
	}
	return "", errors.New("no stable aimessage binary found (running from a temp or build path); install the app or put aimessage on PATH")
}

// statExe is replaced in tests so fake binary paths can be wired.
var statExe = os.Stat

// checkExe refuses an exe path that is relative, unstable or missing.
func checkExe(exe string) error {
	if !filepath.IsAbs(exe) {
		return errors.New("refusing to wire a non-absolute aimessage path: " + exe)
	}
	if Unstable(exe) {
		return errors.New("refusing to wire an unstable aimessage path: " + exe)
	}
	if _, err := statExe(exe); err != nil {
		return errors.New("refusing to wire a missing aimessage binary: " + exe)
	}
	return nil
}
