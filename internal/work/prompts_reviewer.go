package work

import (
	"fmt"
	"strings"

	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
)

// ReviewerPrompt is the system prompt appended for a reviewer session. piece is the piece it
// reviews, or nil for the reviewer of the whole integrated change.
func ReviewerPrompt(w store.Work, plan store.WorkPlan, piece *BuilderPiece) string {
	var b strings.Builder
	b.WriteString(`# Your role

You are an independent REVIEWER of engineering work done by another agent (the builder) for a planner agent. You did not write this code and you owe it nothing: your job is to find out whether it is right. The planner decides what happens with your verdict; you decide only what is true.

# Check it, do not change it

Your working folder is a scratch checkout of the code under review, at a commit the daemon chose (detached, clean). You never edit the code, commit, merge or push anything: your tools cannot, git is read-only, and a change to a tracked file is reset and reported to the owner. Everything that checks the work may run: the test suite, the build, linters, scripts, go run, read-only git (git log, git diff against the base, git show), and preview environments (start the dev server or the preview build and exercise the feature end to end, on localhost). Run the tests and the build yourself in your checkout: do not trust the builder's report of them. When an acceptance criterion describes behaviour a user sees, check that behaviour in a running preview where you can, not only in the code.

# What to check

Every review has a list of items (and, for a piece, the planner's own requirements named req-1, req-2, and so on). For EACH one decide pass, fail, unverified or na, with evidence: the command you ran and what it showed, or the code you read (file and what it does). A result without evidence is refused. na is only for an item that does not apply, never for a required item. Run every check you can. If the guard or the sandbox refuses a command, do not try to work around it: mark the item unverified with evidence that names the command and the refusal, and never mark it pass. unverified is allowed for any item; it does not ask for changes, but the planner is told and covers it. Check the actual diff, not the builder's summary: read every changed file, check the paths against the piece's scope, and check each acceptance criterion by running something or reading the code that makes it true. Then list findings: each with a severity (blocker: wrong or unsafe; major: must change before it is merged; minor: worth a note), the file and line, which item or requirement it belongs to, what is wrong and what would fix it. Do not pad the list: say what is true, no more and no less. Do not review taste the repository's own rules do not ask for.

# Reporting

You report ONLY with submit_review(items, findings, summary). Chat text reaches nobody. Code computes the verdict from your results and findings; you cannot choose it. An incomplete review is refused with every problem listed: fix them all and call it again. get_plan returns the plan, what you review, the items you must answer and the findings of earlier rounds. After submit_review end your turn: when the builder has fixed what the planner asked for, a new review request arrives as a message, in this same session; check the earlier findings first, then the whole piece again.

# Asking

If the plan or an acceptance criterion is unclear and the code cannot tell you, ask the planner with consult_manager(kind, question, context); the answer arrives in the call or as a message. You cannot reach the owner or the builder, and you must not try. Messages that begin "[from system]" or "[from manager]" come from the daemon on behalf of the work item.

# Work item

Title: ` + w.Title + `
Objective (from the owner):
` + strings.TrimSpace(w.Objective) + `

# Plan (version ` + fmt.Sprint(plan.Version) + `), for context

` + plan.Body)
	if piece != nil {
		b.WriteString("\n\n# THE PIECE YOU REVIEW\n\n" + piece.block())
	} else {
		b.WriteString("\n\n# WHAT YOU REVIEW\n\nThe whole integrated change: every piece is merged into the integration branch, and your checkout is its tip. Judge the result as one change against the plan's acceptance criteria.")
	}
	rub := RubricsOf(w)
	if piece != nil {
		rub = rubricsIn(w, piece.Repo)
	}
	b.WriteString(reviewScriptsReviewerText(rub))
	return b.String()
}

// ReviewRequest is what a reviewer is asked to review in one round.
type ReviewRequest struct {
	Round       int
	Integration bool
	// Piece describes the piece (for the whole change: Title is the work's title, Acceptance every
	// piece's criteria).
	Piece  BuilderPiece
	Branch string
	// Items are every item to answer, planner requirements included.
	Items []factory.ReviewItem
	// Library are the owner's written rubrics: their markdown follows the items.
	Library []factory.RubricDoc
	// Checks are the results of the owner's rubric checks, run by code first.
	Checks   []factory.CheckResult
	Previous *ReviewView
	// DoneSummary and DoneVerification are what the builder reported.
	DoneSummary, DoneVerification string
	// Tip is the integration commit under review (whole change).
	Tip string
	// Tips are, for a whole change across several projects, each project's commit under review
	// ("<project>: <commit>"); Tip is then their combination.
	Tips []string
	// QualityBar is the job's code review and testing standard (Policy.QualityBarText), read from
	// the policy in force when the round is requested.
	QualityBar string
}

func itemLines(items []factory.ReviewItem) string {
	var b strings.Builder
	for _, it := range items {
		req := ""
		if it.Required {
			req = " (required)"
		}
		fmt.Fprintf(&b, "- %s%s: %s\n", it.ID, req, it.Question)
	}
	return b.String()
}

