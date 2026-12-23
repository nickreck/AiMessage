//go:build integration

package daemon

import (
	"testing"

	"github.com/nickreck/guild/internal/analytics"
)

// Every analytics endpoint takes day, week, month, quarter and year, for the current window and
// the one before; an empty period is a month.
func TestAnalyticsEveryPeriod(t *testing.T) {
	h := newHarness(t)
	for _, p := range analytics.Periods {
		for _, page := range []string{"0", "1"} {
			q := "?period=" + p + "&page=" + page
			var biz analytics.BusinessReport
			h.want(200, "GET", "/v1/analytics/business"+q, nil, &biz)
			if biz.Period != p || biz.From == "" || biz.PreviousTo == "" {
				t.Fatalf("business %s: %s", q, h.lastBody)
			}
			var del analytics.DeliveryReport
			h.want(200, "GET", "/v1/analytics/delivery"+q, nil, &del)
			if del.Period != p || del.From != biz.From || del.PreviousFrom != biz.PreviousFrom {
				t.Fatalf("delivery %s: %s", q, h.lastBody)
			}
			h.want(200, "GET", "/v1/analytics"+q+"&no_history=1", nil, nil)
			h.want(200, "GET", "/v1/analytics/explore"+q+"&no_history=1&dataset=sessions&by=repo", nil, nil)
		}
	}
	var biz analytics.BusinessReport
	h.want(200, "GET", "/v1/analytics/business", nil, &biz)
	var month analytics.BusinessReport
	h.want(200, "GET", "/v1/analytics/business?period=month", nil, &month)
	if biz.Period != "month" || biz.From != month.From || biz.To != month.To {
		t.Fatalf("empty period should be the month: %+v vs %+v", biz, month)
	}
	var del analytics.DeliveryReport
	h.want(200, "GET", "/v1/analytics/delivery", nil, &del)
	if del.Period != "month" || del.From != month.From {
		t.Fatalf("delivery: empty period should be the month: %s", h.lastBody)
	}
}
