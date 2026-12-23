//go:build integration

package cloud

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/cloud/wire"
)

// report is a good usage report from machineID.
func report(machineID string) wire.Telemetry {
	return wire.Telemetry{MachineID: machineID, AppVersion: "3.12.0", OSVersion: "15.2", Arch: "arm64",
		Audience: "engineer", Agents: []string{"claude", "codex"}, Projects: 4, SyncedProjects: 1,
		OpenCommissions: 2, OpenSessions: 3, Month: "2023-11", CostMicros: 1_500_000,
		CostByTool: map[string]int64{"claude": 1_000_000, "codex": 500_000}}
}

// count is the number of rows of a table.
func (e *testEnv) count(table string) int {
	e.t.Helper()
	var n int
	if err := e.srv.store.db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func TestTelemetryKeepsTheLatestReportPerMachine(t *testing.T) {
	e := newEnv(t)
	e.bind(alice, "m1")
	e.do(http.MethodPut, "/v1/telemetry", alice, report("m1")).ok(t, http.StatusNoContent, nil)
	later := report("m1")
	later.AppVersion, later.Projects = "3.13.0", 5
	e.clock.Add(5 * time.Minute)
	e.do(http.MethodPut, "/v1/telemetry", alice, later).ok(t, http.StatusNoContent, nil)
	if n := e.count("telemetry"); n != 1 {
		t.Fatalf("%d telemetry rows, want 1", n)
	}
	var version string
	var projects int
	var owner int64
	if err := e.srv.store.db.QueryRow(`SELECT app_version, projects, owner_id FROM telemetry WHERE machine_id = 'm1'`).
		Scan(&version, &projects, &owner); err != nil {
		t.Fatal(err)
	}
	if version != "3.13.0" || projects != 5 || owner != 1 {
		t.Fatalf("stored %s %d %d", version, projects, owner)
	}
	if n := e.count("telemetry_days"); n != 1 {
		t.Fatalf("%d day rows on one day, want 1", n)
	}
	e.clock.Add(24 * time.Hour)
	e.do(http.MethodPut, "/v1/telemetry", alice, later).ok(t, http.StatusNoContent, nil)
	if n := e.count("telemetry_days"); n != 2 {
		t.Fatalf("%d day rows on two days, want 2", n)
	}
}

// A report is taken only for one of the caller's own machines.
func TestTelemetryNeedsTheCallersMachine(t *testing.T) {
	e := newEnv(t)
	e.bind(bob, "m-bob")
	e.do(http.MethodPut, "/v1/telemetry", alice, report("m-none")).refused(t, http.StatusForbidden, wire.CodeMachine)
	e.do(http.MethodPut, "/v1/telemetry", alice, report("m-bob")).refused(t, http.StatusForbidden, wire.CodeMachine)
	e.do(http.MethodPut, "/v1/telemetry", "", report("m-bob")).refused(t, http.StatusUnauthorized, wire.CodeGitHub)
	if n := e.count("telemetry"); n != 0 {
		t.Fatalf("%d reports stored", n)
	}
}

// Only the documented fields are taken, within their limits.
func TestTelemetryRefusesWhatItDoesNotDefine(t *testing.T) {
	e := newEnv(t)
	e.bind(alice, "m1")
	long, negative, badMonth := report("m1"), report("m1"), report("m1")
	long.OSVersion = strings.Repeat("x", wire.MaxTelemetryText+1)
	negative.OpenSessions = -1
	badMonth.Month = "2023-13"
	for name, body := range map[string]any{
		"unknown field": []byte(`{"machine_id":"m1","month":"2023-11","repo":"acme/app"}`),
		"65 bytes":      long,
		"negative":      negative,
		"bad month":     badMonth,
	} {
		r := e.do(http.MethodPut, "/v1/telemetry", alice, body)
		if r.status != http.StatusBadRequest {
			t.Errorf("%s: %d %s, want 400", name, r.status, r.body)
		}
	}
	if n := e.count("telemetry"); n != 0 {
		t.Fatalf("%d reports stored", n)
	}
}
