package work

import (
	"testing"

	"github.com/nickreck/aimessage/internal/store"
)

// failOn installs a SQLite trigger that aborts the statements it matches, so a test can make exactly
// one write of a multi-step operation fail, as a crash or a store error between two steps does. The
// returned function removes it again; the trigger is dropped with the database at the end of the test.
//
//	failOn(t, st, "BEFORE INSERT ON work_entries WHEN NEW.kind = 'owner_answer'")
func failOn(t *testing.T, st *store.Store, when string) (clear func()) {
	t.Helper()
	name := "inject_" + shortHash([]byte(when))
	if _, err := st.DB.Exec(`CREATE TRIGGER ` + name + ` ` + when + ` BEGIN SELECT RAISE(ABORT, 'injected failure'); END`); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if _, err := st.DB.Exec(`DROP TRIGGER IF EXISTS ` + name); err != nil {
			t.Fatal(err)
		}
	}
}
