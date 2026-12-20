package paths

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	_ "modernc.org/sqlite"
)

// This product was called agentctl, then aimessage, before it was Guild. Its data lived in
// ~/.agentctl, later ~/.aimessage (the same names with -preview for a preview build). The first
// start under the new name moves that folder, with its database, to the new place.

// legacyPrefixes are the old environment variable prefixes, newest first.
var legacyPrefixes = []string{"AIMESSAGE_", "AGENTCTL_"}

// AdoptLegacyEnv gives every old-named variable its GUILD_* name when that is not set, so a
// shell profile, a script or a running agent that still uses the old names keeps working.
func AdoptLegacyEnv() {
	for _, kv := range os.Environ() {
		name, value, _ := strings.Cut(kv, "=")
		for _, prefix := range legacyPrefixes {
			rest, ok := strings.CutPrefix(name, prefix)
			if !ok {
				continue
			}
			if os.Getenv("GUILD_"+rest) == "" {
				_ = os.Setenv("GUILD_"+rest, value)
			}
			break
		}
	}
}

// legacyFolder is an earlier data folder: its name and what its database was called.
type legacyFolder struct{ dir, db string }

// legacyHomes lists the earlier data folders for home, newest name first. A home somebody
// pointed GUILD_HOME at is theirs to move, so only the two default homes have any.
func legacyHomes(home string) []legacyFolder {
	var suffix string
	switch filepath.Base(home) {
	case ".guild":
	case ".guild-preview":
		suffix = "-preview"
	default:
		return nil
	}
	parent := filepath.Dir(home)
	return []legacyFolder{
		{filepath.Join(parent, ".aimessage"+suffix), "aimessage.db"},
		{filepath.Join(parent, ".agentctl"+suffix), "agentctl.db"},
	}
}

// legacyDaemonWait is how long the old daemon gets to quit when it is still running.
const legacyDaemonWait = 15 * time.Second

// MigrateLegacyHome moves the old data folder to Home() if there is one and Home() does not
// exist yet. It reports whether it moved anything.
func MigrateLegacyHome() (bool, error) { return migrateLegacyHome(Home(), legacyDaemonWait) }

func migrateLegacyHome(home string, wait time.Duration) (bool, error) {
	folders := legacyHomes(home)
	if len(folders) == 0 {
		return false, nil
	}
	if _, err := os.Lstat(home); err == nil {
		return false, nil // already here: migrated before, or a fresh start
	}
	for _, old := range folders {
		info, err := os.Lstat(old.dir)
		if err != nil || !info.IsDir() { // missing, or already the link left by an earlier move
			continue
		}
		return moveLegacyHome(old, home, folders, wait)
	}
	return false, nil
}

func moveLegacyHome(old legacyFolder, home string, folders []legacyFolder, wait time.Duration) (bool, error) {
	// A daemon still running from the old folder would have its files moved from under it.
	sock := filepath.Join(old.dir, "daemon", "daemon.sock")
	if answers(sock) {
		quit(sock)
		deadline := time.Now().Add(wait)
		for answers(sock) {
			if time.Now().After(deadline) {
				return false, errors.New("an earlier version of this app is still running; quit it, then start again")
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	if err := os.Rename(old.dir, home); err != nil {
		return false, fmt.Errorf("move %s to %s: %w", old.dir, home, err)
	}
	// The database is named after the product, with the files SQLite keeps beside it.
	for _, suffix := range []string{"", "-wal", "-shm"} {
		from, to := filepath.Join(home, old.db+suffix), filepath.Join(home, "guild.db"+suffix)
		if _, err := os.Stat(to); err == nil {
			continue
		}
		if err := os.Rename(from, to); err != nil && !os.IsNotExist(err) {
			return true, fmt.Errorf("rename %s: %w", from, err)
		}
	}
	// Worktrees, repositories and agents started earlier remember the old location: the stored
	// paths are rewritten, and the link keeps anything else that still uses the old name working.
	var olds []string
	for _, f := range folders {
		olds = append(olds, f.dir)
	}
	// A database that cannot be rewritten still works through the link, so this never fails the move.
	_ = rewriteStoredPaths(filepath.Join(home, "guild.db"), olds, home)
	_ = os.Symlink(home, old.dir)
	return true, nil
}

// pathColumns are the database columns that hold a path inside the data folder.
var pathColumns = [][2]string{
	{"sessions", "worktree"},
	{"sessions", "repo_path"},
	{"work", "integration_worktree"},
	{"work_pieces", "worktree"},
}

// rewriteStoredPaths points every stored path under an old data folder at the new one, and the
// issue repository at the new repository name. A database that is missing or older than a table
// is not an error: there is nothing to rewrite there.
func rewriteStoredPaths(dbPath string, olds []string, home string) error {
	if !isSQLite(dbPath) {
		return nil
	}
	db, err := sql.Open("sqlite", "file:"+dbPath+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	for _, old := range olds {
		for _, col := range pathColumns {
			q := fmt.Sprintf(`UPDATE %[1]s SET %[2]s = ? || substr(%[2]s, ?) WHERE %[2]s LIKE ? ESCAPE '\'`, col[0], col[1])
			if _, err := db.Exec(q, home, utf8.RuneCountInString(old)+1, likePrefix(old)+"%"); err != nil && !strings.Contains(err.Error(), "no such") {
				return fmt.Errorf("rewrite %s.%s: %w", col[0], col[1], err)
			}
		}
	}
	_, err = db.Exec(`UPDATE kv SET value = replace(value, 'nickreck/AiMessage', 'nickreck/Guild') WHERE key = 'config'`)
	if err != nil && !strings.Contains(err.Error(), "no such") {
		return fmt.Errorf("rewrite the issue repository: %w", err)
	}
	return nil
}

// isSQLite reports whether path is a SQLite database, so a damaged file is never opened (and
// "repaired") by the rewrite.
func isSQLite(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	head := make([]byte, 16)
	_, err = io.ReadFull(f, head)
	return err == nil && string(head) == "SQLite format 3\x00"
}

// likePrefix escapes a path for a LIKE pattern that uses \ as its escape character.
func likePrefix(p string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(p)
}

func dial(sock string) (net.Conn, error) { return net.DialTimeout("unix", sock, time.Second) }

// answers reports whether something is listening on a daemon socket.
func answers(sock string) bool {
	c, err := dial(sock)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

// quit asks the daemon on sock to stop.
func quit(sock string) {
	client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(sock) },
	}}
	req, err := http.NewRequest(http.MethodPost, "http://daemon/v1/quit", strings.NewReader(`{"when":"now"}`))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	if resp, err := client.Do(req); err == nil {
		_ = resp.Body.Close()
	}
}
