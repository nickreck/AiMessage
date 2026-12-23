//go:build integration

package cloudsync

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/nickreck/guild/internal/cloud/wire"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/id"
)

// telemetryKeys are the fields of the usage report, exactly as docs/cloud-sync.md lists them.
var telemetryKeys = []string{"agents", "app_version", "arch", "audience", "cost_by_tool", "cost_micros", "machine_id",
	"month", "open_commissions", "open_sessions", "os_version", "projects", "synced_projects"}

func TestBuildTelemetry(t *testing.T) {
	now := time.Date(2026, 12, 22, 15, 0, 0, 0, time.UTC)
	machine := id.New()
	cfg := config.Default()
	cfg.ReposDir = "/Users/someone/Code"
	cfg.Repos = []config.Repo{{Name: "secret-app", Path: "/Users/someone/Code/secret-app"},
		{Name: "payroll", Path: "/Users/someone/work/payroll"}}
	cfg.CloudRepos = []string{"secret-app"}
	cfg.Tools = []string{"grok", "claude"}
	cfg.Audience = config.AudienceDomainExpert
	base := telemetryInput{MachineID: machine, AppVersion: "1.4.0", OSVersion: "15.2", Arch: "arm64", Config: cfg,
		SyncedProjects: 1, Now: now, Counts: UsageCounts{OpenCommissions: 2, OpenSessions: 3, CostMicros: 4_500_000,
			CostByTool: map[string]int64{"claude": 4_000_000, "grok": 500_000}}}
	long := strings.Repeat("é", 40) // 80 bytes
	twenty := map[string]int64{}
	var twentyNames []string
	for i := range 20 {
		name := fmt.Sprintf("tool%02d", 19-i)
		twenty[name] = int64(i)
		twentyNames = append(twentyNames, name)
	}
	var firstSixteen []string
	for i := range 16 {
		firstSixteen = append(firstSixteen, fmt.Sprintf("tool%02d", i))
	}

	for _, c := range []struct {
		name   string
		change func(*telemetryInput)
		want   func(*wire.Telemetry)
	}{
		{name: "as configured", change: func(*telemetryInput) {}, want: func(*wire.Telemetry) {}},
		{name: "texts over the limit are cut on a character", change: func(in *telemetryInput) {
			in.AppVersion, in.OSVersion, in.Arch = long, "x"+long, long
		}, want: func(w *wire.Telemetry) {
			w.AppVersion, w.OSVersion, w.Arch = long[:64], "x"+long[:62], long[:64]
		}},
		{name: "names over the limit are left out", change: func(in *telemetryInput) {
			in.Config.Tools = append(slices.Clone(in.Config.Tools), long)
			in.Counts.CostByTool = map[string]int64{"claude": 4_000_000, "grok": 500_000, long: 9}
		}, want: func(*wire.Telemetry) {}},
		{name: "past 16 agents and tools, the first 16 by name", change: func(in *telemetryInput) {
			in.Config.Tools = twentyNames
			in.Counts.CostByTool = twenty
		}, want: func(w *wire.Telemetry) {
			w.Agents = firstSixteen
			w.CostByTool = map[string]int64{}
			for _, n := range firstSixteen {
				w.CostByTool[n] = twenty[n]
			}
		}},
		{name: "an agent listed twice counts once", change: func(in *telemetryInput) {
			in.Config.Tools = []string{"claude", "grok", "claude"}
		}, want: func(*wire.Telemetry) {}},
		{name: "a negative cost counts as zero", change: func(in *telemetryInput) {
			in.Counts.CostMicros = -1
			in.Counts.CostByTool = map[string]int64{"claude": -5, "grok": 500_000}
		}, want: func(w *wire.Telemetry) {
			w.CostMicros = 0
			w.CostByTool = map[string]int64{"claude": 0, "grok": 500_000}
		}},
		{name: "nothing set but the machine and the time", change: func(in *telemetryInput) {
			*in = telemetryInput{MachineID: machine, Now: now}
		}, want: func(w *wire.Telemetry) {
			*w = wire.Telemetry{MachineID: machine, Audience: config.AudienceEngineer, Agents: []string{}, Month: "2026-12",
				CostByTool: map[string]int64{}}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := base
			in.Config.Tools = slices.Clone(base.Config.Tools)
			in.Counts.CostByTool = maps.Clone(base.Counts.CostByTool)
			c.change(&in)
			want := wire.Telemetry{MachineID: machine, AppVersion: "1.4.0", OSVersion: "15.2", Arch: "arm64",
				Audience: config.AudienceDomainExpert, Agents: []string{"claude", "grok"}, Projects: 2, SyncedProjects: 1,
				OpenCommissions: 2, OpenSessions: 3, Month: "2026-12", CostMicros: 4_500_000,
				CostByTool: map[string]int64{"claude": 4_000_000, "grok": 500_000}}
			c.want(&want)

			got := buildTelemetry(in)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("report\n got %+v\nwant %+v", got, want)
			}
			if err := wire.CheckTelemetry(got); err != nil {
				t.Errorf("the cloud would refuse the report: %v", err)
			}
			for _, s := range []string{got.AppVersion, got.OSVersion, got.Arch} {
				if !utf8.ValidString(s) {
					t.Errorf("%q is not valid UTF-8", s)
				}
			}
			raw, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(raw, &fields); err != nil {
				t.Fatal(err)
			}
			if keys := slices.Sorted(maps.Keys(fields)); !slices.Equal(keys, telemetryKeys) {
				t.Errorf("keys %v, want %v", keys, telemetryKeys)
			}
			for _, private := range []string{"secret-app", "payroll", "/Users", "someone", "Code"} {
				if bytes.Contains(raw, []byte(private)) {
					t.Errorf("the report names %q: %s", private, raw)
				}
			}
		})
	}
}

