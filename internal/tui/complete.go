package tui

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/nickreck/agentctl/internal/config"
)

// completePath extends a path input to the longest common directory prefix.
func completePath(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	expanded, err := config.ExpandPath(raw)
	if err != nil {
		return "", false
	}
	dir := expanded
	prefix := ""
	if info, err := os.Stat(expanded); err != nil || !info.IsDir() {
		dir = filepath.Dir(expanded)
		prefix = filepath.Base(expanded)
	} else if !strings.HasSuffix(raw, "/") && raw != "~" {
		dir = filepath.Dir(expanded)
		prefix = filepath.Base(expanded)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", false
	}
	var matches []string
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		if prefix == "" || strings.HasPrefix(entry.Name(), prefix) {
			matches = append(matches, entry.Name())
		}
	}
	if len(matches) == 0 {
		return "", false
	}
	shared := matches[0]
	for _, name := range matches[1:] {
		shared = commonPrefix(shared, name)
	}
	if shared == "" {
		return "", false
	}
	completed := filepath.Join(dir, shared)
	if len(matches) == 1 {
		if info, err := os.Stat(completed); err == nil && info.IsDir() {
			completed += string(os.PathSeparator)
		}
	}
	if strings.HasPrefix(raw, "~") {
		if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(completed, home) {
			completed = "~" + strings.TrimPrefix(completed, home)
		}
	}
	if completed == raw {
		return "", false
	}
	return completed, true
}

func commonPrefix(a, b string) string {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	i := 0
	for i < n && a[i] == b[i] {
		i++
	}
	return a[:i]
}

func displayPath(path string) string {
	if path == "" {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	if path == home {
		return "~"
	}
	prefix := home + string(os.PathSeparator)
	if strings.HasPrefix(path, prefix) {
		return "~" + string(os.PathSeparator) + strings.TrimPrefix(path, prefix)
	}
	return path
}
