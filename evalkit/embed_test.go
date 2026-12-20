package evalkit

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
)

func TestSourceHoldsPackageAndSchemas(t *testing.T) {
	for _, name := range []string{
		"src/evalkit/__init__.py",
		"src/evalkit/__main__.py",
		"src/evalkit/cli.py",
		"src/evalkit/graders/__init__.py",
		"src/evalkit/graders/forecast.py",
		"src/evalkit/schemas/task.json",
		"src/evalkit/schemas/trial.json",
		"src/evalkit/schemas/reference.json",
		"src/evalkit/schemas/score.json",
		"src/evalkit/schemas/suite.json",
		"src/evalkit/schemas/label.json",
		"src/evalkit/schemas/report.json",
	} {
		if _, err := fs.Stat(Source, name); err != nil {
			t.Errorf("embedded source lacks %s: %v", name, err)
		}
	}
}

func TestSourceHasNoBytecode(t *testing.T) {
	err := fs.WalkDir(Source, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.Contains(path, "__pycache__") || strings.HasSuffix(path, ".pyc") {
			t.Errorf("embedded source holds bytecode: %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestVersion(t *testing.T) {
	if !regexp.MustCompile(`^[0-9a-f]{16}$`).MatchString(Version) {
		t.Fatalf("Version = %q, want 16 hex characters", Version)
	}
	if again := sourceVersion(Source); again != Version {
		t.Fatalf("sourceVersion is not stable: %q then %q", Version, again)
	}
	a := fstest.MapFS{"x/a.py": {Data: []byte("1")}}
	b := fstest.MapFS{"x/a.py": {Data: []byte("2")}}
	renamed := fstest.MapFS{"x/b.py": {Data: []byte("1")}}
	if sourceVersion(a) == sourceVersion(b) {
		t.Error("a content change must change the version")
	}
	if sourceVersion(a) == sourceVersion(renamed) {
		t.Error("a rename must change the version")
	}
}
