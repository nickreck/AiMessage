package shell

import (
	"runtime"
	"testing"
)

func TestArgvRunsCommandLast(t *testing.T) {
	argv := Argv("echo hi")
	if got := argv[len(argv)-1]; got != "echo hi" {
		t.Fatalf("last argument = %q, want the command", got)
	}
	if runtime.GOOS != "windows" && argv[0] != "/bin/sh" {
		t.Fatalf("argv[0] = %q, want /bin/sh", argv[0])
	}
}

func TestLoginUsesShellEnv(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows always uses PowerShell")
	}
	t.Setenv("SHELL", "/bin/bash")
	if got := Login(); got[0] != "/bin/bash" || got[1] != "-l" {
		t.Fatalf("Login() = %v", got)
	}
	t.Setenv("SHELL", "")
	if got := Login(); got[0] != "/bin/zsh" {
		t.Fatalf("Login() with no SHELL = %v", got)
	}
}
