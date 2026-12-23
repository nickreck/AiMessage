//go:build integration

package daemon

import (
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/analytics"
	"github.com/nickreck/guild/internal/store"
)

func TestAnalyticsDeliveryEndpoint(t *testing.T) {
	h := newHarness(t)
	now := time.Now()
	if err := h.srv.store.SaveWork(store.Work{ID: "wd1", Title: "Add invoice export", Repo: "api", Autonomy: 3, Phase: "planning", CreatedAt: now.Add(-48 * time.Hour), UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.srv.store.AppendEntry(store.WorkEntry{WorkID: "wd1", At: now.Add(-30 * time.Hour), Kind: "owner_question"}); err != nil {
		t.Fatal(err)
	}

	var rep analytics.DeliveryReport
	h.want(200, "GET", "/v1/analytics/delivery?period=year", nil, &rep)
	if rep.Period != "year" || len(rep.Now.InFlight) != 1 || rep.Now.InFlight[0].Health != "at_risk" || rep.Now.WaitingOnYou.Count != 1 ||
		rep.Now.InFlight[0].TypeLabel != "Not tagged yet" || rep.Now.InFlight[0].HealthReasons == nil {
		t.Fatalf("%s", h.lastBody)
	}
	h.want(200, "GET", "/v1/analytics/delivery", nil, &rep)
	if rep.Period != "month" {
		t.Fatalf("month is the default: %s", h.lastBody)
	}
	h.want(400, "GET", "/v1/analytics/delivery?period=decade", nil, nil)
	h.want(400, "GET", "/v1/analytics/delivery?page=-1", nil, nil)

	h.want(200, "GET", "/v1/analytics/delivery?format=csv", nil, nil)
	lines := strings.Split(strings.TrimSpace(h.lastBody), "\n")
	if len(lines) != 2 || lines[0] != strings.Join(analytics.DeliveryCSVHeader, ",") || !strings.HasPrefix(lines[1], "wd1,Add invoice export,api,Not tagged yet,") {
		t.Fatalf("%q", h.lastBody)
	}
}
