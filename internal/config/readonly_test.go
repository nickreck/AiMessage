package config

import (
	"path/filepath"
	"reflect"
	"testing"
)

func TestReadonlyWritePathsDefaultsAndSet(t *testing.T) {
	c := Default()
	if len(c.ReadonlyWritePaths) == 0 {
		t.Fatal("no default cache paths")
	}
	if err := SetKey(&c, "readonly_write_paths", "~/a, /var/cache/b"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(c.ReadonlyWritePaths, []string{"~/a", "/var/cache/b"}) {
		t.Fatalf("got %#v", c.ReadonlyWritePaths)
	}
	if err := SetKey(&c, "readonly_allow_commands", `["make lint","./scripts/ci"]`); err != nil {
		t.Fatal(err)
	}
	if len(c.ReadonlyAllowCommands) != 2 {
		t.Fatalf("got %#v", c.ReadonlyAllowCommands)
	}
}

func TestReadonlyWritePathsValidation(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, bad := range []string{"/", "~", home, "relative/dir", "", "~/repo/.git/hooks", "/x/.git"} {
		c := Default()
		c.ReadonlyWritePaths = []string{bad}
		if err := Validate(&c); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	c := Default()
	c.ReadonlyAllowCommands = []string{" "}
	if err := Validate(&c); err == nil {
		t.Error("blank allowed command accepted")
	}
	c = Default()
	if err := Validate(&c); err != nil {
		t.Fatalf("defaults invalid: %v", err)
	}
}

func TestExpandPaths(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GOCACHE", "")
	t.Setenv("GOMODCACHE", filepath.Join(home, "mod"))
	got := ExpandPaths([]string{"~/a", "$GOCACHE", "$GOMODCACHE", "$GOMODCACHE", "relative", "", "/abs/../abs/b/"})
	want := []string{filepath.Join(home, "a"), filepath.Join(home, "mod"), "/abs/b"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v want %#v", got, want)
	}
}
