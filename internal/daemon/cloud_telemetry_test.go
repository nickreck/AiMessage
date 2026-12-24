//go:build integration

package daemon

import (
	"encoding/json"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nickreck/guild/cloudapi/wire"
	"github.com/nickreck/guild/internal/cloudsync"
	"github.com/nickreck/guild/internal/store"
)

// GET /v1/cloud/telemetry shows the whole usage report before anyone signs in, counted from
// this daemon's store, and calls nothing remote.
func TestCloudTelemetryPreviewWhileSignedOut(t *testing.T) {
	w := newCloudWorld(t)
	sent := &requestCounter{}
	d := w.newCloudDaemon("", func(o *cloudsync.Options) { o.HTTP = &http.Client{Transport: sent} })
	st := d.srv.store
	now := time.Now()
	for _, wk := range []store.Work{
		{ID: "w-open", Title: "Open", Repo: "app", Phase: "planning", CreatedAt: now, UpdatedAt: now},
		{ID: "w-closed", Title: "Closed", Repo: "app", Phase: "done", Closed: true, CreatedAt: now, UpdatedAt: now},
	} {
		if err := st.SaveWork(wk); err != nil {
			t.Fatal(err)
		}
	}
	for _, sess := range []store.Session{
		{ID: "s-open", Name: "Open", Repo: "app", Status: "idle", StartedAt: now, StateAt: now},
		{ID: "s-open2", Name: "Open too", Repo: "site", Status: "idle", StartedAt: now, StateAt: now},
		{ID: "s-closed", Name: "Closed", Repo: "app", Status: "idle", Closed: true, StartedAt: now, StateAt: now},
	} {
		if err := st.SaveSession(sess); err != nil {
			t.Fatal(err)
		}
	}
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	d.addUsage(store.Usage{SessionID: "s-open", Tool: "claude", Model: "sonnet", At: now, CostMicros: i64(2_500_000), DedupeKey: "a"})
	d.addUsage(store.Usage{SessionID: "s-open2", Tool: "grok", Model: "grok-4", At: monthStart, CostMicros: i64(500_000), DedupeKey: "b"})
	d.addUsage(store.Usage{SessionID: "s-open", Tool: "claude", Model: "sonnet", At: monthStart.Add(-time.Second), CostMicros: i64(9_000_000), DedupeKey: "c"})
	var raw map[string]json.RawMessage
	d.want(http.StatusOK, http.MethodGet, "/v1/cloud/telemetry", nil, &raw)
	if keys := slices.Sorted(maps.Keys(raw)); !slices.Equal(keys, []string{"estimates", "report", "signed_in"}) {
		t.Errorf("keys %v: last_sent_at must be absent before a report was sent", keys)
	}
	var p cloudsync.TelemetryPreview
	if err := json.Unmarshal([]byte(d.lastBody), &p); err != nil {
		t.Fatal(err)
	}
	r := p.Report
	if p.SignedIn {
		t.Error("signed_in while signed out")
	}
	if err := wire.CheckTelemetry(r); err != nil {
		t.Errorf("the cloud would refuse the report: %v", err)
	}
	want := wire.Telemetry{MachineID: r.MachineID, AppVersion: r.AppVersion, OSVersion: "15.2", Arch: r.Arch,
		Audience: "engineer", Agents: r.Agents, Projects: 2, SyncedProjects: 1, OpenCommissions: 1, OpenSessions: 2,
		Month: now.Format(wire.MonthLayout), CostMicros: 3_000_000,
		CostByTool: map[string]int64{"claude": 2_500_000, "grok": 500_000}}
	if !reflect.DeepEqual(r, want) || r.MachineID == "" || r.AppVersion == "" || r.Arch == "" {
		t.Errorf("report\n got %+v\nwant %+v", r, want)
	}
	if n := sent.n.Load(); n != 0 {
		t.Errorf("the agent sent %d requests while signed out", n)
	}
}

// requestCounter counts the requests sent through it, to the cloud or GitHub, and passes them on.
type requestCounter struct{ n atomic.Int64 }

func (c *requestCounter) RoundTrip(r *http.Request) (*http.Response, error) {
	c.n.Add(1)
	return http.DefaultTransport.RoundTrip(r)
}

// Signed in, the preview says so and when the cloud last took the report.
func TestCloudTelemetryPreviewAfterAReport(t *testing.T) {
	w := newCloudWorld(t)
	d := w.newCloudDaemon("alice")
	var p cloudsync.TelemetryPreview
	waitFor(t, "a usage report went through", func() bool {
		d.want(http.StatusOK, http.MethodGet, "/v1/cloud/telemetry", nil, &p)
		return p.LastSentAt != nil
	})
	if !p.SignedIn || p.Report.MachineID == "" {
		t.Errorf("preview %+v", p)
	}
}
