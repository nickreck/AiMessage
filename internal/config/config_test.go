package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSettingsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	paths := Paths{Root: dir, Settings: filepath.Join(dir, "settings.json")}
	in := Settings{
		Version:         SettingsVersion,
		SetupComplete:   true,
		ReposDir:        "/tmp/code",
		DefaultProvider: "claude",
		DefaultModel:    "opus",
		Preset:          "simple",
		Keys:            map[string][]string{"new": {"ctrl+n"}, "delete": {}},
	}
	if err := SaveSettings(paths, in); err != nil {
		t.Fatal(err)
	}
	out, err := LoadSettings(paths)
	if err != nil {
		t.Fatal(err)
	}
	if !out.SetupComplete || out.ReposDir != in.ReposDir || out.DefaultProvider != "claude" || out.DefaultModel != "opus" || out.Preset != "simple" {
		t.Fatalf("settings = %+v", out)
	}
	if got := out.Keys["new"]; len(got) != 1 || got[0] != "ctrl+n" {
		t.Fatalf("keys = %+v", out.Keys)
	}
	if got, ok := out.Keys["delete"]; !ok || len(got) != 0 {
		t.Fatalf("unbound delete = %#v ok=%v", got, ok)
	}
}

func TestLoadSettingsMissing(t *testing.T) {
	dir := t.TempDir()
	paths := Paths{Root: dir}
	s, err := LoadSettings(paths)
	if err != nil {
		t.Fatal(err)
	}
	if s.SetupComplete || s.Version != SettingsVersion {
		t.Fatalf("settings = %+v", s)
	}
	if _, err := os.Stat(filepath.Join(dir, "settings.json")); !os.IsNotExist(err) {
		t.Fatal("missing file was created")
	}
}

func TestExpandPath(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	got, err := ExpandPath("~/code")
	if err != nil {
		t.Fatal(err)
	}
	if got != filepath.Join(home, "code") {
		t.Fatalf("got %s", got)
	}
}
