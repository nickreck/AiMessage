//go:build integration

package analytics

import (
	"github.com/nickreck/guild/internal/usage"
	"testing"
)

func TestExploreRequestsDatasetAddsUpToTheReport(t *testing.T) {
	b := newBizEnv(t)
	b.fixture()
	// The fixture is dated December 2026; ask for that window explicitly.
	from := bt(12, 1, 0, 0)
	res, err := Explore(b.st, b.cfg, usage.Table{}, Query{Dataset: "requests", By: []string{"type"},
		Measures: []string{"requests", "delivered", "cancelled", "spend", "rework_spend", "lead_time", "owner_sec", "agent_sec", "waiting_on_you_sec", "estimate_accuracy", "avg_lead_time_sec"},
		From:     from, To: bt(12, 1, 0, 0).AddDate(0, 1, 0)})
	if err != nil {
		t.Fatal(err)
	}
	tot := res.Totals
	approx(t, "requests", tot["requests"], 3)
	approx(t, "delivered", tot["delivered"], 1)
	approx(t, "cancelled", tot["cancelled"], 1)
	approx(t, "spend", tot["spend"], 34.5)
	approx(t, "rework", tot["rework_spend"], 8.5)
	approx(t, "owner", tot["owner_sec"], 105)
	approx(t, "agent", tot["agent_sec"], 50)
	approx(t, "waiting", tot["waiting_on_you_sec"], 7200)
	approx(t, "accuracy", tot["estimate_accuracy"], 100)
	approx(t, "avg lead time", tot["avg_lead_time_sec"], float64(3*24*3600+6*3600))
	groups := map[string]float64{}
	for _, g := range res.Groups {
		groups[g.Keys["type"]] = g.Values["spend"]
	}
	approx(t, "feature spend", groups["New feature"], 31.5)
	approx(t, "maintenance spend", groups["Maintenance"], 1)
	approx(t, "untagged spend", groups["Not tagged yet"], 2)
	// The dataset is in the schema with the dimensions the explorer needs.
	found := false
	for _, d := range DatasetSchema().Datasets {
		if d.Key == "requests" {
			found = true
			for _, k := range []string{"project", "type", "type_source", "state", "shape"} {
				if _, ok := d.dim(k); !ok {
					t.Errorf("no dimension %s", k)
				}
			}
		}
	}
	if !found {
		t.Fatal("requests dataset missing")
	}
}
