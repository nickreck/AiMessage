package status

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The machines are neutral: no agent, platform or pull request may be named here.
// Adapters live with their platform.
func TestPackageStaysNeutral(t *testing.T) {
	banned := regexp.MustCompile(`(?i)claude|grok|github|\bgh\b|hook|chat|pull request|\bprs?\b`)
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(b), "\n") {
			if m := banned.FindString(line); m != "" {
				t.Errorf("%s:%d names %q: %s", f, i+1, m, strings.TrimSpace(line))
			}
		}
	}
}