// usageTap passes every request on to the cloud but keeps the usage reports sent, answering
// them itself with status when it is set.
type usageTap struct {
	mu      sync.Mutex
	status  int
	reports []wire.Telemetry
	answers []int // the status each report got
}

func (u *usageTap) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method != http.MethodPut || r.URL.Path != "/v1/telemetry" {
		return http.DefaultTransport.RoundTrip(r)
	}
	raw, err := io.ReadAll(r.Body)
	_ = r.Body.Close()
	if err != nil {
		return nil, err
	}
	var rep wire.Telemetry
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&rep); err != nil {
		return nil, fmt.Errorf("an unreadable usage report: %w", err)
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	u.mu.Lock()
	status := u.status
	u.mu.Unlock()
	resp := &http.Response{StatusCode: status, Header: http.Header{}, Request: r,
		Body: io.NopCloser(strings.NewReader(`{"error":"the cloud is down"}`))}
	if status == 0 {
		if resp, err = http.DefaultTransport.RoundTrip(r); err != nil {
			return nil, err
		}
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.reports = append(u.reports, rep)
	u.answers = append(u.answers, resp.StatusCode)
	return resp, nil
}

func (u *usageTap) answer(status int) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.status = status
}

// sent returns the reports sent so far and the status each got.
func (u *usageTap) sent() ([]wire.Telemetry, []int) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return slices.Clone(u.reports), slices.Clone(u.answers)
}

// tapUsage sends m's requests through a usageTap. m must not be started yet.
func (m *mac) tapUsage() *usageTap {
	tap := &usageTap{}
	m.o.HTTP = &http.Client{Transport: tap}
	return tap
}

// wantReports fails the test unless the tap saw n reports.
func wantReports(t *testing.T, tap *usageTap, n int, when string) []wire.Telemetry {
	t.Helper()
	reports, _ := tap.sent()
	if len(reports) != n {
		t.Fatalf("%s: %d usage reports, want %d", when, len(reports), n)
	}
	return reports
}

func TestUsageReportIsSentEveryFiveMinutesWhileSignedIn(t *testing.T) {
	w := newWorld(t)
	m := w.newMac("alice")
	m.local.counts = UsageCounts{OpenCommissions: 2, OpenSessions: 5, CostMicros: 1_250_000, CostByTool: map[string]int64{"claude": 1_250_000}}
	tap := m.tapUsage()

	m.sync()
	rep := wantReports(t, tap, 1, "the first pass")[0]
	if _, answers := tap.sent(); answers[0] != http.StatusNoContent {
		t.Errorf("the cloud answered the report %d, want 204", answers[0])
	}
	want := wire.Telemetry{MachineID: m.machine(t), AppVersion: rep.AppVersion, OSVersion: testOSVersion, Arch: rep.Arch,
		Audience: config.AudienceEngineer, Agents: []string{}, Projects: 2, SyncedProjects: 1, OpenCommissions: 2,
		OpenSessions: 5, Month: m.o.Now().Format(wire.MonthLayout), CostMicros: 1_250_000,
		CostByTool: map[string]int64{"claude": 1_250_000}}
	if !reflect.DeepEqual(rep, want) || rep.AppVersion == "" || rep.Arch == "" {
		t.Errorf("report\n got %+v\nwant %+v", rep, want)
	}

	m.sync()
	wantReports(t, tap, 1, "a pass right after")
	m.advance(5*time.Minute - time.Second)
	m.sync()
	wantReports(t, tap, 1, "a pass a second before five minutes")
	m.advance(time.Second)
	m.sync()
	wantReports(t, tap, 2, "a pass five minutes on")
}

func TestNoUsageReportWhenSignedOutOrWithoutACloud(t *testing.T) {
	w := newWorld(t)
	signedOut := w.newMac("")
	signedOutTap := signedOut.tapUsage()
	signedOut.sync()
	wantReports(t, signedOutTap, 0, "never signed in")

	noCloud := w.newMac("alice")
	noCloud.config(func(c *config.Config) { c.CloudURL = "" })
	noCloudTap := noCloud.tapUsage()
	noCloud.sync()
	wantReports(t, noCloudTap, 0, "no cloud address")

	m := w.newMac("alice")
	tap := m.tapUsage()
	m.sync()
	wantReports(t, tap, 1, "signed in")
	if err := m.SignOut(); err != nil {
		t.Fatal(err)
	}
	m.advance(10 * time.Minute)
	m.sync()
	wantReports(t, tap, 1, "after signing out")
}

