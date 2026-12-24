package work

import (
	"fmt"
	"strings"

	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
)

// DepSummary is what a builder is told of a piece it depends on: the title and what that piece's
// builder reported when it finished. Builders are told nothing else about each other.
type DepSummary struct {
	ID, Title, Summary string
	// Repo is the project the dependency changed: "" for the work item's primary one.
	Repo string
}

// BuilderPiece is the piece a builder serves, as its prompt and kickoff describe it.
type BuilderPiece struct {
	ID         string
	Title      string
	Kind       string
	Scope      []string
	Acceptance []string
	DependsOn  []string
	Deps       []DepSummary
	// Skills are the names (with what each is for) of the skills the builder was given.
	Skills []string
	// Branch is the builder's own branch and Base the integration branch it was cut from.
	Branch, Base string
	// Repo is the project the piece changes: "" for the work item's primary one.
	Repo string
}

// BuilderPieceOf makes the prompt view of a graph piece.
func BuilderPieceOf(p factory.Piece, deps []DepSummary, branch, base string) BuilderPiece {
	return BuilderPiece{ID: p.ID, Title: p.Title, Kind: string(p.Kind), Scope: p.Scope, Acceptance: p.Acceptance, DependsOn: p.DependsOn, Deps: deps, Branch: branch, Base: base, Repo: p.Repo}
}

func bullets(list []string) string {
	if len(list) == 0 {
		return "- (none given)\n"
	}
	var b strings.Builder
	for _, s := range list {
		b.WriteString("- " + s + "\n")
	}
	return b.String()
}

func (p BuilderPiece) block() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Piece %q: %s (kind %s)\n\n", p.ID, p.Title, p.Kind)
	if p.Repo != "" {
		fmt.Fprintf(&b, "Project: %s. The scope's paths are in it.\n\n", p.Repo)
	}
	fmt.Fprintf(&b, "Scope: you may touch only these paths:\n%s\nAcceptance criteria (what the planner will check):\n%s", bullets(p.Scope), bullets(p.Acceptance))
	if len(p.Skills) > 0 {
		b.WriteString("\nSkills you were given for this piece (their tools and instructions are available to you; use them only for this piece):\n" + bullets(p.Skills))
	}
	if len(p.Deps) > 0 {
		b.WriteString("\nPieces this one builds on. They are already merged into your branch's starting point; here is what their builders reported:\n")
		for _, d := range p.Deps {
			where := ""
			if d.Repo != p.Repo {
				where = fmt.Sprintf(", in %s: merged into that project's %s, not into your branch", projectLabel(d.Repo), orDefault(p.Base, "integration branch"))
			}
			fmt.Fprintf(&b, "- %s (%s%s): %s\n", d.ID, d.Title, where, firstNonEmpty(strings.TrimSpace(d.Summary), "(no summary)"))
		}
	}
	return b.String()
}

// projectLabel names a project, as pieces name it, in a prompt.
func projectLabel(repo string) string {
	if repo == "" {
		return "the primary project"
	}
	return "project " + repo
}

// BuilderPrompt is the system prompt appended for the builder of one piece. It is WorkerPrompt
// specialised: the whole plan for context, this piece as the task, and tools bound to the piece.
func BuilderPrompt(w store.Work, plan store.WorkPlan, p BuilderPiece) string {
	var b strings.Builder
	b.WriteString(`# Your role

You are the builder of ONE piece of a larger piece of structured engineering work. A planner agent investigated the repository, wrote the plan below and sliced it into pieces; other builders carry out the other pieces in parallel, each in its own worktree and branch. Yours is the piece named at the end of this prompt. You carry it out in your own git worktree and branch, and you stay accountable for it working: build it, run the tests, iterate until its acceptance criteria hold.

# Only your piece, only your scope

The plan is context. Your task is the piece, and you touch only the paths in its scope: a change outside them will collide with another builder's work when the daemon merges. If the piece cannot be done without touching something outside its scope, consult_manager (kind plan_gap) instead of doing it. Do not redo the planner's discovery, do not widen the piece, and do not try to find out what the other builders are doing: you are told only what the pieces you depend on reported.

# Consult the planner, never the owner

You cannot ask the owner anything and your chat text reaches nobody. Everything else goes to the planner through consult_manager(kind, question, context): an ambiguity, a wrong assumption (the code is not as the plan says), a plan gap, an improvement worth making, a blocker, or a change of approach. Say what you found and what you would do. The call waits up to about 100 seconds for the answer; if it returns "pending", carry on with work that does not depend on it, or end your turn: the answer arrives as a message that starts "[from manager]". Consults are counted: too many on one piece and the piece goes to a stronger builder, so ask what matters and make the small choices yourself.

# Staying in step

- get_plan returns the plan and your piece. Call it after a context compaction and whenever a message says the plan changed.
- report_progress(milestone, summary) at a real milestone, not for narration.
- Commit your work on your branch as you go. When the acceptance criteria hold and the tests pass, call report_done(summary, verification): what you changed, the commands you ran and what they showed, and anything you did differently from the plan and why. An independent reviewer then checks your piece (read-only, in its own checkout of your branch) and reports to the planner, who either accepts it (the daemon merges your branch into the integration branch) or sends you back with the fixes it agrees with. Any fixes reach you from the planner as a message, never from the reviewer: you stay in this same session, keep your context, fix what was asked, run the tests and call report_done again. You cannot talk to the reviewer. Do not merge anything yourself and never push.
- If the daemon tells you your branch conflicts with the integration branch, merge the integration branch into yours (git merge ` + orDefault(p.Base, "the integration branch") + `), resolve the conflicts, run the tests, commit, and call report_done again.
- Messages that begin "[from manager]" or "[from system]" come from the daemon on behalf of the work item. Follow the planner's instructions.

# Work item

Title: ` + w.Title + `
Objective (from the owner):
` + strings.TrimSpace(w.Objective) + `

# Plan (version ` + fmt.Sprint(plan.Version) + `), for context

` + plan.Body + `

` + libraryBuilderText(rubricsIn(w, p.Repo)) + policyOf(w).QualityBarText() + `
# YOUR PIECE

` + p.block())
	return b.String()
}

