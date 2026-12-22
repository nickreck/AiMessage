package work

import "github.com/nickreck/guild/internal/store"

// BuilderSpec is what the daemon needs to create the builder session of a piece.
type BuilderSpec struct {
	Piece     string
	SessionID string
	Name      string
	Model     string
	Effort    string
	// Kickoff is the builder's first message.
	Kickoff string
	// Base is the branch a new piece branch is cut from: the integration branch, at its tip now,
	// so the builder sees every dependency already merged.
	Base string
	// Branch is an existing piece branch to continue on (an escalated or retried piece); empty
	// starts a new branch from Base.
	Branch string
	// Skills are exactly the skills the piece lists (all allowed for the project): the builder gets
	// these and no others. They are kept on an escalation or a retry.
	Skills []string
}

// ReviewerSpec is what the daemon needs to create the reviewer session of a piece, or of the whole
// change (Piece empty): a read-only chat session whose scratch checkout holds Ref.
type ReviewerSpec struct {
	Piece     string
	SessionID string
	Name      string
	Model     string
	Effort    string
	// Kickoff is the reviewer's first message: the review request.
	Kickoff string
	// Ref is the branch whose tip the scratch checkout starts at: the piece branch, or the
	// integration branch.
	Ref string
	// Skills are the read-only skills among the piece's own; none for the whole-change reviewer.
	Skills []string
}

// MergeOutcome is what merging a piece's branch into the integration branch did.
type MergeOutcome struct {
	// SHA is the merge commit.
	SHA string
	// Already means the branch was part of the integration branch before this attempt.
	Already bool
	// Conflict means the merge conflicted in Files; it was aborted and the worktree is clean.
	Conflict bool
	Files    []string
	// Reset says what was found dirty in the integration worktree and discarded.
	Reset string
}

// PRRequest is the draft pull request to open for a completed work item: the branch to push, from
// the worktree that holds it, and what the pull request says.
type PRRequest struct {
	// Dir is the worktree the branch is checked out in.
	Dir    string
	Branch string
	Title  string
	Body   string
	// Labels are added once the pull request exists; none when empty.
	Labels []string
}

// PRUpdate is a tweak round to push to the work item's open pull request: the branch to push, from
// the worktree that holds it, and what the pull request says now.
type PRUpdate struct {
	// Dir is the worktree the branch is checked out in.
	Dir    string
	Branch string
	Number int
	Body   string
	// Labels are added to the ones the pull request has; none when empty.
	Labels []string
}

// PR is a pull request the daemon opened (or adopted: one an earlier attempt opened).
type PR struct {
	URL    string
	Number int
	Title  string
	State  string
	// LabelError says why the labels could not be added; the pull request stays open regardless.
	LabelError string
}

// GraphAgents is what the orchestrator does for work items with a plan graph. The daemon
// implements it with git and the session manager; tests use a fake.
type GraphAgents interface {
	// PrepareIntegration makes the integration branch and its worktree, and is idempotent. It
	// returns the worktree.
	PrepareIntegration(w store.Work, branch string) (worktree string, err error)
	// StartBuilder creates a builder session for a piece in its own worktree.
	StartBuilder(w store.Work, spec BuilderSpec) (worktree, branch string, err error)
	// SessionPlace is where a builder session actually lives (its worktree and branch), read from the
	// session's own record; ok is false when the session has none. It lets the orchestrator record a
	// builder that was created but whose record the daemon did not get to write.
	SessionPlace(sessionID string) (worktree, branch string, ok bool)
	// IsAncestor reports whether a merge commit is part of the integration branch. An error means it
	// could not be told (git failed), which is not an answer.
	IsAncestor(w store.Work, sha string) (bool, error)
	// StartReviewer creates a reviewer session: read-only, in a scratch checkout at spec.Ref, with the
	// work server for the reviewer role. It returns the checkout.
	StartReviewer(w store.Work, spec ReviewerSpec) (worktree string, err error)
	// RefreshReviewer checks ref (a branch or commit) out into the reviewer's scratch checkout,
	// detached and clean, and returns the commit.
	RefreshReviewer(sessionID, ref string) (sha string, err error)
	// MergePiece merges the piece's branch into the integration branch, in the integration
	// worktree. It never leaves that worktree dirty.
	MergePiece(w store.Work, p store.WorkPiece, message string) (MergeOutcome, error)
	// BranchSummary describes what a piece branch holds (log and diff stat against the integration
	// branch), for a bootstrap.
	BranchSummary(w store.Work, branch string) string
	// Salvage commits what a builder left uncommitted, so its worktree can be removed and the
	// branch continued by another builder. It returns a note ("" when there was nothing).
	Salvage(sessionID string) (string, error)
	// OpenPR pushes req.Branch from req.Dir and opens one draft pull request for it, or adopts the
	// open one an earlier attempt made, then adds req.Labels. It never rewrites or force-pushes.
	OpenPR(w store.Work, req PRRequest) (PR, error)
	// SyncIntegration fetches origin and fast-forwards the integration branch, in its worktree, to
	// origin's copy when that is ahead (a Mend run or the owner pushed to the pull request). It returns
	// the branch's commit. A branch that diverged from origin is an error: nothing is reset or forced.
	SyncIntegration(w store.Work) (sha string, err error)
	// UpdatePR pushes req.Branch from req.Dir to its open pull request without force, rewrites the
	// pull request's body and adds req.Labels.
	UpdatePR(w store.Work, req PRUpdate) error
	// RemoveIntegration removes the integration worktree (never the branch).
	RemoveIntegration(w store.Work) error
	// PieceCosts is what each piece's builder sessions cost, in micro-dollars by piece id.
	PieceCosts(w store.Work) map[string]int64
}
