package work

import (
	"fmt"
	"log/slog"

	"github.com/nickreck/guild/internal/store"
)

// checkInvariants looks for states that the transitions never produce on purpose but that a crash,
// an older release or someone working in git outside the daemon can leave behind, and either puts
// them right or tells the owner once. It reads a few rows per piece and is safe to run every
// reconcile. It is what makes "the ledger, the piece rows and git agree" something the daemon checks.
func (o *Orchestrator) checkInvariants(w store.Work, gx *ExecGraph, st *runState) {
	svc := o.o.Service
	if svc == nil {
		return
	}
	for _, row := range gx.Rows {
		switch row.Status {
		case store.PieceStatusVerifying:
			// The planner decides on a review: if there is none for the round, the reviewer must
			// send it again.
			if row.ReviewRound > 0 && !row.Accepted {
				if reopened, err := svc.ReopenReview(w.ID, row.ID); err != nil {
					slog.Warn("work: reopening a review that was not recorded", "work", w.ID, "piece", row.ID, "err", err)
				} else if reopened {
					st.count(&st.anomalies)
				}
			}
		case store.PieceStatusReviewing:
			if renumbered, err := svc.RenumberCollidedRound(w.ID, row.ID); err != nil {
				slog.Warn("work: renumbering a review round that was reviewed already", "work", w.ID, "piece", row.ID, "err", err)
			} else if renumbered {
				st.count(&st.anomalies)
			}
		case store.PieceStatusMerged:
			o.checkMerged(w, row, st)
		}
	}
}

// checkMerged confirms, once per daemon start, that a merged piece's commit is in the integration
// branch. The piece row says merged; git is where the work is.
func (o *Orchestrator) checkMerged(w store.Work, row store.WorkPiece, st *runState) {
	pr := st.piece(row.ID)
	if pr.mergeChecked || row.MergedSHA == "" || !st.integrationReady(row.Repo) {
		return
	}
	in, err := o.o.Agents.IsAncestor(w, row.Repo, row.MergedSHA)
	if err != nil {
		slog.Debug("work: checking a merged piece against the integration branch", "work", w.ID, "piece", row.ID, "err", err)
		return // not an answer: ask again next time
	}
	pr.mergeChecked = true
	if in {
		return
	}
	st.count(&st.anomalies)
	_, _, _ = svc(o).Record(w.ID, store.WorkEntry{Kind: KindStalled, FromRole: RoleSystem, ToRole: RoleOwner, Title: "A merged piece is missing from the integration branch",
		Body: fmt.Sprintf("Piece %s was merged (%s), but that commit is not in the integration branch %s any more: the branch was changed outside Guild. Restore the branch, or the pull request will miss this piece's work.",
			row.ID, shortSHA(row.MergedSHA), w.IntegrationBranch),
		Data:    map[string]any{"cause": "merged_missing", "piece": row.ID, "sha": row.MergedSHA},
		IdemKey: fmt.Sprintf("stalled:mergedmissing:%s:%s:%s", w.ID, row.ID, row.MergedSHA)})
}

func svc(o *Orchestrator) *Service { return o.o.Service }
