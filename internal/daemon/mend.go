package daemon

import (
	"fmt"
	"strings"

	"github.com/nickreck/guild/internal/work"
)

// Mend is a quick session on a pull request's head branch that fixes its failing checks, its review
// comments or both. The standalone "Mend a PR" panel and a commission's pull request start one through
// the same prompt.

// mendTarget is the pull request a Mend run works on.
type mendTarget struct {
	Number int
	Title  string
	URL    string
	Head   string
	Base   string
}

// mendFix checks a requested focus: "" means both.
func mendFix(fix string) (string, error) {
	switch fix = strings.TrimSpace(fix); fix {
	case "":
		return work.MendFixBoth, nil
	case work.MendFixBoth, work.MendFixCI, work.MendFixComments:
		return fix, nil
	}
	return "", fmt.Errorf("fix must be %s, %s or %s", work.MendFixBoth, work.MendFixCI, work.MendFixComments)
}

// mendName is the session's name: "Mend PR #N: title", shortened like a fast start's title.
func mendName(number int, title string) string {
	name := fmt.Sprintf("Mend PR #%d", number)
	if t := strings.TrimSpace(title); t != "" {
		name += ": " + t
	}
	if r := []rune(name); len(r) > 60 {
		name = string(r[:57]) + "..."
	}
	return name
}

// mendPrompt is what the Mend agent works from. Only the steps the focus covers are in it; a blank note
// is left out.
func mendPrompt(t mendTarget, fix, note string) string {
	ci, comments := fix != work.MendFixComments, fix != work.MendFixCI
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }

	named := ""
	if title := strings.TrimSpace(t.Title); title != "" {
		named = fmt.Sprintf(` "%s"`, title)
	}
	what := "make its failing CI checks pass and address its open review comments"
	switch fix {
	case work.MendFixCI:
		what = "make its failing CI checks pass"
	case work.MendFixComments:
		what = "address its open review comments"
	}
	line("Mend pull request #%d%s: %s.", t.Number, named, what)
	line("")
	place := fmt.Sprintf("You are on its branch %s (base %s).", t.Head, t.Base)
	if t.URL != "" {
		place += " " + t.URL
	}
	line("%s", place)
	line("")
	line("1. Read the current state yourself:")
	if ci {
		line("   - `gh pr checks %d` for the checks, and `gh run view <run-id> --log-failed` for the logs of each failing run.", t.Number)
	}
	if comments {
		line("   - `gh pr view %d --comments` for the conversation.", t.Number)
		line("   - The unresolved review threads with their ids: `gh api graphql` on pullRequest(number: %d).reviewThreads (id, isResolved, comments { body path line author { login } }).", t.Number)
	}
	switch fix {
	case work.MendFixCI:
		line("2. Fix only the failing checks. Leave review comments and everything else as they are.")
	case work.MendFixComments:
		line("2. Fix only the unresolved review comments. Leave CI and everything else as they are.")
	default:
		line("2. Fix only the failing checks and the unresolved review comments. Leave everything else as it is.")
	}
	line("3. Run the relevant tests until they pass.")
	line("4. Commit and push to %s. Never force-push, never open a new pull request, never merge, and never change the base branch.", t.Head)
	step := 5
	if comments {
		line("%d. After the push, for each review thread you actually fixed: reply on that thread in one or two lines saying what changed and the commit sha (`gh api graphql` addPullRequestReviewThreadReply, or the REST replies endpoint), then resolve it (resolveReviewThread). Don't reply to or resolve threads you didn't fix or disagree with. Don't post a general comment on the pull request.", step)
		step++
	}
	var items []string
	if ci {
		items = append(items, "each failing check")
	}
	if comments {
		items = append(items, "each review comment or thread")
	}
	done := "fixed"
	if comments {
		done = "fixed and resolved"
	}
	line("%d. Finish with a report listing %s and what you did: %s, or not fixed and why.", step, strings.Join(items, " and "), done)
	if n := strings.TrimSpace(note); n != "" {
		line("")
		line("Note from the owner:")
		line("%s", n)
	}
	return strings.TrimRight(b.String(), "\n")
}
