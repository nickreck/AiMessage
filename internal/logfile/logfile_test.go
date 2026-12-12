package logfile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRotatesAndKeepsOldFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "logs", "daemon.log")
	w, err := Open(path, 10, 2)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"aaaaaaaa\n", "bbbbbbbb\n", "cccccccc\n", "dddddddd\n"} {
		if _, err := w.Write([]byte(line)); err != nil {
			t.Fatal(err)
		}
	}
	_ = w.Close()
	want := map[string]string{path: "dddddddd\n", path + ".1": "cccccccc\n", path + ".2": "bbbbbbbb\n"}
	for p, content := range want {
		b, err := os.ReadFile(p)
		if err != nil || string(b) != content {
			t.Fatalf("%s = %q, %v; want %q", filepath.Base(p), b, err, content)
		}
		if st, _ := os.Stat(p); st.Mode().Perm() != 0o600 {
			t.Fatalf("%s mode %v", p, st.Mode())
		}
	}
	if _, err := os.Stat(path + ".3"); err == nil {
		t.Fatal("kept more than 2 old files")
	}
}

func TestReopenAppendsAndWritesAfterCloseFail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.log")
	w, _ := Open(path, 1<<20, 1)
	_, _ = w.Write([]byte("one\n"))
	_ = w.Close()
	if _, err := w.Write([]byte("x")); err == nil {
		t.Fatal("write after close must fail")
	}
	w, _ = Open(path, 1<<20, 1)
	_, _ = w.Write([]byte("two\n"))
	_ = w.Close()
	if b, _ := os.ReadFile(path); !strings.Contains(string(b), "one\ntwo\n") {
		t.Fatalf("%q", b)
	}
}
