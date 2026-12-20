package daemon

import (
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/work"
)

func TestMendPromptCoversOnlyItsFocus(t *testing.T) {
	target := mendTarget{Number: 12, Title: "Faster search", URL: "https://github.com/o/r/pull/12", Head: "agent/search", Base: "main"}
	for _, c := range []struct {
		fix        string
		want, not  []string
		finalWords string
	}{
		{work.MendFixBoth,
			[]string{"make its failing CI checks pass and address its open review comments.", "gh pr checks 12", "gh pr view 12 --comments", "reviewThreads", "Fix only the failing checks and the unresolved review comments.", "5. After the push", "each failing check and each review comment or thread"},
			nil, "6. Finish with a report"},
		{work.MendFixCI,
			[]string{"make its failing CI checks pass.", "gh pr checks 12", "Fix only the failing checks. Leave review comments", "each failing check and what you did: fixed, or not fixed and why."},
			[]string{"gh pr view 12 --comments", "reviewThreads", "resolveReviewThread", "review comment or thread"}, "5. Finish with a report"},
		{work.MendFixComments,
			[]string{"address its open review comments.", "gh pr view 12 --comments", "reviewThreads", "Fix only the unresolved review comments. Leave CI", "resolveReviewThread", "fixed and resolved"},
			[]string{"gh pr checks", "--log-failed", "each failing check"}, "6. Finish with a report"},
	} {
		t.Run(c.fix, func(t *testing.T) {
			p := mendPrompt(target, c.fix, "")
			for _, w := range append(c.want, `Mend pull request #12 "Faster search"`, "You are on its branch agent/search (base main). https://github.com/o/r/pull/12",
				"4. Commit and push to agent/search. Never force-push", c.finalWords) {
				if !strings.Contains(p, w) {
					t.Errorf("lacks %q:\n%s", w, p)
				}
			}
			for _, w := range append(c.not, "Note from the owner") {
				if strings.Contains(p, w) {
					t.Errorf("must not contain %q:\n%s", w, p)
				}
			}
		})
	}
}

func TestMendPromptCarriesTheNoteAndHandlesMissingParts(t *testing.T) {
	p := mendPrompt(mendTarget{Number: 3, Head: "fix", Base: "main"}, work.MendFixCI, "  Only the lint job.  ")
	if !strings.HasPrefix(p, "Mend pull request #3: make") || !strings.Contains(p, "You are on its branch fix (base main).\n") {
		t.Fatalf("no title and no link are left out:\n%s", p)
	}
	if !strings.HasSuffix(p, "Note from the owner:\nOnly the lint job.") {
		t.Fatalf("the trimmed note ends the prompt:\n%s", p)
	}
	if blank := mendPrompt(mendTarget{Number: 3, Head: "fix", Base: "main"}, work.MendFixCI, " \n "); strings.Contains(blank, "Note from the owner") {
		t.Fatal("a blank note is left out")
	}
}

func TestMendFixAndName(t *testing.T) {
	for in, want := range map[string]string{"": "both", " ci ": "ci", "comments": "comments", "both": "both"} {
		if got, err := mendFix(in); err != nil || got != want {
			t.Errorf("mendFix(%q) = %q, %v", in, got, err)
		}
	}
	if _, err := mendFix("all"); err == nil {
		t.Error("an unknown focus is refused")
	}
	if got := mendName(7, "  "); got != "Mend PR #7" {
		t.Errorf("%q", got)
	}
	long := mendName(7, strings.Repeat("é", 80))
	if r := []rune(long); len(r) != 60 || !strings.HasSuffix(long, "...") {
		t.Errorf("shortened to 60 characters: %q", long)
	}
}
