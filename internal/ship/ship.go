// Package ship commits, pushes, and opens or merges a pull request.
package ship

import (
	"fmt"
	"strings"

	"github.com/nickreck/aimessage/internal/github"
	"github.com/nickreck/aimessage/internal/gitx"
	"github.com/nickreck/aimessage/internal/headless"
)

// Text is a proposed commit message and pull request description.
type Text struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}

// ResolveBase picks the pull request base branch: an explicit request, the
// session's own base branch, the repo's default branch from origin/HEAD or
// GitHub, and finally whatever git guesses.
func ResolveBase(dir, requested, sessionBase string) string {
	for _, b := range []string{requested, sessionBase, gitx.OriginHead(dir)} {
		if b = strings.TrimSpace(b); b != "" {
			return b
		}
	}
	if b := github.DefaultBranch(dir); b != "" {
		return b
	}
	return gitx.DefaultBranch(dir)
}

// DraftText proposes a title and body. With useAgent the session's agent
// writes them from the diff; without, or when the agent fails, the title comes
// from the commits ahead of base (or the diff when there are none).
func DraftText(tool, bin, dir, base string, useAgent bool) (Text, error) {
	diff, err := gitx.Diff(dir, 12000)
	if err != nil {
		return Text{}, err
	}
	fallback := Text{Title: "Update", Body: diff}
	if line := firstLine(diff); line != "" {
		fallback.Title = trimTitle(line)
	}
	if subjects := gitx.Subjects(dir, base); len(subjects) > 0 {
		fallback.Title = trimTitle(subjects[0])
		fallback.Body = "- " + strings.Join(subjects, "\n- ")
	}
	if !useAgent || bin == "" || diff == "" {
		return fallback, nil
	}
	prompt := "Write a pull request title and body for this diff. Reply with the title on the first line and the body after a blank line. No preamble.\n\n" + diff
	out, err := headless.Run(tool, bin, prompt, 0)
	if err != nil || strings.TrimSpace(out) == "" {
		return fallback, nil
	}
	title, body := splitTitle(out)
	if title == "" {
		return fallback, nil
	}
	return Text{Title: trimTitle(title), Body: body}, nil
}

func firstLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "diff ") && !strings.HasPrefix(line, "+++") && !strings.HasPrefix(line, "---") && !strings.HasPrefix(line, "@@") {
			return line
		}
	}
	return ""
}

func trimTitle(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 72 {
		s = s[:72]
	}
	return s
}

func splitTitle(s string) (string, string) {
	s = strings.TrimSpace(s)
	if i := strings.Index(s, "\n"); i >= 0 {
		return strings.TrimSpace(s[:i]), strings.TrimSpace(s[i+1:])
	}
	return s, ""
}

// Request is a ship action. Empty commit message skips the commit.
type Request struct {
	Commit  bool   `json:"commit"`
	Message string `json:"message"`
	Push    bool   `json:"push"`
	OpenPR  bool   `json:"open_pr"`
	Title   string `json:"title"`
	Body    string `json:"body"`
	Base    string `json:"base"`
	// Draft opens the pull request as a draft.
	Draft bool `json:"draft,omitempty"`
}

// Result is what shipping changed.
type Result struct {
	Committed bool      `json:"committed"`
	Pushed    bool      `json:"pushed"`
	PR        github.PR `json:"pr"`
}

// Run performs the requested git and GitHub steps in order.
func Run(dir, branch string, req Request) (Result, error) {
	var res Result
	if req.Commit {
		if strings.TrimSpace(req.Message) == "" {
			return res, fmt.Errorf("commit message is required")
		}
		if err := gitx.Commit(dir, req.Message); err != nil {
			return res, err
		}
		res.Committed = true
	}
	if req.Push {
		if err := gitx.Push(dir, branch); err != nil {
			return res, err
		}
		res.Pushed = true
	}
	if req.OpenPR {
		base := ResolveBase(dir, req.Base, "")
		title := req.Title
		if title == "" {
			title = req.Message
		}
		if title == "" {
			title = branch
		}
		pr, err := github.CreateDraft(dir, base, title, req.Body, req.Draft)
		if err != nil {
			return res, err
		}
		pr.Head = branch
		pr.Base = base
		res.PR = pr
	}
	return res, nil
}
