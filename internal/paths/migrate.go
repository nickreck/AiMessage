package paths

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// This product was called agentctl before it was AiMessage, and its data lived in
// ~/.agentctl (~/.agentctl-preview for a preview build). The first start under the
// new name moves that folder, with its database, to the new place.

// AdoptLegacyEnv gives every AGENTCTL_* variable its AIMESSAGE_* name when that is not set, so a
// shell profile, a script or a running agent that still uses the old names keeps working.
func AdoptLegacyEnv() {
	for _, kv := range os.Environ() {
		name, value, _ := strings.Cut(kv, "=")
		rest, ok := strings.CutPrefix(name, "AGENTCTL_")
		if !ok {
			continue
		}
		if os.Getenv("AIMESSAGE_"+rest) == "" {
			_ = os.Setenv("AIMESSAGE_"+rest, value)
		}
	}
}

// legacyHome is where the data folder home lived under the old name, for the two homes the
// product uses by default. A home somebody pointed AIMESSAGE_HOME at is theirs to move.
func legacyHome(home string) (string, bool) {
	base := filepath.Base(home)
	if base != ".aimessage" && base != ".aimessage-preview" {
		return "", false
	}
	return filepath.Join(filepath.Dir(home), strings.Replace(base, "aimessage", "agentctl", 1)), true
}

// legacyDaemonWait is how long the old daemon gets to quit when it is still running.
const legacyDaemonWait = 15 * time.Second

// MigrateLegacyHome moves the old data folder to Home() if there is one and Home() does not
// exist yet. It reports whether it moved anything.
func MigrateLegacyHome() (bool, error) { return migrateLegacyHome(Home(), legacyDaemonWait) }

func migrateLegacyHome(home string, wait time.Duration) (bool, error) {
	old, ok := legacyHome(home)
	if !ok {
		return false, nil
	}
	if _, err := os.Lstat(home); err == nil {
		return false, nil // already here: migrated before, or a fresh start
	}
	info, err := os.Lstat(old)
	if err != nil || !info.IsDir() { // missing, or already the link left by an earlier move
		return false, nil
	}
	// A daemon still running from the old folder would have its files moved from under it.
	sock := filepath.Join(old, "daemon", "daemon.sock")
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
	if err := os.Rename(old, home); err != nil {
		return false, fmt.Errorf("move %s to %s: %w", old, home, err)
	}
	// The database is named after the product, with the files SQLite keeps beside it.
	for _, suffix := range []string{"", "-wal", "-shm"} {
		from, to := filepath.Join(home, "agentctl.db"+suffix), filepath.Join(home, "aimessage.db"+suffix)
		if _, err := os.Stat(to); err == nil {
			continue
		}
		if err := os.Rename(from, to); err != nil && !os.IsNotExist(err) {
			return true, fmt.Errorf("rename %s: %w", from, err)
		}
	}
	// What still uses the old location (agents started earlier, with the old variable) follows the link.
	_ = os.Symlink(home, old)
	return true, nil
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
