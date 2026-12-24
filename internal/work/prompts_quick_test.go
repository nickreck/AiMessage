package work

import (
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/store"
)

func TestQuickPromptForOneProjectIsTheQuickPrompt(t *testing.T) {
	sess := store.Session{Repo: "app", Worktree: "/w/app/agent-x", Branch: "agent/x"}
	if got := QuickPromptFor(sess); got != QuickPrompt() {
		t.Fatalf("a session in one project must get the quick prompt unchanged, got:\n%s", got)
	}
}

func TestQuickPromptForSeveralProjectsNamesEachFolderAndAsksForAPREach(t *testing.T) {
	sess := store.Session{Repo: "app", Worktree: "/w/app/agent-x", Branch: "agent/x",
		ExtraWorktrees: []store.SessionWorktree{{Repo: "mobile", Worktree: "/w/mobile/agent-x", Branch: "agent/x"}}}
	got := QuickPromptFor(sess)
	if !strings.HasPrefix(got, QuickPrompt()) {
		t.Fatal("the quick prompt must come first")
	}
	for _, want := range []string{
		"- app: /w/app/agent-x, branch agent/x (your working directory)",
		"- mobile: /w/mobile/agent-x, branch agent/x",
		"open one draft pull request from that folder",
		"link the other projects' pull requests",
		"say which merges first",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("prompt lacks %q:\n%s", want, got)
		}
	}
}
