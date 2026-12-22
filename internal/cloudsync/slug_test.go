package cloudsync

import (
	"errors"
	"os/exec"
	"strings"
	"testing"
)

func TestSlugOfGitHubOrigins(t *testing.T) {
	for origin, want := range map[string]string{
		"https://github.com/acme/app":              "acme/app",
		"https://github.com/acme/app.git":          "acme/app",
		"https://github.com/acme/app/":             "acme/app",
		"https://user@github.com/acme/app.git":     "acme/app",
		"http://github.com/acme/app":               "acme/app",
		"ssh://git@github.com/acme/app.git":        "acme/app",
		"ssh://git@github.com:22/acme/app.git":     "acme/app",
		"git@github.com:acme/app.git":              "acme/app",
		"git@github.com:acme/app":                  "acme/app",
		"git@GitHub.com:Acme/My.App.git":           "acme/my.app",
		"https://GITHUB.COM/NickReck/Guild.git":    "nickreck/guild",
		"  https://github.com/acme/app-2_x.git \n": "acme/app-2_x",
		"git://github.com/acme/app.git":            "acme/app",
	} {
		got, err := SlugOf(origin)
		if err != nil || got != want {
			t.Errorf("SlugOf(%q) = %q, %v; want %q", origin, got, err, want)
		}
	}
}

func TestSlugOfOriginsThatCannotSync(t *testing.T) {
	if _, err := SlugOf(""); !errors.Is(err, ErrNoOrigin) {
		t.Errorf("no origin: %v", err)
	}
	for _, origin := range []string{
		"https://gitlab.com/acme/app.git",
		"git@bitbucket.org:acme/app.git",
		"https://github.example.com/acme/app.git",
		"https://github.com/acme",               // no repo
		"https://github.com/acme/app/tree/main", // not a repo address
		"/Users/a/src/app",                      // a local folder
		"https://ghp_secret123@gitlab.com/acme/app.git",
	} {
		_, err := SlugOf(origin)
		if err == nil {
			t.Errorf("SlugOf(%q) synced", origin)
			continue
		}
		if strings.Contains(err.Error(), "ghp_secret123") {
			t.Errorf("the error quotes the origin's password: %v", err)
		}
	}
}

func TestRepoSlugReadsTheOrigin(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := gitInit(t, "")
	if _, err := RepoSlug(dir); !errors.Is(err, ErrNoOrigin) {
		t.Errorf("a repo with no origin: %v", err)
	}
	dir = gitInit(t, "git@github.com:Acme/App.git")
	if got, err := RepoSlug(dir); err != nil || got != "acme/app" {
		t.Errorf("RepoSlug = %q, %v", got, err)
	}
	dir = gitInit(t, "https://gitlab.com/acme/app.git")
	if _, err := RepoSlug(dir); err == nil {
		t.Error("a GitLab origin synced")
	}
}

// gitInit makes an empty git repo with the origin given ("" for none).
func gitInit(t *testing.T, origin string) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	run("init", "-q")
	if origin != "" {
		run("remote", "add", "origin", origin)
	}
	return dir
}
