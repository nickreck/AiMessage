package status

import "testing"

func TestPRGrid(t *testing.T) {
	type cell struct {
		to       PRState
		ended    bool
		rejected bool
	}
	kinds := []PRKind{PRCreated, PRSeenOpen, PRSeenMerged, PRSeenClosed, PRMergedHere}
	grid := map[PRState][]cell{
		PRNone:   {{PROpen, false, false}, {PROpen, false, false}, {PRMerged, false, false}, {PRClosed, false, false}, {PRMerged, true, false}},
		PROpen:   {{PROpen, false, false}, {PROpen, false, false}, {PRMerged, true, false}, {PRClosed, true, false}, {PRMerged, true, false}},
		PRClosed: {{PROpen, false, false}, {PROpen, false, false}, {PRClosed, false, true}, {PRClosed, false, false}, {PRClosed, false, true}},
		PRMerged: {{PRMerged, false, true}, {PRMerged, false, true}, {PRMerged, false, false}, {PRMerged, false, true}, {PRMerged, false, false}},
	}
	for from, row := range grid {
		for i, k := range kinds {
			want := row[i]
			got := ApplyPR(from, PREvent{Kind: k})
			if got.From != from || got.To != want.to || got.Ended != want.ended || got.Rejected != want.rejected {
				t.Errorf("%q + %s: got %+v, want %+v", from, k, got, want)
			}
			if got.Rejected && got.Reason == "" {
				t.Errorf("%q + %s: rejection has no reason", from, k)
			}
		}
	}
	if tr := ApplyPR(PROpen, PREvent{Kind: "bogus"}); !tr.Rejected || tr.To != PROpen {
		t.Errorf("unknown event: %+v", tr)
	}
}

func TestParsePRState(t *testing.T) {
	for in, want := range map[string]PRState{
		"OPEN": PROpen, "open": PROpen, " Merged ": PRMerged, "closed": PRClosed, "CLOSED": PRClosed,
		"": PRNone, "DRAFT": PRNone,
	} {
		if got := ParsePRState(in); got != want {
			t.Errorf("ParsePRState(%q) = %q, want %q", in, got, want)
		}
	}
	if PRNone.Known() || !PROpen.Known() {
		t.Error("Known")
	}
}
