package main

import (
	"bytes"
	"strings"
	"testing"

	"dummytodo/todo"
)

type result struct {
	code   int
	stdout string
	stderr string
}

// runOn runs args against store s and captures the output.
func runOn(t *testing.T, s *todo.Store, args ...string) result {
	t.Helper()
	var out, errOut bytes.Buffer
	code := execute(s, args, &out, &errOut)
	return result{code: code, stdout: out.String(), stderr: errOut.String()}
}

// seeded returns a store that already holds the given titles, IDs 1..n.
func seeded(t *testing.T, titles ...string) *todo.Store {
	t.Helper()
	s := todo.New()
	for _, title := range titles {
		if _, err := s.Add(title); err != nil {
			t.Fatalf("seed %q: %v", title, err)
		}
	}
	return s
}

func expect(t *testing.T, got result, wantCode int, wantOut, wantErr string) {
	t.Helper()
	if got.code != wantCode {
		t.Errorf("exit code = %d, want %d (stdout %q, stderr %q)", got.code, wantCode, got.stdout, got.stderr)
	}
	if wantOut != "" && got.stdout != wantOut {
		t.Errorf("stdout = %q, want %q", got.stdout, wantOut)
	}
	if wantOut == "" && got.stdout != "" {
		t.Errorf("stdout = %q, want empty", got.stdout)
	}
	if wantErr != "" && !strings.Contains(got.stderr, wantErr) {
		t.Errorf("stderr = %q, want it to contain %q", got.stderr, wantErr)
	}
	if wantErr == "" && got.stderr != "" {
		t.Errorf("stderr = %q, want empty", got.stderr)
	}
}

func TestNoArgsIsUsageError(t *testing.T) {
	got := runOn(t, todo.New())
	expect(t, got, exitUsage, "", "usage: dummytodo")
}

func TestHelp(t *testing.T) {
	for _, arg := range []string{"help", "-h", "--help"} {
		got := runOn(t, todo.New(), arg)
		expect(t, got, exitOK, usage, "")
	}
}

func TestUnknownCommand(t *testing.T) {
	got := runOn(t, todo.New(), "frobnicate")
	expect(t, got, exitUsage, "", `unknown command "frobnicate"`)
	if !strings.Contains(got.stderr, "usage: dummytodo") {
		t.Errorf("stderr should include usage, got %q", got.stderr)
	}
}

func TestAdd(t *testing.T) {
	s := todo.New()
	expect(t, runOn(t, s, "add", "buy", "milk"), exitOK, "added 1: buy milk\n", "")
	expect(t, runOn(t, s, "add", "  walk dog  "), exitOK, "added 2: walk dog\n", "")
	if got := s.List(); len(got) != 2 || got[0].Title != "buy milk" || got[1].Title != "walk dog" {
		t.Fatalf("store after adds = %+v", got)
	}
}

func TestAddErrors(t *testing.T) {
	s := todo.New()
	expect(t, runOn(t, s, "add"), exitUsage, "", "add: missing title")
	expect(t, runOn(t, s, "add", "   "), exitUsage, "", "add: title must not be blank")
	expect(t, runOn(t, s, "add", ""), exitUsage, "", "add: title must not be blank")
	if got := s.List(); len(got) != 0 {
		t.Fatalf("failed adds stored %+v", got)
	}
}

func TestListEmpty(t *testing.T) {
	expect(t, runOn(t, todo.New(), "list"), exitOK, "no todos\n", "")
}

func TestListShowsItemsAndDoneState(t *testing.T) {
	s := seeded(t, "one", "two")
	runOn(t, s, "done", "2")
	expect(t, runOn(t, s, "list"), exitOK, "1 [ ] one\n2 [x] two\n", "")
}

func TestListRejectsArgs(t *testing.T) {
	expect(t, runOn(t, todo.New(), "list", "all"), exitUsage, "", "list: takes no arguments")
}

func TestDone(t *testing.T) {
	s := seeded(t, "buy milk")
	expect(t, runOn(t, s, "done", "1"), exitOK, "done 1: buy milk\n", "")
	if !s.List()[0].Done {
		t.Fatal("item 1 not marked done in store")
	}
}

func TestDoneUsageErrors(t *testing.T) {
	s := seeded(t, "one")
	expect(t, runOn(t, s, "done"), exitUsage, "", "done: want exactly one todo id")
	expect(t, runOn(t, s, "done", "1", "2"), exitUsage, "", "done: want exactly one todo id")
	expect(t, runOn(t, s, "done", "abc"), exitUsage, "", `done: invalid todo id "abc"`)
	expect(t, runOn(t, s, "done", "0"), exitUsage, "", `done: invalid todo id "0"`)
	expect(t, runOn(t, s, "done", "-1"), exitUsage, "", `done: invalid todo id "-1"`)
	if s.List()[0].Done {
		t.Fatal("usage error marked an item done")
	}
}

func TestDoneNotFound(t *testing.T) {
	s := seeded(t, "one")
	expect(t, runOn(t, s, "done", "7"), exitMissing, "", "done: todo 7 not found")
}

func TestRemove(t *testing.T) {
	s := seeded(t, "one", "two")
	expect(t, runOn(t, s, "rm", "1"), exitOK, "removed 1: one\n", "")
	expect(t, runOn(t, s, "list"), exitOK, "2 [ ] two\n", "")
}

func TestRemoveUsageErrors(t *testing.T) {
	s := seeded(t, "one")
	expect(t, runOn(t, s, "rm"), exitUsage, "", "rm: want exactly one todo id")
	expect(t, runOn(t, s, "rm", "x"), exitUsage, "", `rm: invalid todo id "x"`)
	expect(t, runOn(t, s, "rm", "0"), exitUsage, "", `rm: invalid todo id "0"`)
	if len(s.List()) != 1 {
		t.Fatal("usage error removed an item")
	}
}

func TestRemoveNotFound(t *testing.T) {
	s := seeded(t, "one")
	expect(t, runOn(t, s, "rm", "3"), exitMissing, "", "rm: todo 3 not found")
}

// run starts with an empty list every time, so nothing added in one run is
// visible in the next. This is the in-memory design, not a bug.
func TestRunUsesFreshStoreEachCall(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"list"}, &out, &errOut); code != exitOK || out.String() != "no todos\n" {
		t.Fatalf("list: code %d, stdout %q", code, out.String())
	}
	out.Reset()
	if code := run([]string{"done", "1"}, &out, &errOut); code != exitMissing {
		t.Fatalf("done on fresh store: code %d, want %d", code, exitMissing)
	}
	out.Reset()
	if code := run([]string{"add", "x"}, &out, &errOut); code != exitOK || out.String() != "added 1: x\n" {
		t.Fatalf("add: code %d, stdout %q", code, out.String())
	}
}