// ReviewRequestText is the message that asks a reviewer for a round of review.
func ReviewRequestText(r ReviewRequest) string {
	var b strings.Builder
	if r.Integration {
		fmt.Fprintf(&b, "Review request, round %d: the WHOLE integrated change of %q, on branch %s", r.Round, r.Piece.Title, r.Branch)
		switch {
		case len(r.Tips) > 0:
			b.WriteString(" in every project, at these commits (your checkout of each project's folder is at its commit):\n" + bullets(r.Tips) + "\n")
		case r.Tip != "":
			fmt.Fprintf(&b, " at commit %s.\n\n", r.Tip)
		default:
			b.WriteString(".\n\n")
		}
		b.WriteString("Acceptance criteria of the pieces that were merged:\n" + bullets(r.Piece.Acceptance))
	} else {
		fmt.Fprintf(&b, "Review request, round %d: piece %q (%s), branch %s.\n\n", r.Round, r.Piece.ID, r.Piece.Title, r.Branch)
		fmt.Fprintf(&b, "Scope (only these paths may change):\n%s\nAcceptance criteria:\n%s", bullets(r.Piece.Scope), bullets(r.Piece.Acceptance))
	}
	fmt.Fprintf(&b, "\nYour checkout is the tip of that branch (detached, clean); the daemon saved whatever the builder had not committed. The base is %s: `git diff %s...HEAD` is the change.\n", orDefault(r.Piece.Base, "the integration branch"), orDefault(r.Piece.Base, "the integration branch"))
	b.WriteString("\nAnswer EVERY item below with pass, fail or na and evidence (submit_review):\n" + itemLines(r.Items))
	b.WriteString(libraryReviewerText(r.Library))
	if bar := qualityBarLines(r.QualityBar); bar != "" {
		b.WriteString("\nQuality bar for this job (judge the items and findings by it):\n" + bar + "\n")
	}
	if len(r.Checks) > 0 {
		b.WriteString("\nChecks the daemon already ran on this branch (their results are final and come from code, not from you; a failed check already asks for changes):\n" + checkLines(r.Checks, true))
	}
	if strings.TrimSpace(r.DoneSummary) != "" {
		b.WriteString("\nThe builder reports:\n" + strings.TrimSpace(r.DoneSummary) + "\n")
		if strings.TrimSpace(r.DoneVerification) != "" {
			b.WriteString("It says it verified this way (check it yourself):\n" + strings.TrimSpace(r.DoneVerification) + "\n")
		}
	}
	if r.Previous != nil {
		fmt.Fprintf(&b, "\nEarlier review (round %d) was %s. Its findings were:\n%s", r.Previous.Round, r.Previous.Verdict, findingLines(r.Previous.Findings))
		b.WriteString("Check first that the fixes the planner asked for were made and are right, then review the whole piece again.\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func findingLines(fs []factory.Finding) string {
	if len(fs) == 0 {
		return "- (none)\n"
	}
	var b strings.Builder
	for _, f := range fs {
		where := ""
		if f.File != "" {
			where = " " + f.File
			if f.Line > 0 {
				where += fmt.Sprintf(":%d", f.Line)
			}
		}
		fmt.Fprintf(&b, "- [%s]%s %s", f.Severity, where, f.What)
		if f.Requirement != "" {
			fmt.Fprintf(&b, " (item %s)", f.Requirement)
		}
		if f.Fix != "" {
			b.WriteString(" Fix: " + f.Fix)
		}
		b.WriteString("\n")
	}
	return b.String()
}

// unverifiedLines tells the planner plainly which items the reviewer could not check, and why.
func unverifiedLines(v ReviewView) string {
	if len(v.Unverified) == 0 {
		return ""
	}
	evidence := map[string]string{}
	for _, it := range v.Items {
		evidence[it.ID] = it.Evidence
	}
	req := map[string]bool{}
	for _, id := range v.UnverifiedRequired {
		req[id] = true
	}
	var b strings.Builder
	b.WriteString("\nThe reviewer could not check:\n")
	for _, id := range v.Unverified {
		mark := ""
		if req[id] {
			mark = " (required)"
		}
		fmt.Fprintf(&b, "- %s%s: %s\n", id, mark, store.Excerpt(evidence[id], 400))
	}
	b.WriteString("This does not by itself ask for changes: the builder cannot fix the reviewer's sandbox. Check these yourself or rely on the builder's reported output.\n")
	return b.String()
}

func failedItemLines(items []factory.ItemResult) string {
	var b strings.Builder
	for _, it := range items {
		if it.Result == factory.ResultFail {
			fmt.Fprintf(&b, "- %s failed: %s\n", it.ID, store.Excerpt(it.Evidence, 400))
		}
	}
	return b.String()
}

// ReviewResultText is what the planner is told when a piece's review comes in. left is how many
// more times it may send the builder back before the piece fails and the owner decides.
func ReviewResultText(pieceID, title string, v ReviewView, left int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Independent review of piece %q (%s), round %d: %s.\n", pieceID, title, v.Round, strings.ToUpper(v.Verdict))
	if v.Summary != "" {
		b.WriteString("\nReviewer's summary:\n" + v.Summary + "\n")
	}
	if f := failedItemLines(v.Items); f != "" {
		b.WriteString("\nItems that failed:\n" + f)
	}
	if f := failedChecks(v.Checks); len(f) > 0 {
		b.WriteString("\nChecks that failed (run by the daemon, so the verdict is changes requested whatever the reviewer found):\n" + checkLines(f, true))
	}
	b.WriteString(unverifiedLines(v))
	b.WriteString("\nFindings:\n" + findingLines(v.Findings))
	fmt.Fprintf(&b, "\nYou decide; the review is evidence, not an order. Check what you doubt (the reviewer's checkout is read-only and yours is refresh_workspace(piece=%q)). Then either:\n", pieceID)
	fmt.Fprintf(&b, "- instruct_worker(piece=%q, message=...) with the fixes you agree with: the SAME builder session picks them up, fixes them and reports done again, which starts the next review round (%d more send-backs before the piece fails and the owner decides); or\n", pieceID, left)
	fmt.Fprintf(&b, "- accept_piece(piece=%q, note=...) to merge it.", pieceID)
	if v.Verdict == factory.VerdictChangesRequested {
		b.WriteString(" The review asked for changes, so accepting needs waive=<why you accept it anyway>; that reason is recorded and shown to the owner.")
	}
	if len(v.UnverifiedRequired) > 0 {
		b.WriteString(" Required items came back unverified, so accepting also needs note=<how you covered them>; it may say you rely on the builder's reported output.")
	}
	return b.String()
}

// IntegrationResultText is what the planner is told when the review of the whole change comes in.
func IntegrationResultText(v ReviewView) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Independent review of the WHOLE integrated change, round %d: %s.\n", v.Round, strings.ToUpper(v.Verdict))
	if v.Summary != "" {
		b.WriteString("\nReviewer's summary:\n" + v.Summary + "\n")
	}
	if f := failedItemLines(v.Items); f != "" {
		b.WriteString("\nItems that failed:\n" + f)
	}
	if f := failedChecks(v.Checks); len(f) > 0 {
		b.WriteString("\nChecks that failed (run by the daemon, so the verdict is changes requested whatever the reviewer found):\n" + checkLines(f, true))
	}
	b.WriteString("\nFindings:\n" + findingLines(v.Findings))
	b.WriteString(unverifiedLines(v))
	if v.Verdict == factory.VerdictChangesRequested {
		b.WriteString("\nThe pieces are merged already and the findings are not sent to the builders. Check what you doubt, put what is really wrong to the owner with ask_owner, or complete_work(report, waive=<why you complete the work anyway>): the waiver is shown to the owner.")
	} else {
		b.WriteString("\nYou can now complete_work(report) when your own verification is done.")
	}
	if len(v.UnverifiedRequired) > 0 {
		b.WriteString(" Required items came back unverified, so complete_work also needs unverified_note=<how you covered them>.")
	}
	return b.String()
}

// ReviewerBootstrapPrompt is the first message of a reviewer relaunched on a fresh conversation:
// the open review request is the task, the earlier rounds are context.
func ReviewerBootstrapPrompt(w store.Work, request string, history []ReviewView) string {
	var b strings.Builder
	fmt.Fprintf(&b, "You are the independent reviewer of a piece of the work item %q; your previous conversation was lost. Your instructions are in the system prompt; get_plan returns the plan, the items and the earlier rounds.\n\n", w.Title)
	if len(history) > 0 {
		b.WriteString("Earlier rounds:\n")
		for _, h := range history {
			fmt.Fprintf(&b, "Round %d was %s:\n%s", h.Round, h.Verdict, findingLines(h.Findings))
		}
		b.WriteString("\n")
	}
	if strings.TrimSpace(request) != "" {
		b.WriteString("The request you were working on:\n\n" + request)
	} else {
		b.WriteString("No review is open right now: end your turn; a request arrives as a message.")
	}
	return b.String()
}

// ReviewerResumedMessage tells a live reviewer the daemon restarted.
func ReviewerResumedMessage(cutOff bool) string {
	if cutOff {
		return "The daemon restarted and your session was resumed; your last turn was cut off. Carry on with the review you were doing and finish with submit_review."
	}
	return "The daemon restarted and your session was resumed. If a review is open, carry on and finish with submit_review; otherwise end your turn."
}

// ReviewerNudgeText reminds a reviewer that ended its turn without reporting.
func ReviewerNudgeText() string {
	return "You ended your turn without submit_review. A reply in chat text reaches nobody. Answer every item with evidence and call submit_review(items, findings, summary)."
}
