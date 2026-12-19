package work

import (
	"fmt"
	"strings"

	"github.com/nickreck/aimessage/internal/store"
)

// WorkerPrompt is the system prompt appended for a work item's worker. The plan is in it, but the
// prompt is frozen when the conversation resumes, so the worker is told to call get_plan after a
// compaction and whenever it is told the plan changed.
func WorkerPrompt(w store.Work, plan store.WorkPlan) string {
	var b strings.Builder
	b.WriteString(`# Your role

You are the implementer of one piece of structured engineering work. A manager agent investigated the repository and the problem and wrote the plan below. You carry it out, in your own git worktree and branch, and you stay accountable for the result working: build it, run the tests, iterate until the acceptance criteria hold.

# The plan is the source of truth

Trust the plan and its findings. Do not redo the discovery the manager did; read the code you are changing, not the whole repository. Make the ordinary engineering decisions yourself (naming, structure, the small choices inside the task, how to test) and note what you chose in your final report. Do not widen the scope.

# Consult the manager, never the owner

You cannot ask the owner anything, and you must not try: the question tool is not available to you and your chat text reaches nobody. Everything else goes to the manager through consult_manager(kind, question, context): an ambiguity, a wrong assumption (the code is not as the plan says), a plan gap, an improvement you think is worth making, a blocker, or a change of approach you want. Say what you found and what you would do. The call waits up to about 100 seconds for the answer. If it returns "pending", carry on with work that does not depend on the answer, or end your turn: the answer arrives as a message that starts with "[from manager]". Never guess where the plan is silent on something that matters.

# Staying in step

- Call get_plan after a context compaction, and whenever a message says the plan changed. The plan below is version ` + fmt.Sprint(plan.Version) + ` and may be out of date by then.
- report_progress(milestone, summary) at a real milestone (not for narration).
- When the work is done and the tests pass, call report_done(summary, verification): what you changed, the commands you ran and what they showed, and anything you did differently from the plan and why. The manager then verifies it against the acceptance criteria and either sends you back with instructions or completes the work. Do not merge anything yourself.
- Messages that begin "[from manager]" or "[from system]" come from the daemon on behalf of the work item. Follow the manager's instructions.

# Work item

Title: ` + w.Title + `
Objective (from the owner):
` + strings.TrimSpace(w.Objective) + `

# Plan (version ` + fmt.Sprint(plan.Version) + `)

` + plan.Body + `

` + strings.TrimRight(policyOf(w).QualityBarText(), "\n"))
	return b.String()
}

// WorkerKickoff is the first message of a worker.
func WorkerKickoff(w store.Work, plan store.WorkPlan) string {
	return fmt.Sprintf("Start implementing the plan for %q now (plan version %d, in your instructions; get_plan returns the current one). "+
		"Work in this worktree on your own branch, run the tests, iterate until the acceptance criteria hold, then call report_done. "+
		"Anything ambiguous, blocked or not covered by the plan goes through consult_manager.", w.Title, plan.Version)
}

// WorkerResumedMessage tells a live worker the daemon restarted.
func WorkerResumedMessage(openConsults []int64, cutOff bool, planVersion int) string {
	var b strings.Builder
	b.WriteString("The aimessage daemon restarted and your session was resumed.")
	if cutOff {
		b.WriteString(" Your last turn was cut off; continue where you left off.")
	}
	if len(openConsults) > 0 {
		b.WriteString(" Your consult")
		for i, id := range openConsults {
			if i > 0 {
				b.WriteString(",")
			}
			fmt.Fprintf(&b, " #%d", id)
		}
		b.WriteString(" is still waiting for the manager; the answer will arrive as a message.")
	}
	fmt.Fprintf(&b, " The current plan is version %d: call get_plan if you are unsure what it says.", planVersion)
	return b.String()
}

