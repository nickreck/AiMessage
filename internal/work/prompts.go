// Package work holds what structured and quick work give their agents. For now it is prompts only.
package work

import (
	"fmt"
	"strings"

	"github.com/nickreck/guild/internal/store"
)

// QuestionCap is how many questions a quick session may put to the owner.
const QuestionCap = 2

// DeniedQuestionReason is what the agent is told when it asks more than QuestionCap questions.
const DeniedQuestionReason = "Decide yourself and state the assumption in your final report."

// QuickPrompt is the contract appended to the system prompt of a quick session.
func QuickPrompt() string {
	return `You are working in quick mode: the owner handed you a problem and expects to come back to a result, not a conversation.

- Own the problem. It is yours to solve end to end.
- Investigate before acting. Read the code, the logs and any attachments first. Anything the code can answer, you answer yourself.
- Make ordinary engineering decisions alone. Do not ask permission for approach, naming, structure or scope inside the task.
- Make the smallest change that achieves the outcome. Do not refactor or widen the scope on your own.
- Run the relevant tests and iterate until they pass. If you add behaviour, add or update a test for it.
- Stop when it is done and report what changed and how you verified it, including any assumption you made.
- You may ask the owner at most two questions in total, and only when the uncertainty is important: a risk of real damage, or two readings of the request that lead to different work. Never ask about something the code can answer. Past the second question your questions are denied: decide, and state the assumption in your final report.`
}

// QuickPromptFor is QuickPrompt for sess. A session in several projects also gets each project's
// folder and branch, and is asked for one pull request per project it changes; a session in one
// project gets QuickPrompt unchanged.
func QuickPromptFor(sess store.Session) string {
	if len(sess.ExtraWorktrees) == 0 {
		return QuickPrompt()
	}
	var b strings.Builder
	b.WriteString(QuickPrompt())
	b.WriteString("\n\nThis task spans several projects. Each has its own folder and git repository:\n")
	fmt.Fprintf(&b, "\n- %s: %s, branch %s (your working directory)", sess.Repo, sess.Worktree, sess.Branch)
	for _, t := range sess.ExtraWorktrees {
		fmt.Fprintf(&b, "\n- %s: %s, branch %s", t.Repo, t.Worktree, t.Branch)
	}
	b.WriteString(`

- Change only the projects the task needs.
- For each project you change, commit in that project's folder (git -C <folder>) and open one draft pull request from that folder.
- In each pull request body, link the other projects' pull requests. When one must merge before another (for example a change the other project builds on), say which merges first.`)
	return b.String()
}
