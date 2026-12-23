//go:build integration

package daemon

import (
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/analytics"
	"github.com/nickreck/guild/internal/store"
)

func TestAnalyticsBusinessEndpoint(t *testing.T) {
	h := newHarness(t)
	now := time.Now()
	created := now.Add(-48 * time.Hour)
	if err := h.srv.store.SaveWork(store.Work{ID: "wb1", Title: "Add invoice export", Repo: "api", Autonomy: 3, Phase: "done", CreatedAt: created, UpdatedAt: now.Add(-24 * time.Hour),
		Type: "feature", TypeSource: "planner", Closed: true}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.srv.store.AppendEntry(store.WorkEntry{WorkID: "wb1", At: now.Add(-24 * time.Hour), Kind: "deliverable",
		Data: map[string]any{"kind": "pr", "url": "https://x/pr/1", "number": 1}}); err != nil {
		t.Fatal(err)
	}

	var rep analytics.BusinessReport
	h.want(200, "GET", "/v1/analytics/business?period=year", nil, &rep)
	if rep.Period != "year" || rep.Headline.Delivered.Value != 1 || len(rep.Requests) != 1 || rep.Requests[0].Type != "feature" || rep.Requests[0].TypeLabel != "New feature" {
		t.Fatalf("%s", h.lastBody)
	}
	h.want(200, "GET", "/v1/analytics/business", nil, &rep)
	if rep.Period != "month" {
		t.Fatalf("month is the default: %s", h.lastBody)
	}
	h.want(200, "GET", "/v1/analytics/business?period=quarter&page=1", nil, &rep)
	if rep.Headline.Delivered.Value != 0 {
		t.Fatalf("%s", h.lastBody)
	}
	h.want(400, "GET", "/v1/analytics/business?period=decade", nil, nil)
	h.want(400, "GET", "/v1/analytics/business?page=-1", nil, nil)

	h.want(200, "GET", "/v1/analytics/business?period=year&format=csv", nil, nil)
	lines := strings.Split(strings.TrimSpace(h.lastBody), "\n")
	if len(lines) != 2 || lines[0] != strings.Join(analytics.BusinessCSVHeader, ",") || !strings.HasPrefix(lines[1], "wb1,Add invoice export,api,feature,New feature,planner,delivered,") {
		t.Fatalf("%q", h.lastBody)
	}
}

func TestViewingAcceptsWorkIDs(t *testing.T) {
	h := newHarness(t)
	h.want(200, "POST", "/v1/viewing", map[string]any{"ids": []string{}, "work_ids": []string{"wb1"}}, nil)
	h.want(200, "POST", "/v1/viewing", map[string]any{"ids": []string{"s1"}}, nil)
}
