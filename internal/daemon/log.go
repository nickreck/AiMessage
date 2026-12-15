package daemon

import (
	"fmt"
	"io"
	"log/slog"
	"os"

	"github.com/nickreck/aimessage/internal/logfile"
	"github.com/nickreck/aimessage/internal/paths"
	"github.com/nickreck/aimessage/internal/version"
)

const (
	logMaxBytes = 2 << 20 // per file
	logKeep     = 2       // old files kept next to the current one
)

// startLog sends the default slog logger to ~/.aimessage/logs/daemon.log. When
// the file cannot be opened the daemon still runs, logging to stderr. The
// returned func restores the previous logger and closes the file.
func startLog() func() {
	prev := slog.Default()
	var out io.Writer = os.Stderr
	var w *logfile.Writer
	if f, err := logfile.Open(paths.DaemonLog(), logMaxBytes, logKeep); err != nil {
		fmt.Fprintln(os.Stderr, "aimessage: cannot open log file:", err)
	} else {
		w, out = f, f
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(out, nil)))
	slog.Info("daemon starting", "version", version.Version, "pid", os.Getpid(), "home", paths.Home())
	return func() {
		slog.Info("daemon stopped")
		slog.SetDefault(prev)
		if w != nil {
			_ = w.Close()
		}
	}
}
