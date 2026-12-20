package asof_test

import (
	"math"
	"testing"

	"github.com/nickreck/guild/internal/eval/asof"
	"github.com/nickreck/guild/internal/eval/asof/asoftest"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func checkOutcome(t *testing.T, name string, got, want asof.Outcome) {
	t.Helper()
	if got.Status != want.Status || !near(got.Value, want.Value) || !near(got.LowerBound, want.LowerBound) || got.Reason != want.Reason {
		t.Errorf("%s: got %+v, want %+v", name, got, want)
	}
}

// spendFixture is the business report's test request: a planner, a piece built once, a piece
// rejected in review and rebuilt by a second builder, and a reviewer before and after the
// rejection, delivered Dec 5 at 15:00.
func spendFixture(e *asoftest.Env) {
	e.Work("w1", at(12, 2, 9, 0))
	e.Plan("w1", at(12, 2, 9, 30), 1, 3, pieces("p1", "p2")...)
	e.StartPiece("w1", "p1", "b1", at(12, 2, 10, 0), 600_000, 2_000_000, 1_000_000)
	e.StartPiece("w1", "p2", "b2a", at(12, 2, 10, 5), 600_000, 2_000_000, 1_000_000)
	e.StartReview("w1", "p2", "r2", at(12, 3, 13, 0))
	e.Review("w1", "p2", "changes_requested", at(12, 3, 15, 0))
	e.StartPiece("w1", "p2", "b2b", at(12, 4, 9, 30), 600_000, 2_000_000, 1_000_000)
	e.MergePiece("w1", "p1", at(12, 4, 12, 0))
	e.MergePiece("w1", "p2", at(12, 5, 14, 0))
	e.Deliver("w1", at(12, 5, 15, 0), "feature")
	e.Spend(asoftest.ManagerSession("w1"), at(12, 2, 9, 30), 5)
	e.Spend("b1", at(12, 2, 12, 0), 10)
	e.Spend("b2a", at(12, 2, 13, 0), 6)
	e.Spend("b2a", at(12, 4, 9, 0), 4)  // after the rejection: a fix round
	e.Spend("b2b", at(12, 4, 10, 0), 3) // a second builder
	e.Spend("r2", at(12, 3, 14, 0), 2)
	e.Spend("r2", at(12, 4, 11, 0), 1.5)  // reviewing the fixes
	e.Spend("b1", at(12, 6, 10, 0), 0.75) // after delivery
}

func TestRequestCostSplitsSpendAsTheBusinessReportDoes(t *testing.T) {
	e := asoftest.New(t)
	spendFixture(e)
	o := load(t, e).Outcomes(at(12, 10, 0, 0))
	got := o.RequestCost("w1")
	// planning 5; building 10 + 6 (first attempts before the rejection); rework 4 + 3 + 1.5; checking 2.
	checkOutcome(t, "w1", got, asof.Outcome{Status: asof.OutcomeFinal, Value: 31.5})
	if got.Split == nil {
		t.Fatal("no split")
	}
	want := asof.CostSplit{PlanningUSD: 5, BuildingUSD: 16, ReworkUSD: 8.5, CheckingUSD: 2, AfterDeliveryUSD: 0.75}
	if *got.Split != want {
		t.Errorf("split = %+v, want %+v", *got.Split, want)
	}
	// p1: its builder up to the merge (the spend after delivery is later); p2: both builders.
	checkOutcome(t, "p1", o.PieceCost("w1", "p1"), asof.Outcome{Status: asof.OutcomeFinal, Value: 10})
	checkOutcome(t, "p2", o.PieceCost("w1", "p2"), asof.Outcome{Status: asof.OutcomeFinal, Value: 13})
}

func TestOutcomesBeforeTheEndArePendingWithWhatIsKnown(t *testing.T) {
	e := asoftest.New(t)
	spendFixture(e)
	asOf := at(12, 4, 10, 0)
	o := load(t, e).Outcomes(asOf)
	// Spend by Dec 4 10:00: 5 + 10 + 6 + 4 + 3 + 2.
	checkOutcome(t, "request", o.RequestCost("w1"), asof.Outcome{Status: asof.OutcomePending, LowerBound: 30})
	checkOutcome(t, "p2", o.PieceCost("w1", "p2"), asof.Outcome{Status: asof.OutcomePending, LowerBound: 13})
	made := at(12, 3, 10, 0)
	checkOutcome(t, "remaining", o.Remaining("w1", made), asof.Outcome{Status: asof.OutcomePending, LowerBound: asOf.Sub(made).Seconds()})
	if o.AsOf() != asOf {
		t.Errorf("AsOf = %v", o.AsOf())
	}
}

func TestRemainingIsDeliveryLessTheForecastTime(t *testing.T) {
	e := asoftest.New(t)
	spendFixture(e)
	e.Work("gone", at(12, 2, 9, 0))
	e.Cancel("gone", at(12, 3, 9, 0))
	e.Work("bare", at(12, 2, 9, 0))
	o := load(t, e).Outcomes(at(12, 10, 0, 0))
	checkOutcome(t, "delivered", o.Remaining("w1", at(12, 5, 13, 0)), asof.Outcome{Status: asof.OutcomeFinal, Value: 7200})
	checkOutcome(t, "cancelled", o.Remaining("gone", at(12, 2, 10, 0)), asof.Outcome{Status: asof.OutcomeExcluded, Reason: asof.ReasonCancelled})
	checkOutcome(t, "no ledger", o.Remaining("bare", at(12, 2, 10, 0)), asof.Outcome{Status: asof.OutcomeExcluded, Reason: asof.ReasonNoLedger})
	checkOutcome(t, "unknown", o.Remaining("nope", at(12, 2, 10, 0)), asof.Outcome{Status: asof.OutcomeExcluded, Reason: asof.ReasonUnknown})
	for _, target := range []func(string) asof.Outcome{o.RequestCost, func(id string) asof.Outcome { return o.PieceCost(id, "p1") }} {
		checkOutcome(t, "cancelled cost", target("gone"), asof.Outcome{Status: asof.OutcomeExcluded, Reason: asof.ReasonCancelled})
	}
}

func TestUnpricedUsageBeforeTheEndExcludesTheCost(t *testing.T) {
	e := asoftest.New(t)
	e.Work("before", at(12, 2, 9, 0))
	e.Plan("before", at(12, 2, 9, 0), 1, 2, pieces("p1")...)
	e.StartPiece("before", "p1", "b-before", at(12, 2, 10, 0), 600_000, 2_000_000, 0)
	e.Spend("b-before", at(12, 2, 11, 0), 2)
	e.Unpriced("b-before", at(12, 2, 11, 30))
	e.MergePiece("before", "p1", at(12, 2, 12, 0))
	e.Deliver("before", at(12, 2, 13, 0), "fix")
	e.Work("after", at(12, 2, 9, 0))
	e.Spend(asoftest.ManagerSession("after"), at(12, 2, 10, 0), 1)
	e.Deliver("after", at(12, 2, 13, 0), "fix")
	e.Unpriced(asoftest.ManagerSession("after"), at(12, 2, 14, 0))
	o := load(t, e).Outcomes(at(12, 10, 0, 0))
	checkOutcome(t, "request, unpriced before delivery", o.RequestCost("before"), asof.Outcome{Status: asof.OutcomeExcluded, Reason: asof.ReasonUnpriced})
	checkOutcome(t, "piece, unpriced before merge", o.PieceCost("before", "p1"), asof.Outcome{Status: asof.OutcomeExcluded, Reason: asof.ReasonUnpriced})
	checkOutcome(t, "unpriced after delivery", o.RequestCost("after"), asof.Outcome{Status: asof.OutcomeFinal, Value: 1})
}

func TestAPieceOfARequestThatEndedUnmergedIsExcluded(t *testing.T) {
	e := asoftest.New(t)
	e.Work("w", at(12, 2, 9, 0))
	e.Plan("w", at(12, 2, 9, 0), 1, 2, pieces("p1", "p2")...)
	e.StartPiece("w", "p1", "b1", at(12, 2, 10, 0), 600_000, 2_000_000, 0)
	e.Spend("b1", at(12, 2, 11, 0), 2)
	e.MergePiece("w", "p1", at(12, 2, 12, 0))
	e.Deliver("w", at(12, 2, 13, 0), "fix")
	src := load(t, e)
	o := src.Outcomes(at(12, 10, 0, 0))
	checkOutcome(t, "merged", o.PieceCost("w", "p1"), asof.Outcome{Status: asof.OutcomeFinal, Value: 2})
	checkOutcome(t, "never merged", o.PieceCost("w", "p2"), asof.Outcome{Status: asof.OutcomeExcluded, Reason: asof.ReasonPieceNotMerged})
	// While the request was open, the unmerged piece was pending with nothing spent on it.
	checkOutcome(t, "open", src.Outcomes(at(12, 2, 12, 30)).PieceCost("w", "p2"), asof.Outcome{Status: asof.OutcomePending, LowerBound: 0})
}

func TestTypeIsThePlannersTagElseAGuess(t *testing.T) {
	e := asoftest.New(t)
	e.Work("tagged", at(12, 2, 9, 0))
	e.Deliver("tagged", at(12, 2, 10, 0), "fix")
	e.Work("untagged", at(12, 2, 9, 0))
	e.Plan("untagged", at(12, 2, 9, 0), 1, 1, asoftest.Piece{ID: "d", Kind: "docs", Grade: 1, Model: "haiku", Low: 1, High: 2})
	src := load(t, e)
	o := src.Outcomes(at(12, 3, 0, 0))
	if got := o.Type("tagged"); got != "fix" {
		t.Errorf("tagged: %q", got)
	}
	if got := o.Type("untagged"); got != "maintenance" {
		t.Errorf("untagged: %q", got)
	}
	if !o.View().Time().Equal(at(12, 3, 0, 0)) {
		t.Errorf("view time %v", o.View().Time())
	}
}

func TestThePlannersTagCountsOnlyOnceTheRequestIsDelivered(t *testing.T) {
	e := asoftest.New(t)
	e.Work("w", at(12, 2, 9, 0))
	e.Plan("w", at(12, 2, 9, 0), 1, 1, asoftest.Piece{ID: "d", Kind: "docs", Grade: 1, Model: "haiku", Low: 1, High: 2})
	e.Deliver("w", at(12, 4, 9, 0), "fix")
	src := load(t, e)
	if got := src.Outcomes(at(12, 3, 0, 0)).Type("w"); got != "maintenance" {
		t.Errorf("open at the outcomes' time: %q, want the guess then (maintenance), not the later tag", got)
	}
	if got := src.Outcomes(at(12, 4, 9, 0)).Type("w"); got != "fix" {
		t.Errorf("delivered by the outcomes' time: %q, want the planner's tag", got)
	}
}
