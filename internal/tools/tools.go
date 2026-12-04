package tools

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
)

func Lazygit(worktree string) (*exec.Cmd, error) {
	bin, err := exec.LookPath("lazygit")
	if err != nil {
		return nil, fmt.Errorf("lazygit is not installed; brew install lazygit")
	}
	cmd := exec.Command(bin)
	cmd.Dir = worktree
	return cmd, nil
}

func Neovim(worktree, file string) (*exec.Cmd, error) {
	bin, err := exec.LookPath("nvim")
	if err != nil {
		return nil, fmt.Errorf("neovim is not installed; brew install neovim")
	}
	args := []string{}
	if file != "" {
		rel, err := safeFile(worktree, file)
		if err != nil {
			return nil, err
		}
		args = append(args, rel)
	}
	cmd := exec.Command(bin, args...)
	cmd.Dir = worktree
	return cmd, nil
}

func safeFile(worktree, file string) (string, error) {
	if filepath.IsAbs(file) {
		clean := filepath.Clean(file)
		rel, err := filepath.Rel(worktree, clean)
		if err != nil || strings.HasPrefix(rel, "..") {
			return "", fmt.Errorf("file is outside the session worktree")
		}
		return rel, nil
	}
	clean := filepath.Clean(file)
	if strings.HasPrefix(clean, "..") {
		return "", fmt.Errorf("file is outside the session worktree")
	}
	return clean, nil
}
