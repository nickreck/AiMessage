package paths

import (
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// shortHome is a home folder with a path short enough for a Unix socket inside it.
func shortHome(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "mig")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func TestMigrationMovesTheOldFolderAndRenamesTheDatabase(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("AIMESSAGE_HOME", "")
	write(t, filepath.Join(home, ".agentctl", "agentctl.db"), "db")
	write(t, filepath.Join(home, ".agentctl", "agentctl.db-wal"), "wal")
	write(t, filepath.Join(home, ".agentctl", "agentctl.db-shm"), "shm")
	write(t, filepath.Join(home, ".agentctl", "state", "hooks-1.json"), "state")
	write(t, filepath.Join(home, ".agentctl", "memory", "memory.db"), "memory")

	moved, err := MigrateLegacyHome()
	if err != nil || !moved {
		t.Fatalf("moved=%v err=%v", moved, err)
	}
	for file, body := range map[string]string{"aimessage.db": "db", "aimessage.db-wal": "wal", "aimessage.db-shm": "shm",
		"state/hooks-1.json": "state", "memory/memory.db": "memory"} {
		if got := read(t, filepath.Join(home, ".aimessage", file)); got != body {
			t.Errorf("%s = %q", file, got)
		}
	}
	if _, err := os.Stat(filepath.Join(home, ".aimessage", "agentctl.db")); !os.IsNotExist(err) {
		t.Error("the old database name is left behind")
	}
	// the old place now leads to the new one, for anything that still uses it
	if target, err := os.Readlink(filepath.Join(home, ".agentctl")); err != nil || target != filepath.Join(home, ".aimessage") {
		t.Errorf("link %q %v", target, err)
	}
	if got := read(t, filepath.Join(home, ".agentctl", "aimessage.db")); got != "db" {
		t.Errorf("through the link: %q", got)
	}
	// and doing it again changes nothing
	if moved, err := MigrateLegacyHome(); moved || err != nil {
		t.Errorf("second run moved=%v err=%v", moved, err)
	}
}

func TestMigrationLeavesAnExistingNewFolderAlone(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("AIMESSAGE_HOME", "")
	write(t, filepath.Join(home, ".agentctl", "agentctl.db"), "old")
	write(t, filepath.Join(home, ".aimessage", "aimessage.db"), "new")
	if moved, err := MigrateLegacyHome(); moved || err != nil {
		t.Fatalf("moved=%v err=%v", moved, err)
	}
	if read(t, filepath.Join(home, ".aimessage", "aimessage.db")) != "new" || read(t, filepath.Join(home, ".agentctl", "agentctl.db")) != "old" {
		t.Error("neither folder may change")
	}
}

func TestMigrationOnlyTouchesTheDefaultHomes(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	custom := filepath.Join(home, "somewhere")
	t.Setenv("AIMESSAGE_HOME", custom)
	write(t, filepath.Join(home, ".agentctl", "agentctl.db"), "old")
	if moved, err := MigrateLegacyHome(); moved || err != nil {
		t.Fatalf("a home somebody chose is theirs: moved=%v err=%v", moved, err)
	}
	if _, err := os.Stat(custom); !os.IsNotExist(err) {
		t.Error("nothing is created")
	}
	// but the preview build's default home follows
	previewHome := filepath.Join(home, ".aimessage-preview")
	t.Setenv("AIMESSAGE_HOME", previewHome)
	write(t, filepath.Join(home, ".agentctl-preview", "agentctl.db"), "preview")
	if moved, err := MigrateLegacyHome(); !moved || err != nil {
		t.Fatalf("moved=%v err=%v", moved, err)
	}
	if got := read(t, filepath.Join(previewHome, "aimessage.db")); got != "preview" {
		t.Errorf("%q", got)
	}
	if read(t, filepath.Join(home, ".agentctl", "agentctl.db")) != "old" {
		t.Error("the real home was not asked about")
	}
}

// oldDaemon listens on the old home's socket the way the daemon does, and quits when asked.
func oldDaemon(t *testing.T, home string, obey bool) {
	t.Helper()
	sock := filepath.Join(home, ".agentctl", "daemon", "daemon.sock")
	if err := os.MkdirAll(filepath.Dir(sock), 0o700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/quit", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ok":true}`))
		if obey {
			go ln.Close()
		}
	})
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	t.Cleanup(func() { _ = srv.Close(); _ = ln.Close() })
}

func TestMigrationAsksARunningOldDaemonToQuitFirst(t *testing.T) {
	home := shortHome(t)
	t.Setenv("HOME", home)
	t.Setenv("AIMESSAGE_HOME", "")
	write(t, filepath.Join(home, ".agentctl", "agentctl.db"), "db")
	oldDaemon(t, home, true)
	moved, err := migrateLegacyHome(filepath.Join(home, ".aimessage"), 10*time.Second)
	if err != nil || !moved {
		t.Fatalf("moved=%v err=%v", moved, err)
	}
	if read(t, filepath.Join(home, ".aimessage", "aimessage.db")) != "db" {
		t.Error("the database moved")
	}
}

func TestMigrationRefusesWhileTheOldDaemonWillNotQuit(t *testing.T) {
	home := shortHome(t)
	t.Setenv("HOME", home)
	write(t, filepath.Join(home, ".agentctl", "agentctl.db"), "db")
	oldDaemon(t, home, false)
	moved, err := migrateLegacyHome(filepath.Join(home, ".aimessage"), 600*time.Millisecond)
	if moved || err == nil || !strings.Contains(err.Error(), "still running") {
		t.Fatalf("moved=%v err=%v", moved, err)
	}
	if _, err := os.Stat(filepath.Join(home, ".aimessage")); !os.IsNotExist(err) {
		t.Error("nothing moves from under a running daemon")
	}
	if read(t, filepath.Join(home, ".agentctl", "agentctl.db")) != "db" {
		t.Error("the old folder is untouched")
	}
}

func TestOldEnvironmentVariablesAreAdopted(t *testing.T) {
	for _, name := range []string{"AIMESSAGE_ADOPT_A", "AIMESSAGE_ADOPT_B", "AGENTCTL_ADOPT_A", "AGENTCTL_ADOPT_B"} {
		t.Setenv(name, "") // registers the cleanup
		_ = os.Unsetenv(name)
	}
	t.Setenv("AGENTCTL_ADOPT_A", "old-a")
	t.Setenv("AGENTCTL_ADOPT_B", "old-b")
	t.Setenv("AIMESSAGE_ADOPT_B", "new-b")
	AdoptLegacyEnv()
	if got := os.Getenv("AIMESSAGE_ADOPT_A"); got != "old-a" {
		t.Errorf("A = %q", got)
	}
	if got := os.Getenv("AIMESSAGE_ADOPT_B"); got != "new-b" {
		t.Errorf("a variable with the new name wins: %q", got)
	}
}
