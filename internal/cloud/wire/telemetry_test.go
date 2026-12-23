package wire

import (
	"strings"
	"testing"
)

func TestCheckTelemetry(t *testing.T) {
	good := func() Telemetry {
		return Telemetry{MachineID: "m1", AppVersion: "3.12.0", Agents: []string{"claude"}, Month: "2026-12",
			CostByTool: map[string]int64{"claude": 5}}
	}
	if err := CheckTelemetry(good()); err != nil {
		t.Fatalf("good report: %v", err)
	}
	edge := good()
	edge.Arch = strings.Repeat("a", MaxTelemetryText)
	for i := len(edge.Agents); i < MaxTelemetryEntries; i++ {
		edge.Agents = append(edge.Agents, "agent")
	}
	if err := CheckTelemetry(edge); err != nil {
		t.Fatalf("report at the limits: %v", err)
	}
	for name, change := range map[string]func(*Telemetry){
		"machine id":   func(t *Telemetry) { t.MachineID = "../m" },
		"long version": func(t *Telemetry) { t.AppVersion = strings.Repeat("1", MaxTelemetryText+1) },
		"long agent":   func(t *Telemetry) { t.Agents = []string{strings.Repeat("a", MaxTelemetryText+1)} },
		"long tool":    func(t *Telemetry) { t.CostByTool = map[string]int64{strings.Repeat("t", MaxTelemetryText+1): 1} },
		"17 agents":    func(t *Telemetry) { t.Agents = make([]string, MaxTelemetryEntries+1) },
		"17 tools": func(t *Telemetry) {
			for i := 0; i <= MaxTelemetryEntries; i++ {
				t.CostByTool[strings.Repeat("t", i+1)] = 1
			}
		},
		"projects":         func(t *Telemetry) { t.Projects = -1 },
		"synced":           func(t *Telemetry) { t.SyncedProjects = -1 },
		"commissions":      func(t *Telemetry) { t.OpenCommissions = -1 },
		"sessions":         func(t *Telemetry) { t.OpenSessions = -1 },
		"cost":             func(t *Telemetry) { t.CostMicros = -1 },
		"tool cost":        func(t *Telemetry) { t.CostByTool["claude"] = -1 },
		"no month":         func(t *Telemetry) { t.Month = "" },
		"month 13":         func(t *Telemetry) { t.Month = "2026-13" },
		"short month":      func(t *Telemetry) { t.Month = "2026-1" },
		"day in the month": func(t *Telemetry) { t.Month = "2026-12-01" },
	} {
		tel := good()
		change(&tel)
		if err := CheckTelemetry(tel); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
