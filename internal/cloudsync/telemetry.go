package cloudsync

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/nickreck/guild/cloudapi/wire"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/version"
)

// UsageCounts are the counts of the usage report that only the daemon knows.
type UsageCounts struct {
	OpenCommissions int
	OpenSessions    int
	// CostMicros is the estimated spend so far in the month, in micro-dollars; CostByTool the
	// same per agent tool.
	CostMicros int64
	CostByTool map[string]int64
}

// UsageSource is what the usage report needs of the daemon.
type UsageSource interface {
	// UsageCounts counts this Mac's open commissions and sessions, and its spend in the calendar
	// month of now.
	UsageCounts(now time.Time) (UsageCounts, error)
}

// TelemetryPreview is GET /v1/cloud/telemetry: the usage report and the cost history as this Mac
// would send them now, whether it is signed in (they are sent every TelemetryEvery only then), and
// when the cloud last took them.
type TelemetryPreview struct {
	SignedIn bool `json:"signed_in"`
	// LastSentAt is absent when no report went through since the daemon started.
	LastSentAt *time.Time     `json:"last_sent_at,omitempty"`
	Report     wire.Telemetry `json:"report"`
	// Estimates is the cost history sent with the report.
	Estimates EstimatesPreview `json:"estimates"`
}

// telemetryState is when the cloud last took the usage report, and the failure last logged since.
type telemetryState struct {
	sentAt time.Time
	logged string
}

// telemetryInput is everything a usage report is made of.
type telemetryInput struct {
	MachineID  string
	AppVersion string
	OSVersion  string
	Arch       string
	Config     config.Config
	// SyncedProjects counts the repos that sync with the cloud.
	SyncedProjects int
	Counts         UsageCounts
	// Now is when the report is made; its month is the month the costs cover.
	Now time.Time
}

// buildTelemetry is the usage report of in. It counts the repos but names none, and it stays
// inside wire.CheckTelemetry's limits: a text is cut to wire.MaxTelemetryText bytes, an agent or
// tool name longer than that is left out, so are the names past wire.MaxTelemetryEntries in
// name order, and a negative cost counts as zero. CostMicros stays the month's whole spend.
func buildTelemetry(in telemetryInput) wire.Telemetry {
	return wire.Telemetry{
		MachineID:       in.MachineID,
		AppVersion:      clip(in.AppVersion),
		OSVersion:       clip(in.OSVersion),
		Arch:            clip(in.Arch),
		Audience:        clip(in.Config.AudienceOrDefault()),
		Agents:          reportable(in.Config.Tools),
		Projects:        len(in.Config.Repos),
		SyncedProjects:  in.SyncedProjects,
		OpenCommissions: in.Counts.OpenCommissions,
		OpenSessions:    in.Counts.OpenSessions,
		Month:           in.Now.Format(wire.MonthLayout),
		CostMicros:      max(in.Counts.CostMicros, 0),
		CostByTool:      costByTool(in.Counts.CostByTool),
	}
}

// clip cuts s to wire.MaxTelemetryText bytes, dropping a character the cut splits.
func clip(s string) string {
	if len(s) <= wire.MaxTelemetryText {
		return s
	}
	return strings.ToValidUTF8(s[:wire.MaxTelemetryText], "")
}

// reportable is names sorted, once each, without those over wire.MaxTelemetryText bytes, and at
// most wire.MaxTelemetryEntries of them.
func reportable(names []string) []string {
	out := slices.DeleteFunc(append([]string{}, names...), func(n string) bool { return len(n) > wire.MaxTelemetryText })
	slices.Sort(out)
	out = slices.Compact(out)
	return out[:min(len(out), wire.MaxTelemetryEntries)]
}

// costByTool is the spend of the reportable tools.
func costByTool(by map[string]int64) map[string]int64 {
	out := map[string]int64{}
	for _, tool := range reportable(slices.Collect(maps.Keys(by))) {
		out[tool] = max(by[tool], 0)
	}
	return out
}

// macOSVersion is the version sw_vers reports, "" when it cannot tell.
func macOSVersion() string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "sw_vers", "-productVersion").Output()
	if err != nil {
		slog.Warn("the usage report goes without the macOS version: sw_vers failed", "err", err)
		return ""
	}
	return strings.TrimSpace(string(out))
}

// report is this Mac's usage report at now.
func (a *Agent) report(cfg config.Config, machine string, synced int, now time.Time) (wire.Telemetry, error) {
	counts, err := a.o.Local.UsageCounts(now)
	if err != nil {
		return wire.Telemetry{}, fmt.Errorf("counting usage for the usage report: %w", err)
	}
	return buildTelemetry(telemetryInput{MachineID: machine, AppVersion: version.Version, OSVersion: a.o.OSVersion(),
		Arch: runtime.GOARCH, Config: cfg, SyncedProjects: synced, Counts: counts, Now: now}), nil
}

// sendTelemetry sends the usage report when the cloud last took one TelemetryEvery ago or more.
// A failure is logged once until a report goes through again; it never fails the pass, and the
// next pass tries again.
func (a *Agent) sendTelemetry(ctx context.Context, c *client, cfg config.Config, machine string, synced int) {
	now := a.o.Now()
	a.stateMu.Lock()
	due := now.Sub(a.telemetry.sentAt) >= a.o.TelemetryEvery
	a.stateMu.Unlock()
	if !due {
		return
	}
	rep, err := a.report(cfg, machine, synced, now)
	if err == nil {
		err = c.putTelemetry(ctx, rep)
	}
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	switch {
	case err == nil:
		a.telemetry = telemetryState{sentAt: now}
	case err.Error() != a.telemetry.logged:
		slog.Warn("cloud usage report not sent", "err", err)
		a.telemetry.logged = err.Error()
	}
}

// Telemetry is the usage report as this Mac would send it now, made even when it is signed out,
// with whether it is signed in and when the cloud last took one. It calls nothing remote.
func (a *Agent) Telemetry() (TelemetryPreview, error) {
	cfg, err := a.o.Store.LoadConfig()
	if err != nil {
		return TelemetryPreview{}, fmt.Errorf("loading the settings: %w", err)
	}
	_, signedIn, err := a.o.Tokens.Load()
	if err != nil {
		return TelemetryPreview{}, fmt.Errorf("reading the cloud sign-in: %w", err)
	}
	machine, err := a.machineID()
	if err != nil {
		return TelemetryPreview{}, fmt.Errorf("reading the machine id: %w", err)
	}
	synced, _ := a.resolveRepos(cfg) // the passes log the repos that cannot sync, not every preview
	rep, err := a.report(cfg, machine, len(synced), a.o.Now())
	if err != nil {
		return TelemetryPreview{}, err
	}
	est, err := a.estimatesPreview()
	if err != nil {
		return TelemetryPreview{}, err
	}
	p := TelemetryPreview{SignedIn: signedIn, Report: rep, Estimates: est}
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	if sent := a.telemetry.sentAt; !sent.IsZero() {
		p.LastSentAt = &sent
	}
	return p, nil
}
