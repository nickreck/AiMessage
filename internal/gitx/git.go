package gitx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type Repository struct {
	Root string
	Name string
}

type Branch struct {
	Name       string
	CheckedOut string
	IsDefault  bool
}

type Worktree struct {
	Path   string
	Branch string
	Commit string
}

var (
	ErrNotRepository = errors.New("not a git repository")
	ErrBranchInUse   = errors.New("branch is already checked out")
	ErrBranchMissing = errors.New("branch does not exist")
	ErrDirty         = errors.New("worktree has uncommitted changes")
)

func Discover(path string) (Repository, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return Repository{}, err
	}
	out, err := run(context.Background(), abs, "rev-parse", "--show-toplevel")
	if err != nil {
		return Repository{}, fmt.Errorf("%w: %s", ErrNotRepository, abs)
	}
	root := strings.TrimSpace(out)
	return Repository{Root: root, Name: SanitizeName(filepath.Base(root))}, nil
}

func SanitizeName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == string(filepath.Separator) {
		return "repository"
	}
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "repository"
	}
	return out
}

func DefaultBranch(ctx context.Context, root string) (string, error) {
	if out, err := run(ctx, root, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"); err == nil {
		ref := strings.TrimSpace(out)
		return strings.TrimPrefix(ref, "origin/"), nil
	}
	for _, candidate := range []string{"main", "master"} {
		if _, err := run(ctx, root, "show-ref", "--verify", "--quiet", "refs/heads/"+candidate); err == nil {
			return candidate, nil
		}
	}
	out, err := run(ctx, root, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return "", fmt.Errorf("default branch: %w", err)
	}
	return strings.TrimSpace(out), nil
}

func Branches(ctx context.Context, root string) ([]Branch, error) {
	def, err := DefaultBranch(ctx, root)
	if err != nil {
		return nil, err
	}
	checked, err := checkedOut(ctx, root)
	if err != nil {
		return nil, err
	}
	out, err := run(ctx, root, "for-each-ref", "--format=%(refname:short)", "refs/heads")
	if err != nil {
		return nil, err
	}
	var branches []Branch
	for _, name := range strings.Split(strings.TrimSpace(out), "\n") {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		branches = append(branches, Branch{
			Name:       name,
			CheckedOut: checked[name],
			IsDefault:  name == def,
		})
	}
	return branches, nil
}

func BranchCheckedOut(ctx context.Context, root, branch string) (string, bool, error) {
	checked, err := checkedOut(ctx, root)
	if err != nil {
		return "", false, err
	}
	path, ok := checked[branch]
	return path, ok, nil
}

func BranchExists(ctx context.Context, root, branch string) (bool, error) {
	_, err := run(ctx, root, "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
	if err == nil {
		return true, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return false, nil
	}
	return false, err
}

type AddRequest struct {
	Root   string
	Dest   string
	Branch string
	Base   string
	Create bool
}

func AddWorktree(ctx context.Context, req AddRequest) error {
	if req.Create {
		exists, err := BranchExists(ctx, req.Root, req.Branch)
		if err != nil {
			return err
		}
		if exists {
			return fmt.Errorf("branch %s already exists", req.Branch)
		}
		if _, err := os.Stat(req.Dest); err == nil {
			return fmt.Errorf("worktree path already exists: %s", req.Dest)
		}
		if err := os.MkdirAll(filepath.Dir(req.Dest), 0o755); err != nil {
			return err
		}
		_, err = run(ctx, req.Root, "worktree", "add", "-b", req.Branch, req.Dest, req.Base)
		if err != nil {
			return fmt.Errorf("create worktree: %w", err)
		}
		return nil
	}
	exists, err := BranchExists(ctx, req.Root, req.Branch)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("%w: %s", ErrBranchMissing, req.Branch)
	}
	if path, ok, err := BranchCheckedOut(ctx, req.Root, req.Branch); err != nil {
		return err
	} else if ok {
		return fmt.Errorf("%w: %s at %s", ErrBranchInUse, req.Branch, path)
	}
	if err := os.MkdirAll(filepath.Dir(req.Dest), 0o755); err != nil {
		return err
	}
	if _, err := run(ctx, req.Root, "worktree", "add", req.Dest, req.Branch); err != nil {
		return fmt.Errorf("attach worktree: %w", err)
	}
	return nil
}

func RemoveWorktree(ctx context.Context, root, dest string) error {
	dirty, err := Dirty(ctx, dest)
	if err != nil {
		return err
	}
	if dirty {
		return fmt.Errorf("%w: %s", ErrDirty, dest)
	}
	if _, err := run(ctx, root, "worktree", "remove", dest); err != nil {
		return fmt.Errorf("remove worktree: %w", err)
	}
	return nil
}

func Dirty(ctx context.Context, dir string) (bool, error) {
	out, err := run(ctx, dir, "status", "--porcelain")
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) != "", nil
}

func Status(ctx context.Context, dir string) (string, error) {
	out, err := run(ctx, dir, "status", "--short", "--branch")
	if err != nil {
		return "", err
	}
	text := strings.TrimRight(out, "\n")
	if strings.TrimSpace(text) == "" {
		return "clean", nil
	}
	return text, nil
}

func Push(ctx context.Context, dir string) error {
	_, err := run(ctx, dir, "push", "-u", "origin", "HEAD")
	if err != nil {
		return fmt.Errorf("push: %w", err)
	}
	return nil
}

func checkedOut(ctx context.Context, root string) (map[string]string, error) {
	out, err := run(ctx, root, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	found := map[string]string{}
	var path, branch string
	flush := func() {
		if path != "" && branch != "" {
			found[branch] = path
		}
		path, branch = "", ""
	}
	for _, line := range strings.Split(out, "\n") {
		switch {
		case line == "":
			flush()
		case strings.HasPrefix(line, "worktree "):
			flush()
			path = strings.TrimPrefix(line, "worktree ")
		case strings.HasPrefix(line, "branch "):
			branch = strings.TrimPrefix(line, "branch ")
			branch = strings.TrimPrefix(branch, "refs/heads/")
		}
	}
	flush()
	return found, nil
}

func run(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		if msg == "" {
			return "", err
		}
		return "", fmt.Errorf("%w: %s", err, msg)
	}
	return stdout.String(), nil
}
