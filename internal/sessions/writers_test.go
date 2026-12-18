package sessions

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Status is written in one place. Anything that changes a session's Status,
// HookState or StatusSource outside transition.go bypasses the state machine.
func TestStatusFieldsHaveOneWriter(t *testing.T) {
	writes := regexp.MustCompile(`\.(Status|HookState|StatusSource|PRState)\s*=[^=]`)
	for _, dir := range []string{".", "../daemon", "../recap"} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") || filepath.Base(f) == "transition.go" {
				continue
			}
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			for i, line := range strings.Split(string(b), "\n") {
				if strings.HasPrefix(strings.TrimSpace(line), "//") {
					continue
				}
				// "out" is an API reply struct (the routing preview), not a session record.
				if strings.Contains(line, "out.Status") {
					continue
				}
				if writes.MatchString(line) {
					t.Errorf("%s:%d writes a status field outside transition.go: %s", f, i+1, strings.TrimSpace(line))
				}
			}
		}
	}
}