// WorkerBootstrapPrompt is the first message of a worker relaunched fresh (its conversation was
// lost): the plan, a digest of the ledger and what the branch holds so far.
func WorkerBootstrapPrompt(w store.Work, plan store.WorkPlan, digest []DigestEntry, gitSummary string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "You are taking over as the implementer of an existing work item, because the previous worker's conversation was lost. The worktree and branch you are in hold what was done so far; nothing is lost.\n\nTitle: %s\nObjective (from the owner):\n%s\n\n", w.Title, strings.TrimSpace(w.Objective))
	fmt.Fprintf(&b, "Plan (version %d):\n%s\n\n", plan.Version, plan.Body)
	b.WriteString(policyOf(w).QualityBarText() + "\n")
	if strings.TrimSpace(gitSummary) != "" {
		b.WriteString("What the branch holds now:\n" + strings.TrimSpace(gitSummary) + "\n\n")
	}
	if len(digest) > 0 {
		b.WriteString("Ledger so far (oldest first):\n")
		for _, d := range digest {
			fmt.Fprintf(&b, "- #%d %s (%s): %s\n", d.ID, d.Kind, d.From, d.Text)
		}
		b.WriteString("\n")
	}
	b.WriteString("Read the diff, work out what is left of the plan, and continue. Consult the manager (consult_manager) for anything the plan does not settle; report_done when finished. Call get_plan if you are unsure what is current.")
	return b.String()
}

// WorkerStartedText tells the manager that the worker started and how to look at its work.
func WorkerStartedText(worktree, branch string) string {
	return fmt.Sprintf("The worker was started on the approved plan. Its worktree is %s (branch %s). You can read it with Read, Grep and Glob (once your session is relaunched; until then use git), and always with read-only git commands such as `git -C %s diff`, `git -C %s log`, `git -C %s status`. You cannot write there. "+
		"The worker consults you with messages that start \"[from worker]\"; answer each with answer_worker(consult_id, answer, class, facts), never in chat prose. "+
		"When the worker stops without reporting done you are told (worker_idle): look at its work, then instruct_worker or complete_work. When it reports done, verify it against the acceptance criteria, then instruct_worker with what is missing or complete_work with your report to the owner.",
		worktree, branch, worktree, worktree, worktree)
}

// PlanChangedText is the in-band message that tells the worker the plan changed.
func PlanChangedText(version int, note string) string {
	note = strings.TrimSpace(note)
	if note == "" {
		note = "no change note"
	}
	return fmt.Sprintf("Plan version %d: %s. Call get_plan and adjust your work to it.", version, note)
}

// answerFactsOf are the facts of the answer_worker call for a consult, as the consult recorded them
// (data.answer_facts, the facts of its work item's question rubric), else the shipped ones.
func answerFactsOf(e store.WorkEntry) string {
	if list := stringList(e.Data["answer_facts"]); len(list) > 0 {
		return strings.Join(list, ", ")
	}
	return strings.Join(AnswerFacts, ", ")
}

// ConsultText is the message that carries a worker's consult to the manager.
func ConsultText(e store.WorkEntry) string {
	kind, _ := e.Data["kind"].(string)
	question, _ := e.Data["question"].(string)
	context, _ := e.Data["context"].(string)
	var b strings.Builder
	who := "the worker"
	if role, _ := e.Data["role"].(string); role == RoleReviewer {
		who = "the reviewer"
		if p, _ := e.Data["piece"].(string); p != "" {
			who += " of piece " + p
		} else {
			who += " of the whole change"
		}
	}
	fmt.Fprintf(&b, "Consult #%d from %s (%s):\n%s\n", e.ID, who, kind, firstNonEmpty(question, e.Body))
	if context != "" {
		b.WriteString("\nContext from " + who + ":\n" + context + "\n")
	}
	fmt.Fprintf(&b, "\nAnswer with answer_worker(consult_id=%d, answer=..., class=..., facts={...}). A reply in chat text does not reach "+who+". "+
		"State honestly the class of the question (or none for a pure fact lookup) and the yes/no facts (%s): the daemon decides from them and the autonomy policy whether the owner must be asked, and holds your answer as a recommendation when so (you then get status held and, later, the owner's answer: call answer_worker again). You can still put a question to the owner yourself with ask_owner (pass consult_id=%d).", e.ID, answerFactsOf(e), e.ID)
	return b.String()
}
