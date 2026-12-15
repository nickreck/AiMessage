package doctor

import (
	"strings"
	"testing"

	"github.com/nickreck/aimessage/internal/config"
	"github.com/nickreck/aimessage/internal/paths"
)

func TestReportShowsLogPath(t *testing.T) {
	t.Setenv("AIMESSAGE_HOME", t.TempDir())
	out := Report(config.Default(), nil)
	if !strings.Contains(out, paths.DaemonLog()) {
		t.Fatalf("report lacks the log path:\n%s", out)
	}
}
