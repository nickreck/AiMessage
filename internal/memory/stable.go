package memory

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const appCLI = "/Applications/Agentctl.app/Contents/MacOS/agentctl-cli"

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

// StableExe returns a path to the agentctl binary that is safe to write into
// user config. It prefers the running executable, then agentctl on PATH, then
// the installed app's CLI.
func StableExe() (string, error) {
	if exe, err := os.Executable(); err == nil {
		if r, err := filepath.EvalSymlinks(exe); err == nil {
			exe = r
		}
		if !Unstable(exe) {
			return exe, nil
		}
	}
	if p, err := exec.LookPath("agentctl"); err == nil {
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
	return "", errors.New("no stable agentctl binary found (running from a temp or build path); install the app or put agentctl on PATH")
}

// statExe is replaced in tests so fake binary paths can be wired.
var statExe = os.Stat

// checkExe refuses an exe path that is relative, unstable or missing.
func checkExe(exe string) error {
	if !filepath.IsAbs(exe) {
		return errors.New("refusing to wire a non-absolute agentctl path: " + exe)
	}
	if Unstable(exe) {
		return errors.New("refusing to wire an unstable agentctl path: " + exe)
	}
	if _, err := statExe(exe); err != nil {
		return errors.New("refusing to wire a missing agentctl binary: " + exe)
	}
	return nil
}
