package ipc

import (
	"os"
	"path/filepath"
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
	if _, err := Listen(sock); err == nil {
		t.Fatal("second listen should fail while the socket accepts connections")
	}
}

func TestSocketPathTooLong(t *testing.T) {
	long := filepath.Join(t.TempDir(), strings.Repeat("a", 120), "daemon.sock")
	for name, err := range map[string]error{"check": CheckPath(long)} {
		if err == nil || !strings.Contains(err.Error(), "AIMESSAGE_HOME") || !strings.Contains(err.Error(), long) {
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
