package daemon

import (
	"os"
	"path/filepath"
	"testing"
)

// stubGH puts a gh on the PATH that answers `pr list` with list and refuses `pr create`, as GitHub
// does for a branch that already has a pull request.
func stubGH(t *testing.T, list string) {
	t.Helper()
	bin := t.TempDir()
	script := "#!/bin/sh\ncase \"$1 $2\" in\n\"pr list\") echo '" + list + "';;\n\"pr create\") echo 'a pull request for branch already exists' >&2; exit 1;;\nesac\n"
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// A pull request opened by an attempt that died before recording it is adopted, not created again.
func TestAnOpenPullRequestOfTheIntegrationBranchIsAdopted(t *testing.T) {
	stubGH(t, `[{"number":7,"url":"https://github.com/o/r/pull/7","state":"OPEN","title":"T","baseRefName":"main","headRefName":"agent/x"}]`)
	pr, ok := findOpenPR(t.TempDir(), "agent/x")
	if !ok || pr.Number != 7 || pr.URL != "https://github.com/o/r/pull/7" || pr.State != "OPEN" {
		t.Fatalf("%+v %v", pr, ok)
	}
}

func TestNoPullRequestMeansNothingToAdopt(t *testing.T) {
	stubGH(t, `[]`)
	if pr, ok := findOpenPR(t.TempDir(), "agent/x"); ok {
		t.Fatalf("%+v", pr)
	}
}
