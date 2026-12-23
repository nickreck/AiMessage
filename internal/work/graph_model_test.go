//go:build integration

package work

import (
	"fmt"
	"math/rand"
	"testing"

	"github.com/nickreck/guild/internal/store"
)

var phaseRank = map[string]int{PhasePlanning: 0, PhaseAwaitingApproval: 1, PhaseReady: 2, PhaseImplementing: 3, PhaseVerifying: 4, PhaseDone: 5, PhasePROpen: 6}

// TestRandomEventSequencesKeepTheInvariants plays random sequences of builder, planner, daemon and
// restart events against random graphs and checks, after every step, what must always hold: a
// piece never has two builders or starts after it merged, never merges before its dependencies,
// the phase only moves forward, and exactly one pull request is opened.
func TestRandomEventSequencesKeepTheInvariants(t *testing.T) {
	for seed := int64(1); seed <= 8; seed++ {
		t.Run(fmt.Sprint("seed", seed), func(t *testing.T) { playModel(t, seed) })
	}
}

func playModel(t *testing.T, seed int64) {
	r := rand.New(rand.NewSource(seed))
	f := newOrch(t)
	n := 3 + r.Intn(4)
	specs := make([]pieceSpec, n)
	for i := range specs {
		var deps []string
		for j := 0; j < i; j++ {
			if r.Intn(3) == 0 {
				deps = append(deps, fmt.Sprintf("p%d", j))
			}
		}
		specs[i] = pieceSpec{fmt.Sprintf("p%d", i), 1 + r.Intn(3), deps}
	}
	f.graphWork(t, specs...)
	f.orch.o.MaxBuilders = func() int { return 1 + r.Intn(3) }
	f.agents.mergeQueue = map[string][]MergeOutcome{}
	for _, s := range specs {
		if r.Intn(4) == 0 {
			f.agents.mergeQueue[s.id] = []MergeOutcome{{Conflict: true, Files: []string{"f.go"}}}
		}
	}
	deps := map[string][]string{}
	for _, s := range specs {
		deps[s.id] = s.deps
	}
	instructed := map[string]bool{}
	lastRank := 0

	check := func(step string) {
		t.Helper()
		w, _ := f.st.GetWork("w1")
		if rk := phaseRank[w.Phase]; rk < lastRank {
			t.Fatalf("%s: the phase went backward to %s", step, w.Phase)
		} else {
			lastRank = rk
		}
		st := f.statuses(t)
		// No piece runs before its dependencies are merged (or skipped).
		for id, s := range st {
			if s == "building" || s == "reviewing" || s == "verifying" || s == "merged" {
				for _, d := range deps[id] {
					if st[d] != "merged" {
						t.Fatalf("%s: piece %s is %s while its dependency %s is %s", step, id, s, d, st[d])
					}
				}
			}
		}
		// A builder session is created once per attempt, never twice for the same claim.
		seen := map[string]bool{}
		for _, sp := range f.agents.specs {
			if seen[sp.SessionID] {
				t.Fatalf("%s: session %s was created twice", step, sp.SessionID)
			}
			seen[sp.SessionID] = true
		}
		running := 0
		for _, s := range st {
			if s == "building" || s == "reviewing" || s == "verifying" {
				running++
			}
		}
		if running > 3 {
			t.Fatalf("%s: %d builders at once", step, running)
		}
		// Merges happen in dependency order, once each.
		merged := map[string]bool{}
		for _, id := range f.agents.merges {
			if merged[id] {
				continue
			}
			for _, d := range deps[id] {
				if !merged[d] {
					t.Fatalf("%s: %s was merged before its dependency %s (merge calls %v)", step, id, d, f.agents.merges)
				}
			}
			if f.statuses(t)[id] == "merged" || len(f.agents.mergeQueue[id]) == 0 {
				merged[id] = true
			}
		}
		if len(f.agents.prs) > 1 {
			t.Fatalf("%s: %d pull requests", step, len(f.agents.prs))
		}
	}

	ids := make([]string, len(specs))
	for i, s := range specs {
		ids[i] = s.id
	}
	for step := 0; step < 70; step++ {
		id := ids[r.Intn(len(ids))]
		p := f.piece(t, id)
		label := fmt.Sprintf("step %d (%s %s)", step, id, p.Status)
		switch r.Intn(6) {
		case 0, 1:
			f.orch.Reconcile("w1")
		case 2:
			if p.Status == "building" {
				f.builder(t, id, "report_done", map[string]any{"summary": "done " + id})
			}
		case 3:
			if p.Status == "reviewing" && p.ReviewerSession != "" {
				f.reviewer(t, p.ReviewerSession, "submit_review", f.reviewArgsFor(t, p.ReviewerSession, r.Intn(2) == 0))
			} else if p.Status == "verifying" && !p.Accepted {
				if !instructed[id] && r.Intn(3) == 0 {
					instructed[id] = true
					f.manager(t, "instruct_worker", map[string]any{"piece": id, "message": "once more"})
				} else {
					f.manager(t, "accept_piece", map[string]any{"piece": id, "waive": "the model accepts anyway"})
				}
			}
		case 4:
			f.newOrchestrator() // a daemon restart
			f.orch.o.MaxBuilders = func() int { return 3 }
		case 5:
			if p.Status == "building" && r.Intn(3) == 0 {
				f.agents.set(p.SessionID, SessionInfo{Exists: true, Exited: true, ChatID: fmt.Sprint("x", step)})
			}
		}
		f.orch.Reconcile("w1")
		check(label)
	}
	// Drive it to the end: builders report, the planner accepts, the daemon merges.
	f.orch.o.MaxBuilders = func() int { return 3 }
	for i := 0; i < 300; i++ {
		w, _ := f.st.GetWork("w1")
		if w.Phase == PhaseVerifying {
			break
		}
		for _, id := range ids {
			p := f.piece(t, id)
			switch {
			case p.Status == "building":
				f.agents.set(p.SessionID, SessionInfo{Exists: true, Settled: true, ChatID: "chat-" + p.SessionID})
				f.builder(t, id, "report_done", map[string]any{"summary": "done " + id})
			case p.Status == "reviewing" && p.ReviewerSession != "":
				f.reviewer(t, p.ReviewerSession, "submit_review", f.reviewArgsFor(t, p.ReviewerSession, true))
			case p.Status == "verifying" && !p.Accepted:
				f.manager(t, "accept_piece", map[string]any{"piece": id, "waive": "the model accepts anyway"})
			}
		}
		f.orch.Reconcile("w1")
		check(fmt.Sprint("drive ", i))
	}
	if w, _ := f.st.GetWork("w1"); w.Phase != PhaseVerifying {
		t.Fatalf("did not finish: %v phase %s", f.statuses(t), w.Phase)
	}
	// The whole change is reviewed before the work can complete.
	f.orch.Reconcile("w1")
	if w, _ := f.st.GetWork("w1"); w.IntegrationReviewer == "" {
		t.Fatalf("no whole-change reviewer for %d pieces", len(ids))
	} else {
		f.reviewer(t, w.IntegrationReviewer, "submit_review", f.reviewArgsFor(t, w.IntegrationReviewer, true))
	}
	f.manager(t, "complete_work", map[string]any{"type": "feature", "report": "ok"})
	for i := 0; i < 4; i++ {
		f.orch.Reconcile("w1")
		check("done")
	}
	if len(f.agents.prs) != 1 {
		t.Fatalf("exactly one pull request, got %d", len(f.agents.prs))
	}
	if w, _ := f.st.GetWork("w1"); w.Phase != PhasePROpen || w.Closed {
		t.Fatalf("the work waits on its open pull request: phase %s closed %v", w.Phase, w.Closed)
	}
	for id, s := range f.statuses(t) {
		if s != store.PieceStatusMerged {
			t.Fatalf("%s is %s", id, s)
		}
	}
	for _, id := range ids {
		if n := len(entriesWith(f, KindPieceMerged, id)); n != 1 {
			t.Fatalf("piece %s merged %d times", id, n)
		}
	}
}

func entriesWith(f *orchFixture, kind, piece string) []store.WorkEntry {
	var out []store.WorkEntry
	for _, e := range f.entriesOfKind(kind) {
		if e.Data["piece"] == piece {
			out = append(out, e)
		}
	}
	return out
}