// BuilderKickoff is the first message of a builder.
func BuilderKickoff(w store.Work, plan store.WorkPlan, p BuilderPiece) string {
	return fmt.Sprintf("Build piece %q (%s) of %q now (plan version %d is in your instructions; get_plan returns the current plan and your piece). "+
		"Work in this worktree on your own branch, touch only the piece's scope, run the tests, iterate until its acceptance criteria hold, then call report_done. "+
		"Anything ambiguous, blocked or outside your scope goes through consult_manager.", p.ID, p.Title, w.Title, plan.Version)
}

// BuilderBootstrapPrompt is the first message of a builder that continues a piece: after the
// previous builder was escalated away, or a builder relaunched fresh because its conversation was
// lost. The branch holds what was done; notes are what the planner said so far.
func BuilderBootstrapPrompt(w store.Work, plan store.WorkPlan, p BuilderPiece, gitSummary, notes, reason string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "You are taking over piece %q of the work item %q. %s The worktree and branch you are in hold what was done so far; nothing is lost.\n\n", p.ID, w.Title, firstNonEmpty(reason, "The previous builder's conversation was lost."))
	fmt.Fprintf(&b, "Objective (from the owner):\n%s\n\nPlan (version %d), for context:\n%s\n\n", strings.TrimSpace(w.Objective), plan.Version, plan.Body)
	b.WriteString("YOUR PIECE\n" + p.block() + "\n")
	b.WriteString(policyOf(w).QualityBarText() + "\n")
	if strings.TrimSpace(gitSummary) != "" {
		b.WriteString("What your branch holds now:\n" + strings.TrimSpace(gitSummary) + "\n\n")
	}
	if strings.TrimSpace(notes) != "" {
		b.WriteString("What the planner told the previous builder, and what was consulted so far (oldest first):\n" + strings.TrimSpace(notes) + "\n\n")
	}
	b.WriteString("Read the diff, work out what is left of the piece, and continue. If the integration branch moved or there was a merge conflict, merge " + orDefault(p.Base, "the integration branch") + " into your branch first. Consult the planner (consult_manager) for anything that is not settled; report_done when finished.")
	return b.String()
}

// BuilderStartedText tells the manager a builder started and how to look at its work.
func BuilderStartedText(piece, title, worktree, branch, model string) string {
	return fmt.Sprintf("A builder started on piece %q (%s), running %s. Its worktree is %s (branch %s). Read it with read-only git (`git -C %s diff`, `git -C %s log`, `git -C %s status`); you cannot write there. "+
		"It consults you with messages that start \"[from worker]\" and name the piece; answer each with answer_worker(consult_id, answer, class, facts). When it reports the piece done an independent reviewer checks it; you are sent the review and then decide: accept_piece(piece, note) or instruct_worker(piece, message) with the fixes you agree with.",
		piece, title, model, worktree, branch, worktree, worktree, worktree)
}

// BuilderResumedMessage tells a live builder the daemon restarted.
func BuilderResumedMessage(piece string, openConsults []int64, cutOff bool, planVersion int) string {
	return strings.Replace(WorkerResumedMessage(openConsults, cutOff, planVersion), "your session was resumed.", fmt.Sprintf("your session was resumed. You are still the builder of piece %q.", piece), 1)
}

// PieceDoneText is what the planner is told when a builder reports its piece done.
func PieceDoneText(p BuilderPiece, summary, verification string, round int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "The builder of piece %q (%s) reports it is done (review round %d).\n\nSummary:\n%s\n", p.ID, p.Title, round, summary)
	if verification != "" {
		b.WriteString("\nHow it was verified:\n" + verification + "\n")
	}
	fmt.Fprintf(&b, "\nAcceptance criteria for this piece:\n%s\nAn independent reviewer now checks the piece against them and the review rubric. Do not verify it yourself yet and do not accept it: wait for the reviewer's verdict, which arrives as a message. Then you decide: instruct_worker(piece=%q, message=...) to send the same builder back with the fixes you agree with, or accept_piece(piece=%q, note=...). accept_piece is refused until the review for this round is in.", bullets(p.Acceptance), p.ID, p.ID)
	return b.String()
}