// captureLogs keeps the message of every log record until the test ends.
func captureLogs(t *testing.T) *logCapture {
	t.Helper()
	h := &logCapture{}
	prev := slog.Default()
	slog.SetDefault(slog.New(h))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return h
}

type logCapture struct {
	mu       sync.Mutex
	messages []string
}

func (h *logCapture) Enabled(context.Context, slog.Level) bool { return true }
func (h *logCapture) WithAttrs([]slog.Attr) slog.Handler       { return h }
func (h *logCapture) WithGroup(string) slog.Handler            { return h }

func (h *logCapture) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.messages = append(h.messages, r.Message)
	return nil
}

// logged returns the messages logged so far.
func (h *logCapture) logged() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.messages)
}

// count is how many records with msg were logged.
func (h *logCapture) count(msg string) int {
	n := 0
	for _, m := range h.logged() {
		if m == msg {
			n++
		}
	}
	return n
}

func TestAFailedUsageReportDoesNotFailThePass(t *testing.T) {
	logs := captureLogs(t)
	logged := func() int { return logs.count("cloud usage report not sent") }
	w := newWorld(t)
	m := w.newMac("alice")
	tap := m.tapUsage()
	tap.answer(http.StatusInternalServerError)

	m.sync() // fails the test if the pass fails
	wantReports(t, tap, 1, "the first pass")
	if st, _ := m.Status(); st.Error != "" {
		t.Errorf("the status shows the report's failure: %q", st.Error)
	}
	if p, err := m.Telemetry(); err != nil || p.LastSentAt != nil {
		t.Errorf("a failed report counts as sent: %+v %v", p, err)
	}
	m.sync()
	wantReports(t, tap, 2, "the next pass tries again")
	if n := logged(); n != 1 {
		t.Errorf("the same failure was logged %d times, want once", n)
	}

	tap.answer(0)
	m.sync()
	if _, answers := tap.sent(); len(answers) != 3 || answers[2] != http.StatusNoContent {
		t.Fatalf("the report once the cloud is back: %v", answers)
	}
	m.sync()
	wantReports(t, tap, 3, "a pass after it went through")
	tap.answer(http.StatusInternalServerError)
	m.advance(5 * time.Minute)
	m.sync()
	if n := logged(); n != 2 {
		t.Errorf("a failure after a success was logged %d times in all, want 2", n)
	}
}

func TestTelemetryPreviewNeedsNoSignIn(t *testing.T) {
	w := newWorld(t)
	m := w.newMac("")
	m.local.counts = UsageCounts{OpenCommissions: 1, OpenSessions: 2, CostMicros: 30, CostByTool: map[string]int64{"grok": 30}}

	p, err := m.Telemetry()
	if err != nil {
		t.Fatal(err)
	}
	if p.SignedIn || p.LastSentAt != nil {
		t.Errorf("signed out: signed_in %v, last_sent_at %v", p.SignedIn, p.LastSentAt)
	}
	r := p.Report
	if r.MachineID != m.machine(t) || r.OSVersion != testOSVersion || r.Projects != 2 || r.SyncedProjects != 1 ||
		r.OpenCommissions != 1 || r.OpenSessions != 2 || r.CostMicros != 30 || r.CostByTool["grok"] != 30 {
		t.Errorf("report %+v", r)
	}
	if err := wire.CheckTelemetry(r); err != nil {
		t.Errorf("the cloud would refuse the report: %v", err)
	}
	if n := w.cloud.GitHub.Requests() + w.oauth.Requests("device_code") + w.oauth.Requests("refresh"); n != 0 {
		t.Errorf("the preview called out %d times", n)
	}

	in := w.newMac("alice")
	in.sync()
	p, err = in.Telemetry()
	if err != nil || !p.SignedIn || p.LastSentAt == nil || p.LastSentAt.After(in.o.Now()) {
		t.Errorf("signed in, after a pass: %+v %v", p, err)
	}
}

// The setup wizard and Settings read the preview often: a repo that cannot sync is logged by the
// passes, never by a preview.
func TestTelemetryPreviewLogsNothing(t *testing.T) {
	logs := captureLogs(t)
	w := newWorld(t)
	m := w.newMac("")
	m.config(func(c *config.Config) {
		c.Repos = append(c.Repos, config.Repo{Name: "elsewhere", Path: gitInit(t, "https://gitlab.com/acme/elsewhere.git")})
		c.CloudRepos = append(c.CloudRepos, "elsewhere")
	})

	p, err := m.Telemetry()
	if err != nil {
		t.Fatal(err)
	}
	if p.Report.Projects != 3 || p.Report.SyncedProjects != 1 {
		t.Errorf("projects %d, synced %d; want 3 and 1", p.Report.Projects, p.Report.SyncedProjects)
	}
	if got := logs.logged(); len(got) != 0 {
		t.Errorf("the preview logged %q", got)
	}
	m.sync()
	if n := logs.count("cloud sync is on for a repo that cannot sync"); n != 1 {
		t.Errorf("a pass warned %d times about the repo that cannot sync, want once", n)
	}
}
