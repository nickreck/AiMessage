package doctor

import (
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/paths"
)

func TestReportShowsLogPath(t *testing.T) {
	t.Setenv("GUILD_HOME", t.TempDir())
	out := Report(config.Default(), nil)
	if !strings.Contains(out, paths.DaemonLog()) {
		t.Fatalf("report lacks the log path:\n%s", out)
	}
}
