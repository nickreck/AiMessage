package asof_test

import (
	"testing"
	"time"

	"github.com/nickreck/guild/internal/eval/asof"
	"github.com/nickreck/guild/internal/eval/asof/asoftest"
	"github.com/nickreck/guild/internal/store"
)

func pieces(ids ...string) []asoftest.Piece {
	out := []asoftest.Piece{}
	for _, id := range ids {
		out = append(out, asoftest.Piece{ID: id, Kind: "backend", Grade: 2, Model: "sonnet", Low: 600_000, High: 2_000_000})
	}
	return out
}

func milestonesOf(t *testing.T, e *asoftest.Env, id string, when time.Time) asof.Milestones {
	t.Helper()
	return load(t, e).At(when).Milestones(id)
}

func TestEachMilestoneIsReachedByItsEvent(t *testing.T) {
	e := asoftest.New(t)
	created := at(11, 2, 9, 0)
	e.Work("w", created)
	e.Plan("w", at(11, 2, 10, 0), 1, 2, pieces("a", "b")...)
	req := e.AskApproval("w", at(11, 2, 11, 0), 1)
	e.Approve("w", at(11, 2, 12, 0), req)
	e.StartPiece("w", "a", "b-a", at(11, 2, 12, 0), 600_000, 2_000_000, 0)
	e.MergePiece("w", "a", at(11, 2, 14, 0))
	e.MergePiece("w", "b", at(11, 2, 16, 0))
	want := asof.Milestones{created, at(11, 2, 11, 0), at(11, 2, 12, 0), at(11, 2, 14, 0), at(11, 2, 16, 0)}
	if got := milestonesOf(t, e, "w", at(11, 3, 0, 0)); got != want {
		t.Errorf("milestones:\n got %v\nwant %v", got, want)
	}
	for _, c := range []struct {
		when time.Time
		want asof.Milestone
	}{
		{at(11, 2, 10, 59), asof.Planning}, {at(11, 2, 11, 0), asof.AwaitingApproval}, {at(11, 2, 13, 0), asof.Building},
		{at(11, 2, 15, 0), asof.BuildingLate}, {at(11, 2, 16, 0), asof.Integrating},
	} {
		got, reached := milestonesOf(t, e, "w", c.when).Furthest()
		if got != c.want {
			t.Errorf("at %v: furthest %v, want %v", c.when.Format("15:04"), got, c.want)
		}
		if c.want == asof.Planning && !reached.Equal(created) {
			t.Errorf("planning reached at %v, want creation", reached)
		}
	}
	names := []string{"planning", "awaiting_approval", "building", "building_late", "integrating"}
	for i, n := range names {
		if asof.Milestone(i).String() != n {
			t.Errorf("milestone %d is %q, want %q", i, asof.Milestone(i), n)
		}
	}
}

func TestBuildingLateNeedsHalfThePiecesMerged(t *testing.T) {
	for _, c := range []struct {
		name string
		ids  []string
		late bool
	}{
		{"1 of 2", []string{"a", "b"}, true},
		{"1 of 3", []string{"a", "b", "c"}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := asoftest.New(t)
			e.Work("w", at(11, 2, 9, 0))
			e.Plan("w", at(11, 2, 10, 0), 1, 2, pieces(c.ids...)...)
			e.MergePiece("w", "a", at(11, 2, 12, 0))
			got, _ := milestonesOf(t, e, "w", at(11, 2, 13, 0)).Furthest()
			if (got == asof.BuildingLate) != c.late {
				t.Errorf("furthest %v; building late wanted: %v", got, c.late)
			}
		})
	}
}

func TestWithoutPiecesOnlyPhasesMoveTheMilestone(t *testing.T) {
	e := asoftest.New(t)
	e.Work("w", at(11, 2, 9, 0))
	e.Phase("w", "implementing", at(11, 2, 10, 0))
	e.MergePiece("w", "ghost", at(11, 2, 11, 0)) // a merge of a piece no plan routed counts for nothing
	if got, _ := milestonesOf(t, e, "w", at(11, 2, 12, 0)).Furthest(); got != asof.Building {
		t.Errorf("furthest %v, want building", got)
	}
	e.Phase("w", "verifying", at(11, 2, 13, 0))
	got := milestonesOf(t, e, "w", at(11, 2, 14, 0))
	if m, when := got.Furthest(); m != asof.Integrating || !when.Equal(at(11, 2, 13, 0)) {
		t.Errorf("furthest %v at %v, want integrating at 13:00", m, when)
	}
	// Skipped milestones are reached with the next one; awaiting approval with building.
	if !got[asof.BuildingLate].Equal(at(11, 2, 13, 0)) || !got[asof.AwaitingApproval].Equal(at(11, 2, 10, 0)) {
		t.Errorf("skipped milestones: %v", got)
	}
}

func TestReapprovalKeepsTheFirstTimes(t *testing.T) {
	e := asoftest.New(t)
	e.Work("w", at(11, 2, 9, 0))
	r1 := e.AskApproval("w", at(11, 2, 10, 0), 1)
	e.Approve("w", at(11, 2, 11, 0), r1)
	r2 := e.AskApproval("w", at(11, 2, 12, 0), 2)
	e.Approve("w", at(11, 2, 13, 0), r2)
	got := milestonesOf(t, e, "w", at(11, 2, 14, 0))
	if !got[asof.AwaitingApproval].Equal(at(11, 2, 10, 0)) || !got[asof.Building].Equal(at(11, 2, 11, 0)) {
		t.Errorf("milestones after re-approval: %v", got)
	}
}

func TestOnlyAHandoffApprovalStartsBuilding(t *testing.T) {
	e := asoftest.New(t)
	e.Work("w", at(11, 2, 9, 0))
	capReq := e.Entry("w", asof.KindApprovalRequest, at(11, 2, 10, 0), map[string]any{"kind": "cost_cap"})
	e.Entry("w", asof.KindApproval, at(11, 2, 11, 0), nil)
	if _, _, err := e.Store.AppendEntry(store.WorkEntry{WorkID: "w", Kind: asof.KindApproval, At: at(11, 2, 11, 30), ReplyTo: capReq.ID}); err != nil {
		t.Fatal(err)
	}
	if got, _ := milestonesOf(t, e, "w", at(11, 2, 12, 0)).Furthest(); got != asof.Planning {
		t.Errorf("a cost-cap approval moved the request to %v", got)
	}
	e.Entry("w", asof.KindApproval, at(11, 2, 12, 0), map[string]any{"kind": "handoff", "auto": true})
	if got, _ := milestonesOf(t, e, "w", at(11, 2, 12, 0)).Furthest(); got != asof.Building {
		t.Errorf("an automatic handoff approval: furthest %v, want building", got)
	}
}
