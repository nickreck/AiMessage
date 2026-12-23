//go:build integration

package paths

import (
	"database/sql"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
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
	t.Setenv("GUILD_HOME", "")
	write(t, filepath.Join(home, ".agentctl", "agentctl.db"), "db")
	write(t, filepath.Join(home, ".agentctl", "agentctl.db-wal"), "wal")
	write(t, filepath.Join(home, ".agentctl", "agentctl.db-shm"), "shm")
	write(t, filepath.Join(home, ".agentctl", "state", "hooks-1.json"), "state")
	write(t, filepath.Join(home, ".agentctl", "memory", "memory.db"), "memory")

	moved, err := MigrateLegacyHome()
	if err != nil || !moved {
		t.Fatalf("moved=%v err=%v", moved, err)
	}
	for file, body := range map[string]string{"guild.db": "db", "guild.db-wal": "wal", "guild.db-shm": "shm",
		"state/hooks-1.json": "state", "memory/memory.db": "memory"} {
		if got := read(t, filepath.Join(home, ".guild", file)); got != body {
			t.Errorf("%s = %q", file, got)
		}
	}
	if _, err := os.Stat(filepath.Join(home, ".guild", "agentctl.db")); !os.IsNotExist(err) {
		t.Error("the old database name is left behind")
	}
	// the old place now leads to the new one, for anything that still uses it
	if target, err := os.Readlink(filepath.Join(home, ".agentctl")); err != nil || target != filepath.Join(home, ".guild") {
		t.Errorf("link %q %v", target, err)
	}
	if got := read(t, filepath.Join(home, ".agentctl", "guild.db")); got != "db" {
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
	t.Setenv("GUILD_HOME", "")
	write(t, filepath.Join(home, ".agentctl", "agentctl.db"), "old")
	write(t, filepath.Join(home, ".guild", "guild.db"), "new")
	if moved, err := MigrateLegacyHome(); moved || err != nil {
		t.Fatalf("moved=%v err=%v", moved, err)
	}
	if read(t, filepath.Join(home, ".guild", "guild.db")) != "new" || read(t, filepath.Join(home, ".agentctl", "agentctl.db")) != "old" {
		t.Error("neither folder may change")
	}
}

func TestMigrationOnlyTouchesTheDefaultHomes(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	custom := filepath.Join(home, "somewhere")
	t.Setenv("GUILD_HOME", custom)
	write(t, filepath.Join(home, ".agentctl", "agentctl.db"), "old")
	if moved, err := MigrateLegacyHome(); moved || err != nil {
		t.Fatalf("a home somebody chose is theirs: moved=%v err=%v", moved, err)
	}
	if _, err := os.Stat(custom); !os.IsNotExist(err) {
		t.Error("nothing is created")
	}
	// but the preview build's default home follows
	previewHome := filepath.Join(home, ".guild-preview")
	t.Setenv("GUILD_HOME", previewHome)
	write(t, filepath.Join(home, ".agentctl-preview", "agentctl.db"), "preview")
	if moved, err := MigrateLegacyHome(); !moved || err != nil {
		t.Fatalf("moved=%v err=%v", moved, err)
	}
	if got := read(t, filepath.Join(previewHome, "guild.db")); got != "preview" {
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
	t.Setenv("GUILD_HOME", "")
	write(t, filepath.Join(home, ".agentctl", "agentctl.db"), "db")
	oldDaemon(t, home, true)
	moved, err := migrateLegacyHome(filepath.Join(home, ".guild"), 10*time.Second)
	if err != nil || !moved {
		t.Fatalf("moved=%v err=%v", moved, err)
	}
	if read(t, filepath.Join(home, ".guild", "guild.db")) != "db" {
		t.Error("the database moved")
	}
}

func TestMigrationRefusesWhileTheOldDaemonWillNotQuit(t *testing.T) {
	home := shortHome(t)
	t.Setenv("HOME", home)
	write(t, filepath.Join(home, ".agentctl", "agentctl.db"), "db")
	oldDaemon(t, home, false)
	moved, err := migrateLegacyHome(filepath.Join(home, ".guild"), 600*time.Millisecond)
	if moved || err == nil || !strings.Contains(err.Error(), "still running") {
		t.Fatalf("moved=%v err=%v", moved, err)
	}
	if _, err := os.Stat(filepath.Join(home, ".guild")); !os.IsNotExist(err) {
		t.Error("nothing moves from under a running daemon")
	}
	if read(t, filepath.Join(home, ".agentctl", "agentctl.db")) != "db" {
		t.Error("the old folder is untouched")
	}
}

func TestOldEnvironmentVariablesAreAdopted(t *testing.T) {
	for _, name := range []string{"GUILD_ADOPT_A", "GUILD_ADOPT_B", "GUILD_ADOPT_C", "AIMESSAGE_ADOPT_A", "AIMESSAGE_ADOPT_B", "AGENTCTL_ADOPT_A", "AGENTCTL_ADOPT_B", "AGENTCTL_ADOPT_C"} {
		t.Setenv(name, "") // registers the cleanup
		_ = os.Unsetenv(name)
	}
	t.Setenv("AIMESSAGE_ADOPT_A", "aim-a")
	t.Setenv("AGENTCTL_ADOPT_A", "agent-a")
	t.Setenv("AGENTCTL_ADOPT_B", "agent-b")
	t.Setenv("GUILD_ADOPT_B", "new-b")
	t.Setenv("AGENTCTL_ADOPT_C", "agent-c")
	AdoptLegacyEnv()
	if got := os.Getenv("GUILD_ADOPT_A"); got != "aim-a" {
		t.Errorf("A: the newer old name wins: %q", got)
	}
	if got := os.Getenv("GUILD_ADOPT_B"); got != "new-b" {
		t.Errorf("a variable with the new name wins: %q", got)
	}
	if got := os.Getenv("GUILD_ADOPT_C"); got != "agent-c" {
		t.Errorf("C = %q", got)
	}
}

func TestMigrationMovesTheFolderOfTheEarlierNameAndFixesStoredPaths(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GUILD_HOME", "")
	old := filepath.Join(home, ".aimessage")
	write(t, filepath.Join(old, "memory", "memory.db"), "memory")
	write(t, filepath.Join(old, "worktrees", "r", "s1", "f.txt"), "x")
	dbPath := filepath.Join(old, "aimessage.db")
	db, err := sql.Open("sqlite", "file:"+dbPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE sessions (id TEXT, worktree TEXT, repo_path TEXT)`,
		`CREATE TABLE kv (key TEXT, value TEXT)`,
		`INSERT INTO sessions VALUES ('a', '` + old + `/worktrees/r/s1', '/elsewhere/r')`,
		`INSERT INTO sessions VALUES ('b', '/not/under/the/folder', '` + old + `/x')`,
		`INSERT INTO kv VALUES ('config', '{"issue_repo":"nickreck/AiMessage"}')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	moved, err := MigrateLegacyHome()
	if err != nil || !moved {
		t.Fatalf("moved=%v err=%v", moved, err)
	}
	if got := read(t, filepath.Join(home, ".guild", "memory", "memory.db")); got != "memory" {
		t.Errorf("memory = %q", got)
	}
	if got := read(t, filepath.Join(home, ".guild", "worktrees", "r", "s1", "f.txt")); got != "x" {
		t.Errorf("worktree = %q", got)
	}
	if target, err := os.Readlink(old); err != nil || target != filepath.Join(home, ".guild") {
		t.Errorf("link %q %v", target, err)
	}
	moved2, err := sql.Open("sqlite", "file:"+filepath.Join(home, ".guild", "guild.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = moved2.Close() })
	var a, aRepo, b, bRepo, cfg string
	if err := moved2.QueryRow(`SELECT worktree, repo_path FROM sessions WHERE id='a'`).Scan(&a, &aRepo); err != nil {
		t.Fatal(err)
	}
	if err := moved2.QueryRow(`SELECT worktree, repo_path FROM sessions WHERE id='b'`).Scan(&b, &bRepo); err != nil {
		t.Fatal(err)
	}
	if err := moved2.QueryRow(`SELECT value FROM kv WHERE key='config'`).Scan(&cfg); err != nil {
		t.Fatal(err)
	}
	guild := filepath.Join(home, ".guild")
	if a != guild+"/worktrees/r/s1" || aRepo != "/elsewhere/r" {
		t.Errorf("a = %q %q", a, aRepo)
	}
	if b != "/not/under/the/folder" || bRepo != guild+"/x" {
		t.Errorf("b = %q %q", b, bRepo)
	}
	if !strings.Contains(cfg, "nickreck/Guild") {
		t.Errorf("config = %q", cfg)
	}
}

func TestMigrationPrefersTheNewerEarlierName(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GUILD_HOME", "")
	write(t, filepath.Join(home, ".aimessage", "aimessage.db"), "newer")
	write(t, filepath.Join(home, ".agentctl", "agentctl.db"), "older")
	if moved, err := MigrateLegacyHome(); !moved || err != nil {
		t.Fatalf("moved=%v err=%v", moved, err)
	}
	if got := read(t, filepath.Join(home, ".guild", "guild.db")); got != "newer" {
		t.Errorf("db = %q", got)
	}
	if read(t, filepath.Join(home, ".agentctl", "agentctl.db")) != "older" {
		t.Error("the oldest folder is left alone")
	}
}
