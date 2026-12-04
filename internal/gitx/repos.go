package gitx

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// FindRepos returns git repositories at dir or up to depth levels beneath it.
// A repository is a directory containing a .git entry. Search does not descend
// into a repository, and it skips hidden directories.
func FindRepos(dir string, depth int) ([]Repository, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", abs)
	}
	var found []Repository
	if err := walkRepos(abs, depth, &found); err != nil {
		return nil, err
	}
	sort.Slice(found, func(i, j int) bool {
		if found[i].Name != found[j].Name {
			return found[i].Name < found[j].Name
		}
		return found[i].Root < found[j].Root
	})
	return found, nil
}

func walkRepos(dir string, depth int, found *[]Repository) error {
	if isRepo(dir) {
		*found = append(*found, Repository{Root: dir, Name: SanitizeName(filepath.Base(dir))})
		return nil
	}
	if depth <= 0 {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasPrefix(name, ".") || name == "node_modules" || name == "vendor" {
			continue
		}
		if err := walkRepos(filepath.Join(dir, name), depth-1, found); err != nil {
			return err
		}
	}
	return nil
}

func isRepo(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil && (info.IsDir() || info.Mode().IsRegular())
}
