package ship

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// repoWithRemote makes a work repo whose origin is a local bare repo.
func repoWithRemote(t *testing.T) (work, remote string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	remote = filepath.Join(root, "origin.git")
	work = filepath.Join(root, "work")
	git(t, root, "init", "--bare", "-b", "main", remote)
	git(t, root, "init", "-b", "main", work)
	git(t, work, "config", "user.email", "t@example.com")
	git(t, work, "config", "user.name", "Test")
	git(t, work, "remote", "add", "origin", remote)
	os.WriteFile(filepath.Join(work, "a.txt"), []byte("a\n"), 0o644)
	git(t, work, "add", "-A")
	git(t, work, "commit", "-m", "init")
	git(t, work, "push", "-u", "origin", "main")
	git(t, work, "checkout", "-b", "feature")
	return work, remote
}

// stubGH puts a fake gh first on PATH and logs its arguments.
func stubGH(t *testing.T) string {
	t.Helper()
	bin := t.TempDir()
	log := filepath.Join(bin, "gh.log")
	script := "#!/bin/sh\necho \"$@\" >> '" + log + "'\n" +
		"case \"$1 $2\" in\n" +
		"\"pr create\") echo https://github.com/o/r/pull/7;;\n" +
		"\"pr view\") echo '{\"number\":7,\"url\":\"https://github.com/o/r/pull/7\",\"state\":\"OPEN\",\"title\":\"T\",\"baseRefName\":\"main\",\"headRefName\":\"feature\"}';;\n" +
		"esac\n"
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return log
}

func TestRunCommitPushPR(t *testing.T) {
	work, remote := repoWithRemote(t)
	log := stubGH(t)
	os.WriteFile(filepath.Join(work, "b.txt"), []byte("b\n"), 0o644)
	res, err := Run(work, "feature", Request{Commit: true, Message: "add b", Push: true, OpenPR: true, Title: "T", Body: "body", Base: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Committed || !res.Pushed || res.PR.Number != 7 || res.PR.Head != "feature" || res.PR.Base != "main" {
		t.Fatalf("%+v", res)
	}
	if got := git(t, remote, "log", "-1", "--format=%s", "feature"); got != "add b" {
		t.Fatalf("remote head %q", got)
	}
	logged, _ := os.ReadFile(log)
	if !strings.Contains(string(logged), "pr create --base main --title T --body body") {
		t.Fatalf("gh calls: %s", logged)
	}
}

func TestRunRequiresMessageAndDefaultsBase(t *testing.T) {
	work, _ := repoWithRemote(t)
	if _, err := Run(work, "feature", Request{Commit: true, Message: "  "}); err == nil {
		t.Fatal("blank commit message must fail")
	}
	log := stubGH(t)
	res, err := Run(work, "feature", Request{Push: true, OpenPR: true})
	if err != nil {
		t.Fatal(err)
	}
	logged, _ := os.ReadFile(log)
	if res.PR.Base != "main" || !strings.Contains(string(logged), "--title feature") {
		t.Fatalf("%+v %s", res, logged)
	}
}

func TestDraftTextFallback(t *testing.T) {
	work, _ := repoWithRemote(t)
	os.WriteFile(filepath.Join(work, "a.txt"), []byte("changed\n"), 0o644)
	txt, err := DraftText(nil, work, "main")
	if err != nil {
		t.Fatal(err)
	}
	if txt.Title == "" {
		t.Fatalf("%+v", txt)
	}
	if got := trimTitle(strings.Repeat("x", 100)); len(got) != 72 {
		t.Fatal(len(got))
	}
	if title, body := splitTitle("T\n\nB"); title != "T" || body != "B" {
		t.Fatalf("%q %q", title, body)
	}
}

func TestResolveBase(t *testing.T) {
	work, _ := repoWithRemote(t)
	stubGH(t) // gh prints nothing for repo view, so it never decides
	if got := ResolveBase(work, "release", "develop"); got != "release" {
		t.Fatalf("explicit: %q", got)
	}
	if got := ResolveBase(work, "", "develop"); got != "develop" {
		t.Fatalf("session: %q", got)
	}
	git(t, work, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk")
	if got := ResolveBase(work, "", ""); got != "trunk" {
		t.Fatalf("origin/HEAD: %q", got)
	}
	git(t, work, "symbolic-ref", "--delete", "refs/remotes/origin/HEAD")
	if got := ResolveBase(work, "", ""); got != "main" {
		t.Fatalf("git guess: %q", got)
	}
}

func TestResolveBaseUsesGitHubDefault(t *testing.T) {
	work, _ := repoWithRemote(t)
	bin := t.TempDir()
	script := "#!/bin/sh\necho develop\n"
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if got := ResolveBase(work, "", ""); got != "develop" {
		t.Fatalf("gh default: %q", got)
	}
}

func TestRunOpensPRAgainstSessionBase(t *testing.T) {
	work, _ := repoWithRemote(t)
	log := stubGH(t)
	if _, err := Run(work, "feature", Request{Push: true, OpenPR: true, Title: "T", Base: ResolveBase(work, "", "develop")}); err != nil {
		t.Fatal(err)
	}
	logged, _ := os.ReadFile(log)
	if !strings.Contains(string(logged), "pr create --base develop ") {
		t.Fatalf("gh calls: %s", logged)
	}
}

func TestDraftTextWithoutAgentUsesCommits(t *testing.T) {
	work, _ := repoWithRemote(t)
	os.WriteFile(filepath.Join(work, "c.txt"), []byte("c\n"), 0o644)
	git(t, work, "add", "-A")
	git(t, work, "commit", "-m", "add c")
	os.WriteFile(filepath.Join(work, "c.txt"), []byte("changed\n"), 0o644)
	for name, ask := range map[string]func(string) (string, error){
		"no agent":     nil,
		"agent fails":  func(string) (string, error) { return "", errors.New("refused") },
		"agent silent": func(string) (string, error) { return "  \n", nil },
	} {
		txt, err := DraftText(ask, work, "main")
		if err != nil {
			t.Fatal(err)
		}
		if txt.Title != "add c" || txt.Body != "- add c" {
			t.Fatalf("%s: %+v", name, txt)
		}
	}
}

func TestDraftTextAsksTheAgentAboutTheDiff(t *testing.T) {
	work, _ := repoWithRemote(t)
	os.WriteFile(filepath.Join(work, "a.txt"), []byte("changed\n"), 0o644)
	var asked string
	txt, err := DraftText(func(prompt string) (string, error) {
		asked = prompt
		return "Change a\n\nIt changes a.", nil
	}, work, "main")
	if err != nil {
		t.Fatal(err)
	}
	if txt.Title != "Change a" || txt.Body != "It changes a." {
		t.Fatalf("%+v", txt)
	}
	if !strings.Contains(asked, "+changed") {
		t.Fatalf("the prompt has no diff: %q", asked)
	}
}
