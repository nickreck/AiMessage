// Package shell runs command strings in the platform's shell: /bin/sh on Unix,
// PowerShell on Windows.
package shell

import (
	"os"
	"os/exec"
	"runtime"
)

// Argv is the argument vector that runs command in the platform's shell.
func Argv(command string) []string {
	if runtime.GOOS == "windows" {
		return []string{powershell(), "-NoLogo", "-NoProfile", "-ExecutionPolicy", "Bypass", "-Command", command}
	}
	return []string{"/bin/sh", "-c", command}
}

// Login is the argument vector of an interactive shell for a helper terminal:
// $SHELL as a login shell on Unix (zsh when unset), PowerShell on Windows.
func Login() []string {
	if runtime.GOOS == "windows" {
		return []string{powershell(), "-NoLogo"}
	}
	sh := os.Getenv("SHELL")
	if sh == "" {
		sh = "/bin/zsh"
	}
	return []string{sh, "-l"}
}

// powershell prefers PowerShell 7 (pwsh) and falls back to Windows PowerShell,
// which every Windows 10 and 11 install has.
func powershell() string {
	if p, err := exec.LookPath("pwsh"); err == nil {
		return p
	}
	return "powershell.exe"
}
