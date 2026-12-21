package procgroup

import (
	"os/exec"
	"runtime"
	"testing"
	"time"
)

func longRunning() *exec.Cmd {
	if runtime.GOOS == "windows" {
		return exec.Command("cmd.exe", "/d", "/c", "ping -n 60 127.0.0.1 >nul")
	}
	return exec.Command("/bin/sh", "-c", "sleep 60; true")
}

func TestKillEndsTheGroup(t *testing.T) {
	cmd := longRunning()
	New(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	t.Cleanup(func() { Kill(cmd.Process) })
	Terminate(cmd.Process)
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		Kill(cmd.Process)
		t.Fatal("Terminate did not end the process")
	}
}
