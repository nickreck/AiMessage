//go:build integration

package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/update"
	"github.com/nickreck/guild/internal/version"
)

// fakeBrew puts a brew on PATH that logs its calls and reports the cask at
// the version in the file "cask" next to the log; the calls come back as lines.
func fakeBrew(t *testing.T, h *harness) (setCask func(string), calls func() []string) {
	t.Helper()
	update.Reset()
	t.Cleanup(update.Reset)
	log := filepath.Join(h.home, "brew.log")
	caskFile := filepath.Join(h.home, "cask")
	script := "#!/bin/sh\necho \"$1\" >> '" + log + "'\n" +
		"if [ \"$1\" = info ]; then printf '{\"casks\":[{\"version\":\"%s\"}]}' \"$(cat '" + caskFile + "')\"; fi\n"
	if err := os.WriteFile(filepath.Join(h.home, "bin", "brew"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	setCask = func(v string) {
		if err := os.WriteFile(caskFile, []byte(v), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	calls = func() []string {
		raw, _ := os.ReadFile(log)
		return strings.Fields(string(raw))
	}
	return setCask, calls
}

func TestUpdateRefreshQueryForcesACheck(t *testing.T) {
	h := newHarness(t)
	setCask, calls := fakeBrew(t, h)
	setCask(version.Version)

	var info update.Info
	h.want(200, "GET", "/v1/update", nil, &info)
	if info.Available || info.Message != "guild is up to date." {
		t.Fatalf("%+v", info)
	}
	if got := strings.Join(calls(), " "); got != "update info" {
		t.Fatalf("a check runs update, then info: %s", got)
	}

	setCask("99.0.0")
	h.want(200, "GET", "/v1/update", nil, &info)
	if info.Available || len(calls()) != 2 {
		t.Fatalf("a plain check should answer from the cache: %+v %v", info, calls())
	}
	h.want(200, "GET", "/v1/update?refresh=1", nil, &info)
	if !info.Available || info.Latest != "99.0.0" || len(calls()) != 4 {
		t.Fatalf("refresh=1 should ask Homebrew again: %+v %v", info, calls())
	}
}
