package doctor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/agents"
	"github.com/nickreck/guild/internal/config"
)

// pathWith makes PATH one folder holding the given executable scripts.
func pathWith(t *testing.T, scripts map[string]string) {
	t.Helper()
	dir := t.TempDir()
	for name, body := range scripts {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	t.Setenv("GUILD_HOME", t.TempDir())
	agents.ForgetCached()
	t.Cleanup(agents.ForgetCached)
}

// lineOf is the report's line for a check, or "".
func lineOf(report, name string) string {
	for _, l := range strings.Split(report, "\n") {
		if strings.HasPrefix(l, "✓ "+name+" ") || strings.HasPrefix(l, "✗ "+name+" ") {
			return l
		}
	}
	return ""
}

func TestReportSaysWhetherPython3CanMakeTheForecastReport(t *testing.T) {
	pathWith(t, map[string]string{"python3": "echo 3.9.6\n"})
	line := lineOf(Report(config.Default(), nil), "python3")
	if !strings.HasPrefix(line, "✓ python3 — ") || !strings.Contains(line, "(3.9.6), for the forecast report") {
		t.Errorf("python3 line %q", line)
	}
}

func TestReportSaysPlainlyWhenPython3IsMissingOrTooOld(t *testing.T) {
	for name, scripts := range map[string]map[string]string{
		"missing":  {},
		"too old":  {"python3": "echo 3.8.10\nexit 1\n"},
		"unusable": {"python3": "exit 127\n"},
	} {
		t.Run(name, func(t *testing.T) {
			pathWith(t, scripts)
			line := lineOf(Report(config.Default(), nil), "python3")
			if !strings.HasPrefix(line, "✗ python3 — Forecast reports need Python 3.9 or newer") {
				t.Errorf("python3 line %q", line)
			}
		})
	}
}

func TestReportChecksTheOwnersEvalkitCommandInsteadOfPython3(t *testing.T) {
	pathWith(t, map[string]string{"my-evalkit": "exit 0\n"})
	cfg := config.Default()
	cfg.EvalkitCommand = "my-evalkit --flag"
	report := Report(cfg, nil)
	if line := lineOf(report, "evalkit"); !strings.HasPrefix(line, "✓ evalkit — ") || !strings.Contains(line, "my-evalkit (evalkit_command)") {
		t.Errorf("evalkit line %q", line)
	}
	if line := lineOf(report, "python3"); line != "" {
		t.Errorf("a python3 line %q although evalkit_command is set", line)
	}
	cfg.EvalkitCommand = "no-such-evalkit"
	if line := lineOf(Report(cfg, nil), "evalkit"); !strings.HasPrefix(line, `✗ evalkit — evalkit_command "no-such-evalkit" was not found`) {
		t.Errorf("evalkit line %q", line)
	}
}
