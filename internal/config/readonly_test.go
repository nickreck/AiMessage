package config

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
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

func TestReadonlyAllowedHostsDefaultsAndOldConfig(t *testing.T) {
	if got := Default().ReadonlyAllowedHosts; !reflect.DeepEqual(got, DefaultReadonlyAllowedHosts()) {
		t.Fatalf("default hosts %#v", got)
	}
	old := Default()
	if err := json.Unmarshal([]byte(`{"model":"opus","readonly_allow_commands":["make lint"]}`), &old); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(old.ReadonlyAllowedHosts, DefaultReadonlyAllowedHosts()) || len(old.ReadonlyAllowEnv) != 0 {
		t.Fatalf("old config: hosts %#v env %#v", old.ReadonlyAllowedHosts, old.ReadonlyAllowEnv)
	}
	if err := Validate(&old); err != nil {
		t.Fatalf("old config invalid: %v", err)
	}
	empty := Default()
	if err := json.Unmarshal([]byte(`{"readonly_allowed_hosts":[]}`), &empty); err != nil {
		t.Fatal(err)
	}
	if empty.ReadonlyAllowedHosts == nil || len(empty.ReadonlyAllowedHosts) != 0 {
		t.Fatalf("explicit empty list became %#v", empty.ReadonlyAllowedHosts)
	}
}

func TestReadonlyAllowEnvAndHostsSet(t *testing.T) {
	c := Default()
	if err := SetKey(&c, "readonly_allow_env", "MY_VAR, OTHER_VAR"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(c.ReadonlyAllowEnv, []string{"MY_VAR", "OTHER_VAR"}) {
		t.Fatalf("env %#v", c.ReadonlyAllowEnv)
	}
	if err := SetKey(&c, "readonly_allowed_hosts", "registry.npmjs.org,*.githubusercontent.com"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(c.ReadonlyAllowedHosts, []string{"registry.npmjs.org", "*.githubusercontent.com"}) {
		t.Fatalf("hosts %#v", c.ReadonlyAllowedHosts)
	}
	if err := SetKey(&c, "readonly_allowed_hosts", "[]"); err != nil {
		t.Fatal(err)
	}
	if len(c.ReadonlyAllowedHosts) != 0 {
		t.Fatalf("hosts not emptied: %#v", c.ReadonlyAllowedHosts)
	}
}

func TestReadonlyAllowEnvRefused(t *testing.T) {
	for _, bad := range []string{
		"", "1X", "A-B", "A B", "$X", "X=1",
		"PATH", "IFS", "BASH_ENV", "ENV", "CDPATH", "SHELLOPTS", "PROMPT_COMMAND", "HOME", "TMPDIR",
		"FPATH", "ZDOTDIR", "MANPATH", "MODULE_PATH", "path", "cdpath", "fpath", "manpath", "module_path",
		"LD_PRELOAD", "DYLD_INSERT_LIBRARIES", "GIT_DIR", "GUILD_SOCK", "GUILD_SOCKET", "ld_preload", "git_dir",
	} {
		c := Default()
		c.ReadonlyAllowEnv = []string{bad}
		err := Validate(&c)
		if err == nil {
			t.Errorf("%q accepted", bad)
			continue
		}
		if !strings.Contains(err.Error(), "readonly_allow_env") || !strings.Contains(err.Error(), fmt.Sprintf("%q", bad)) {
			t.Errorf("%q: error does not name the setting and entry: %v", bad, err)
		}
	}
	c := Default()
	c.ReadonlyAllowEnv = []string{"MY_VAR", "_x1", "GUILD_HOME_X"}
	if err := Validate(&c); err != nil {
		t.Fatalf("good names refused: %v", err)
	}
}

func TestReadonlyAllowedHostsRefused(t *testing.T) {
	for _, bad := range []string{
		"", "*", "GitHub.com", "https://github.com", "github.com:443", "github.com/x", "*github.com",
		"a.*.com", "-a.com", "a-.com", "a..com", ".com", "a.com.", "user@a.com", " a.com",
	} {
		c := Default()
		c.ReadonlyAllowedHosts = []string{bad}
		err := Validate(&c)
		if err == nil {
			t.Errorf("%q accepted", bad)
			continue
		}
		if !strings.Contains(err.Error(), "readonly_allowed_hosts") {
			t.Errorf("%q: error does not name the setting: %v", bad, err)
		}
	}
	c := Default()
	c.ReadonlyAllowedHosts = []string{"localhost", "127.0.0.1", "*.github.com", "registry.npmjs.org", "x1-y.example.org"}
	if err := Validate(&c); err != nil {
		t.Fatalf("good hosts refused: %v", err)
	}
}
