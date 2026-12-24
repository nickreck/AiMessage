package daemon

import (
	"bytes"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/store/storetest"
	"github.com/nickreck/guild/internal/usage"
)

// captureWarnings sends the default logger to a buffer for the test.
func captureWarnings(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

// Limits that cannot be written to disk are kept in memory and the failure is logged.
func TestLimitsWarnWhenTheyCannotBeSaved(t *testing.T) {
	home := filepath.Join(t.TempDir(), "not-a-folder")
	if err := os.WriteFile(home, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GUILD_HOME", home)
	logged := captureWarnings(t)
	s := &Server{}
	s.limits.set("claude", usage.Limits{"claude/week": {UsedPercent: 81, At: time.Now()}})
	s.limits.merge(usage.Limits{"claude/5h": {UsedPercent: 20, At: time.Now()}})
	if n := strings.Count(logged.String(), "saving the plan limits"); n != 2 {
		t.Fatalf("logged %d save failures, want 2:\n%s", n, logged)
	}
	if got := s.limits.get(); got["claude/week"].UsedPercent != 81 || got["claude/5h"].UsedPercent != 20 {
		t.Fatalf("limits in memory = %+v", got)
	}
}

// A half-created commission that cannot be removed is logged, not silently left behind.
func TestUndoNewWorkWarnsWhenTheRemovalFails(t *testing.T) {
	t.Setenv("GUILD_HOME", t.TempDir())
	logged := captureWarnings(t)
	m := storetest.New()
	m.DeleteWorkFunc = func(string) error { return errors.New("database is locked") }
	(&Server{store: m}).undoNewWork("w-half")
	if len(m.Calls("DeleteWork")) != 1 || !strings.Contains(logged.String(), "w-half") || !strings.Contains(logged.String(), "database is locked") {
		t.Fatalf("DeleteWork calls %d, log:\n%s", len(m.Calls("DeleteWork")), logged)
	}
}
