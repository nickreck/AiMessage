package gitx

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFindReposDepth(t *testing.T) {
	root := t.TempDir()
	mkdirRepo(t, filepath.Join(root, "a"))
	mkdirRepo(t, filepath.Join(root, "b", "c"))
	mkdirRepo(t, filepath.Join(root, "d", "e", "f"))
	mkdirRepo(t, root+"-not")
	if err := os.Mkdir(filepath.Join(root, ".hidden"), 0o755); err != nil {
		t.Fatal(err)
	}
	mkdirRepo(t, filepath.Join(root, ".hidden", "secret"))

	found, err := FindRepos(root, 2)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, repo := range found {
		got[repo.Root] = true
	}
	if !got[filepath.Join(root, "a")] || !got[filepath.Join(root, "b", "c")] {
		t.Fatalf("found = %+v", found)
	}
	if got[filepath.Join(root, "d", "e", "f")] {
		t.Fatalf("depth 3 repo included: %+v", found)
	}
	if got[filepath.Join(root, ".hidden", "secret")] {
		t.Fatal("hidden repo included")
	}
}

func TestFindReposRootItself(t *testing.T) {
	root := t.TempDir()
	mkdirRepo(t, root)
	mkdirRepo(t, filepath.Join(root, "nested"))
	found, err := FindRepos(root, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0].Root != root {
		t.Fatalf("found = %+v", found)
	}
}

func TestFindReposMissing(t *testing.T) {
	_, err := FindRepos(filepath.Join(t.TempDir(), "nope"), 2)
	if err == nil {
		t.Fatal("expected error")
	}
}

func mkdirRepo(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
}
