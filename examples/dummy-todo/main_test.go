package main

import (
	"bytes"
	"strings"
	"testing"

	"dummytodo/todo"
)

// exec runs the CLI against a fresh store and returns the exit code and the
// captured stdout and stderr. Every call gets its own store and buffers, so
// tests share nothing.
func exec(t *testing.T, store *todo.Store, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := run(store, args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestAddPrintsNewItem(t *testing.T) {
	store := todo.New()
	code, out, errOut := exec(t, store, "add", "Buy", "milk")

	if code != exitOK {
		t.Fatalf("exit = %d, want %d (stderr %q)", code, exitOK, errOut)
	}
	if out != "added 1: Buy milk\n" {
		t.Fatalf("stdout = %q", out)
	}
	if errOut != "" {
		t.Fatalf("stderr = %q, want empty", errOut)
	}
	if got := store.List(); len(got) != 1 || got[0].Title != "Buy milk" {
		t.Fatalf("store after add = %+v", got)
	}
}

func TestAddWithoutTitleIsUsageError(t *testing.T) {
	for _, args := range [][]string{{"add"}, {"add", "   "}} {
		store := todo.New()
		code, out, errOut := exec(t, store, args...)

		if code != exitUsage {
			t.Fatalf("%v: exit = %d, want %d", args, code, exitUsage)
		}
		if out != "" {
			t.Fatalf("%v: stdout = %q, want empty", args, out)
		}
		if !strings.Contains(errOut, "title is required") {
			t.Fatalf("%v: stderr = %q", args, errOut)
		}
		if got := store.List(); len(got) != 0 {
			t.Fatalf("%v: store should be empty, got %+v", args, got)
		}
	}
}

func TestListEmpty(t *testing.T) {
	code, out, errOut := exec(t, todo.New(), "list")

	if code != exitOK {
		t.Fatalf("exit = %d, want %d (stderr %q)", code, exitOK, errOut)
	}
	if out != "no todos\n" {
		t.Fatalf("stdout = %q", out)
	}
}

func TestListShowsItemsWithDoneMarks(t *testing.T) {
	store := todo.New()
	for _, title := range []string{"first", "second"} {
		if code, _, errOut := exec(t, store, "add", title); code != exitOK {
			t.Fatalf("add %q: exit %d, stderr %q", title, code, errOut)
		}
	}
	if code, _, errOut := exec(t, store, "done", "2"); code != exitOK {
		t.Fatalf("done 2: exit %d, stderr %q", code, errOut)
	}

	code, out, errOut := exec(t, store, "list")
	if code != exitOK {
		t.Fatalf("exit = %d, want %d (stderr %q)", code, exitOK, errOut)
	}
	want := "[ ] 1 first\n[x] 2 second\n"
	if out != want {
		t.Fatalf("stdout = %q, want %q", out, want)
	}
}

func TestListRejectsArguments(t *testing.T) {
	code, out, errOut := exec(t, todo.New(), "list", "extra")

	if code != exitUsage {
		t.Fatalf("exit = %d, want %d", code, exitUsage)
	}
	if out != "" {
		t.Fatalf("stdout = %q, want empty", out)
	}
	if !strings.Contains(errOut, "takes no arguments") {
		t.Fatalf("stderr = %q", errOut)
	}
}

func TestDoneMarksItem(t *testing.T) {
	store := todo.New()
	if code, _, errOut := exec(t, store, "add", "task"); code != exitOK {
		t.Fatalf("add: exit %d, stderr %q", code, errOut)
	}

	code, out, errOut := exec(t, store, "done", "1")
	if code != exitOK {
		t.Fatalf("exit = %d, want %d (stderr %q)", code, exitOK, errOut)
	}
	if out != "done 1: task\n" {
		t.Fatalf("stdout = %q", out)
	}
	if got := store.List(); len(got) != 1 || !got[0].Done {
		t.Fatalf("store after done = %+v, want item 1 done", got)
	}
}

func TestDoneErrorPaths(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		wantExit int
		wantErr  string
	}{
		{name: "no ID", args: []string{"done"}, wantExit: exitUsage, wantErr: "exactly one ID"},
		{name: "too many args", args: []string{"done", "1", "2"}, wantExit: exitUsage, wantErr: "exactly one ID"},
		{name: "non-numeric ID", args: []string{"done", "abc"}, wantExit: exitUsage, wantErr: "must be a number"},
		{name: "unknown ID", args: []string{"done", "99"}, wantExit: exitError, wantErr: "no todo with ID 99"},
		{name: "zero ID", args: []string{"done", "0"}, wantExit: exitError, wantErr: "no todo with ID 0"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := todo.New()
			if code, _, errOut := exec(t, store, "add", "only"); code != exitOK {
				t.Fatalf("add: exit %d, stderr %q", code, errOut)
			}

			code, out, errOut := exec(t, store, tt.args...)
			if code != tt.wantExit {
				t.Fatalf("exit = %d, want %d (stderr %q)", code, tt.wantExit, errOut)
			}
			if out != "" {
				t.Fatalf("stdout = %q, want empty", out)
			}
			if !strings.Contains(errOut, tt.wantErr) {
				t.Fatalf("stderr = %q, want it to contain %q", errOut, tt.wantErr)
			}
			if got := store.List(); len(got) != 1 || got[0].Done {
				t.Fatalf("failed done must not change items, got %+v", got)
			}
		})
	}
}

func TestNoArgsPrintsUsageToStderr(t *testing.T) {
	code, out, errOut := exec(t, todo.New())

	if code != exitUsage {
		t.Fatalf("exit = %d, want %d", code, exitUsage)
	}
	if out != "" {
		t.Fatalf("stdout = %q, want empty", out)
	}
	if !strings.Contains(errOut, "usage:") {
		t.Fatalf("stderr = %q, want usage text", errOut)
	}
}

func TestUnknownCommandIsUsageError(t *testing.T) {
	code, out, errOut := exec(t, todo.New(), "frobnicate")

	if code != exitUsage {
		t.Fatalf("exit = %d, want %d", code, exitUsage)
	}
	if out != "" {
		t.Fatalf("stdout = %q, want empty", out)
	}
	if !strings.Contains(errOut, `unknown command "frobnicate"`) || !strings.Contains(errOut, "usage:") {
		t.Fatalf("stderr = %q", errOut)
	}
}

func TestHelpPrintsUsageToStdout(t *testing.T) {
	for _, arg := range []string{"help", "-h", "--help"} {
		t.Run(arg, func(t *testing.T) {
			code, out, errOut := exec(t, todo.New(), arg)

			if code != exitOK {
				t.Fatalf("exit = %d, want %d", code, exitOK)
			}
			if !strings.Contains(out, "usage:") {
				t.Fatalf("stdout = %q, want usage text", out)
			}
			if errOut != "" {
				t.Fatalf("stderr = %q, want empty", errOut)
			}
		})
	}
}

func TestSeparateRunsDoNotShareState(t *testing.T) {
	// Mirrors two separate process invocations: each gets a fresh store, so
	// an item added in one run is not visible to `list` in the next.
	if code, _, errOut := exec(t, todo.New(), "add", "gone after exit"); code != exitOK {
		t.Fatalf("add: exit %d, stderr %q", code, errOut)
	}

	code, out, errOut := exec(t, todo.New(), "list")
	if code != exitOK {
		t.Fatalf("list: exit %d, stderr %q", code, errOut)
	}
	if out != "no todos\n" {
		t.Fatalf("list in a new run = %q, want no todos", out)
	}
}
