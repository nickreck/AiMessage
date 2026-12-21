package ipc

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestListenPerms(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "daemon", "daemon.sock")
	ln, err := Listen(sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if runtime.GOOS != "windows" { // Windows has no Unix modes; the profile's ACL protects the folder
		st, err := os.Stat(filepath.Dir(sock))
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != 0o700 {
			t.Fatalf("dir mode %o", st.Mode().Perm())
		}
		st, err = os.Stat(sock)
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != 0o600 {
			t.Fatalf("sock mode %o", st.Mode().Perm())
		}
	}
	if _, err := Listen(sock); err == nil {
		t.Fatal("second listen should fail while the socket accepts connections")
	}
}

func TestSocketPathTooLong(t *testing.T) {
	long := filepath.Join(t.TempDir(), strings.Repeat("a", 120), "daemon.sock")
	for name, err := range map[string]error{"check": CheckPath(long)} {
		if err == nil || !strings.Contains(err.Error(), "GUILD_HOME") || !strings.Contains(err.Error(), long) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, err := Listen(long); err == nil || !strings.Contains(err.Error(), "too long") {
		t.Fatalf("listen: %v", err)
	}
	if _, err := Dial(long); err == nil || !strings.Contains(err.Error(), "too long") {
		t.Fatalf("dial: %v", err)
	}
}

func TestDialReachesListener(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "d.sock")
	ln, err := Listen(sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	got := make(chan string, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			got <- err.Error()
			return
		}
		defer c.Close()
		buf := make([]byte, 5)
		n, _ := c.Read(buf)
		got <- string(buf[:n])
	}()
	c, err := Dial(sock)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	if s := <-got; s != "hello" {
		t.Fatalf("listener read %q", s)
	}
}
