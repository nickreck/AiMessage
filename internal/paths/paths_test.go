package paths

import (
	"path/filepath"
	"testing"
)

func TestEvalPathsAreUnderHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GUILD_HOME", home)
	if got, want := EvalDir(), filepath.Join(home, "eval"); got != want {
		t.Errorf("EvalDir() = %q, want %q", got, want)
	}
	if got, want := EvalDB(), filepath.Join(home, "eval", "eval.db"); got != want {
		t.Errorf("EvalDB() = %q, want %q", got, want)
	}
}
