package conformance

import (
	"net/http"
	"testing"

	"github.com/nickreck/guild/cloudapi/wire"
)

// A signed-in Mac sends the cost records of its own machine, nothing beyond the fields they
// define, and reads the estimate model fitted on every account's records.
func testEstimates(t *testing.T, start Start) {
	c := newCloud(t, start, idleFeed)
	c.bind(alice, "m1")
	records := func(machineID string) wire.EstimateRecords {
		return wire.EstimateRecords{MachineID: machineID,
			Pieces: []wire.PieceRecord{{WorkID: "w1", PieceID: "p1", Status: wire.PieceMerged, Kind: "backend", Grade: 3,
				Categories: map[string]int{"security": 2}, TrueFacts: []string{"touches_auth"}, Builder: "opus", BuilderRatio: 1.7,
				BuilderMicros: 2_000_000, ReviewerMicros: 300_000, DurationSec: 1800}},
			Commissions: []wire.CommissionRecord{{WorkID: "w1", Phase: "merged", Finished: true, Pieces: 1, Planner: "opus",
				PlannerRatio: 1.7, PlanMicros: 1_000_000, TotalMicros: 3_300_000}},
		}
	}
	put := func(who string, body any) request {
		return request{token: who, method: http.MethodPut, path: "/v1/estimates/records", body: body}
	}
	get := func(who string) request {
		return request{token: who, method: http.MethodGet, path: "/v1/estimates/model"}
	}

	c.want(http.StatusNoContent, put(alice, records("m1")), nil)
	again := records("m1")
	again.Pieces[0].BuilderMicros = 2_500_000
	c.want(http.StatusNoContent, put(alice, again), nil)
	c.refused(http.StatusBadRequest, wire.CodeBadRequest, put(alice,
		`{"machine_id":"m1","pieces":[{"work_id":"w1","piece_id":"p1","status":"merged","title":"Fix the login page"}]}`))
	bad := records("m1")
	bad.Pieces[0].Status = "building"
	c.refused(http.StatusBadRequest, wire.CodeBadRequest, put(alice, bad))
	c.refused(http.StatusForbidden, wire.CodeMachine, put(bob, records("m1")))
	c.refused(http.StatusUnauthorized, wire.CodeGitHub, put(noToken, records("m1")))

	for _, who := range []string{alice, bob} { // bob has no machine: the model is any signed-in account's
		var m wire.EstimateModel
		c.want(http.StatusOK, get(who), &m)
		if err := wire.CheckEstimateModel(m); err != nil {
			t.Errorf("GET /v1/estimates/model as %s: %v in %+v", who, err, m)
		}
	}
	c.refused(http.StatusUnauthorized, wire.CodeGitHub, get(noToken))
}
