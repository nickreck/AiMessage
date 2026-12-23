//go:build integration

package daemon

import (
	"testing"

	"github.com/nickreck/guild/internal/store"
)

func TestSessionStatsRollsUpPRAndCost(t *testing.T) {
	h := newHarness(t)
	row := h.newSession("hello")
	i := func(n int64) *int64 { return &n }
	pr := store.SessionPR{Number: 7, State: "OPEN", CI: "pending", Checks: []store.Check{
		{Name: "a", State: "passing"}, {Name: "b", State: "pending"}, {Name: "c", State: "passing"}}}
	if err := h.srv.store.SavePR(row.ID, pr, nil); err != nil {
		t.Fatal(err)
	}
	// An older merged PR must not win over the open one.
	if err := h.srv.store.SavePR(row.ID, store.SessionPR{Number: 9, State: "MERGED"}, nil); err != nil {
		t.Fatal(err)
	}
	for k, c := range []int64{1_500_000, 500_000} {
		err := h.srv.store.AddUsage(store.Usage{SessionID: row.ID, Tool: "claude", Model: "opus",
			InputTokens: i(100), OutputTokens: i(50), CostMicros: i(c), DedupeKey: string(rune('a' + k))})
		if err != nil {
			t.Fatal(err)
		}
	}
	var out SessionListStats
	h.want(200, "GET", "/v1/sessions/stats", nil, &out)
	st, ok := out.Sessions[row.ID]
	if !ok {
		t.Fatalf("no stats for %s: %s", row.ID, h.lastBody)
	}
	if st.PRNumber != 7 || st.ChecksPassed != 2 || st.ChecksTotal != 3 || st.CI != "pending" {
		t.Fatalf("pr roll-up wrong: %+v", st)
	}
	if st.CostMicros == nil || *st.CostMicros != 2_000_000 || st.Tokens != 300 {
		t.Fatalf("cost roll-up wrong: %+v", st)
	}
}
