package config

import (
	"fmt"
	"os"
	"path/filepath"
)

type Paths struct {
	Root      string
	DB        string
	Worktrees string
	Sessions  string
	Pricing   string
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
	}
	for _, dir := range []string{p.Root, p.Worktrees, p.Sessions} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return Paths{}, fmt.Errorf("create %s: %w", dir, err)
		}
	}
	return p, nil
}
