package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type Paths struct {
	Root      string
	DB        string
	Worktrees string
	Sessions  string
	Pricing   string
	Settings  string
}

func Load() (Paths, error) {
	root := os.Getenv("AGENTCTL_HOME")
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return Paths{}, fmt.Errorf("home directory: %w", err)
		}
		root = filepath.Join(home, ".agentctl")
	}
	p := Paths{
		Root:      root,
		DB:        filepath.Join(root, "agentctl.db"),
		Worktrees: filepath.Join(root, "worktrees"),
		Sessions:  filepath.Join(root, "sessions"),
		Pricing:   filepath.Join(root, "pricing.json"),
		Settings:  filepath.Join(root, "settings.json"),
	}
	for _, dir := range []string{p.Root, p.Worktrees, p.Sessions} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return Paths{}, fmt.Errorf("create %s: %w", dir, err)
		}
	}
	return p, nil
}

const SettingsVersion = 1

// Settings is the user-facing configuration stored in settings.json.
// Keys holds only bindings that differ from the active preset.
type Settings struct {
	Version         int                 `json:"version"`
	SetupComplete   bool                `json:"setup_complete"`
	ReposDir        string              `json:"repos_dir"`
	DefaultProvider string              `json:"default_provider"`
	DefaultModel    string              `json:"default_model"`
	Preset          string              `json:"preset,omitempty"`
	Keys            map[string][]string `json:"keys,omitempty"`
}

func LoadSettings(p Paths) (Settings, error) {
	data, err := os.ReadFile(p.SettingsPath())
	if err != nil {
		if os.IsNotExist(err) {
			return Settings{Version: SettingsVersion}, nil
		}
		return Settings{}, fmt.Errorf("read settings: %w", err)
	}
	var s Settings
	if err := json.Unmarshal(data, &s); err != nil {
		return Settings{}, fmt.Errorf("parse settings: %w", err)
	}
	if s.Version == 0 {
		s.Version = SettingsVersion
	}
	return s, nil
}

func SaveSettings(p Paths, s Settings) error {
	if s.Version == 0 {
		s.Version = SettingsVersion
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	path := p.SettingsPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".settings-*.json")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		cleanup()
		return err
	}
	return nil
}

func (p Paths) SettingsPath() string {
	if p.Settings != "" {
		return p.Settings
	}
	return filepath.Join(p.Root, "settings.json")
}

// GuessReposDir returns the first existing source directory under the home
// directory, or ~/code when none of the usual names exist yet.
func GuessReposDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	for _, name := range []string{"code", "src", "gh", "dev", "projects"} {
		candidate := filepath.Join(home, name)
		info, err := os.Stat(candidate)
		if err == nil && info.IsDir() {
			return candidate
		}
	}
	return filepath.Join(home, "code")
}

// ExpandPath expands a leading ~ and returns an absolute path.
func ExpandPath(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", fmt.Errorf("path is empty")
	}
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		if path == "~" {
			path = home
		} else {
			path = filepath.Join(home, path[2:])
		}
	}
	return filepath.Abs(path)
}
