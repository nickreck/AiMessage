package daemon

import (
	"os"
	"strings"
	"testing"

	"github.com/nickreck/aimessage/internal/paths"
)

func TestStartLogWritesPrivateFile(t *testing.T) {
	t.Setenv("AIMESSAGE_HOME", t.TempDir())
	if err := paths.Ensure(); err != nil {
		t.Fatal(err)
	}
	closeLog := startLog()
	closeLog()
	b, err := os.ReadFile(paths.DaemonLog())
	if err != nil || !strings.Contains(string(b), "daemon starting") || !strings.Contains(string(b), "daemon stopped") {
		t.Fatalf("%q %v", b, err)
	}
	if st, _ := os.Stat(paths.DaemonLog()); st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode())
	}
}
