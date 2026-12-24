package readonly

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// sandboxFilesystem is the sandbox's filesystem rules of a settings map.
func sandboxFilesystem(t *testing.T, set map[string]any) (allow, deny []string) {
	t.Helper()
	raw, _ := json.Marshal(set)
	var got struct {
		Sandbox struct {
			Filesystem struct{ AllowWrite, DenyWrite []string }
		} `json:"sandbox"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	return got.Sandbox.Filesystem.AllowWrite, got.Sandbox.Filesystem.DenyWrite
}

// A session in two projects may not write the git directories of either: each repository's common
// git dir and each worktree's own are denied, and the extra folder is writable like the main one.
func TestSettingsDenyTheGitDirsOfEveryWorkdir(t *testing.T) {
	isolate(t)
	repo, scratch := namedRepoWithScratch(t, "app", "s1")
	other, otherScratch := namedRepoWithScratch(t, "mobile", "s1")
	set, err := Settings(Options{Exe: "x", Workdir: scratch, ExtraWorkdirs: []string{otherScratch}, RequireGit: true})
	if err != nil {
		t.Fatal(err)
	}
	allow, deny := sandboxFilesystem(t, set)
	for _, r := range []string{repo, other} {
		real, _ := filepath.EvalSymlinks(r)
		if !slices.Contains(deny, filepath.Join(real, ".git")) {
			t.Errorf("denyWrite lacks %s/.git: %v", real, deny)
		}
		own := 0
		for _, d := range deny {
			if strings.HasPrefix(d, filepath.Join(real, ".git", "worktrees")) {
				own++
			}
		}
		if own != 1 {
			t.Errorf("denyWrite must list the worktree git dir of %s once: %v", r, deny)
		}
	}
	if !slices.Contains(allow, otherScratch) {
		t.Errorf("allowWrite lacks the extra folder %s: %v", otherScratch, allow)
	}
}

// A session with no extra folders gets the same settings as before there could be any.
func TestSettingsWithoutExtrasAreUnchanged(t *testing.T) {
	isolate(t)
	_, scratch := repoWithScratch(t)
	o := Options{Exe: "x", Workdir: scratch, WritePaths: []string{"/var/cache/x"}, RequireGit: true}
	plain, err := Settings(o)
	if err != nil {
		t.Fatal(err)
	}
	o.ExtraWorkdirs = []string{}
	empty, err := Settings(o)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(plain)
	b, _ := json.Marshal(empty)
	if string(a) != string(b) {
		t.Fatalf("settings differ:\n%s\n%s", a, b)
	}
	allow, _ := sandboxFilesystem(t, plain)
	if !slices.Equal(allow, []string{"/var/cache/x"}) {
		t.Fatalf("allowWrite %v", allow)
	}
}

// An extra folder whose git directories cannot be found stops the launch, as the main one does.
func TestProfileFailsClosedWithoutAnExtraFoldersGitDirs(t *testing.T) {
	isolate(t)
	_, scratch := repoWithScratch(t)
	p := Profile(Options{Exe: "x", Workdir: scratch, ExtraWorkdirs: []string{filepath.Join(t.TempDir(), "gone")}, RequireGit: true})
	if p.Err == nil || !strings.Contains(p.Err.Error(), "gone") {
		t.Fatalf("err %v, want one naming the missing folder", p.Err)
	}
}

// The primary folder's baseline keeps the session id as its key; every other folder has its own,
// and removing a session's baselines removes them all and nobody else's.
func TestTreeKeysAndRemovingEveryBaseline(t *testing.T) {
	isolate(t)
	if TreeKey("sid", 0) != "sid" {
		t.Fatalf("primary key %q", TreeKey("sid", 0))
	}
	if TreeKey("sid", 1) == TreeKey("sid", 2) || TreeKey("sid", 1) == "sid" {
		t.Fatal("every folder needs a key of its own")
	}
	keys := []string{TreeKey("sid", 0), TreeKey("sid", 1), TreeKey("sid", 2), TreeKey("sid2", 0), TreeKey("sid2", 1)}
	for i, k := range keys {
		if err := SaveBaseline(k, Baseline{Head: strings.Repeat("a", i+1)}); err != nil {
			t.Fatal(err)
		}
	}
	if b, ok := LoadBaseline(TreeKey("sid", 2)); !ok || b.Head != "aaa" {
		t.Fatalf("baseline of the third folder: %+v %v", b, ok)
	}
	RemoveBaseline("sid")
	for _, k := range keys[:3] {
		if _, ok := LoadBaseline(k); ok {
			t.Errorf("baseline %s still there", k)
		}
	}
	for _, k := range keys[3:] {
		if _, err := os.Stat(BaselinePath(k)); err != nil {
			t.Errorf("another session's baseline %s was removed", k)
		}
	}
}

func TestBaselineKeysStayInTheStateFolder(t *testing.T) {
	isolate(t)
	dir := filepath.Dir(BaselinePath("sid"))
	for _, k := range []string{"..", "a..b", "../../etc/x", "sid/../.."} {
		if got := filepath.Dir(BaselinePath(k)); got != dir {
			t.Errorf("key %q leaves the state folder: %s", k, BaselinePath(k))
		}
		if strings.Contains(filepath.Base(BaselinePath(k)), "..") {
			t.Errorf("key %q gives file name %s", k, filepath.Base(BaselinePath(k)))
		}
	}
	if err := SaveBaseline(TreeKey("sid", 1), Baseline{Head: "a"}); err != nil {
		t.Fatal(err)
	}
	RemoveBaseline("*")
	if _, ok := LoadBaseline(TreeKey("sid", 1)); !ok {
		t.Fatal("a pattern session id removed another session's baseline")
	}
}
