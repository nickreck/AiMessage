package wire

import (
	"fmt"
	"time"
)

// CodeAdmin: the caller lacks admin access to the service's admin repo, which every admin route
// needs (403).
const CodeAdmin = "admin"

// Limits of a usage report.
const (
	// MaxTelemetryText is the longest string in a usage report, in bytes.
	MaxTelemetryText = 64
	// MaxTelemetryEntries is the most agents, and the most tools in cost_by_tool, in a report.
	MaxTelemetryEntries = 16
)

// MonthLayout is the layout of a report's Month, as time.Format reads it: "2006-01".
const MonthLayout = "2006-01"

// Telemetry is the body of PUT /v1/telemetry: the usage counts a signed-in Mac reports, and
// nothing else. It names no repo, path or person; the service adds the account from the sign-in.
type Telemetry struct {
	MachineID  string `json:"machine_id"`
	AppVersion string `json:"app_version"`
	OSVersion  string `json:"os_version"`
	Arch       string `json:"arch"`
	// Audience is engineer or domain_expert.
	Audience string `json:"audience"`
	// Agents names the agent tools switched on.
	Agents []string `json:"agents"`
	// Projects counts the imported repos, SyncedProjects those that sync with the cloud.
	Projects        int `json:"projects"`
	SyncedProjects  int `json:"synced_projects"`
	OpenCommissions int `json:"open_commissions"`
	OpenSessions    int `json:"open_sessions"`
	// Month is the month the costs cover, in MonthLayout.
	Month string `json:"month"`
	// CostMicros is the month's estimated spend so far in micro-dollars, CostByTool the same per
	// agent tool.
	CostMicros int64            `json:"cost_micros"`
	CostByTool map[string]int64 `json:"cost_by_tool"`
}

// CheckTelemetry checks a usage report: a good machine id, no string over MaxTelemetryText
// bytes, at most MaxTelemetryEntries agents and tools, no negative number, and a month in
// MonthLayout.
func CheckTelemetry(t Telemetry) error {
	if err := CheckMachineID(t.MachineID); err != nil {
		return err
	}
	if len(t.Agents) > MaxTelemetryEntries || len(t.CostByTool) > MaxTelemetryEntries {
		return fmt.Errorf("at most %d agents and %d tools", MaxTelemetryEntries, MaxTelemetryEntries)
	}
	texts := []string{t.AppVersion, t.OSVersion, t.Arch, t.Audience, t.Month}
	texts = append(texts, t.Agents...)
	numbers := []int64{int64(t.Projects), int64(t.SyncedProjects), int64(t.OpenCommissions), int64(t.OpenSessions), t.CostMicros}
	for tool, micros := range t.CostByTool {
		texts, numbers = append(texts, tool), append(numbers, micros)
	}
	for _, s := range texts {
		if len(s) > MaxTelemetryText {
			return fmt.Errorf("a text field is over %d bytes", MaxTelemetryText)
		}
	}
	for _, n := range numbers {
		if n < 0 {
			return fmt.Errorf("a count or cost is negative (%d)", n)
		}
	}
	if _, err := time.Parse(MonthLayout, t.Month); err != nil {
		return fmt.Errorf("month %q is not YYYY-MM", t.Month)
	}
	return nil
}

// AdminSummary is GET /v1/admin/summary: the usage reports of every machine, totalled. Versions,
// Agents, Audiences, Projects and SyncedProjects count the machines that reported in the last 30
// days; CostMonth the reports of the current UTC month.
type AdminSummary struct {
	AsOf time.Time `json:"as_of"`
	// Users and Machines count every account and machine that ever reported.
	Users    int `json:"users"`
	Machines int `json:"machines"`
	// LiveUsers and LiveMachines count those that reported in the last 10 minutes.
	LiveUsers    int `json:"live_users"`
	LiveMachines int `json:"live_machines"`
	// Active7d and Active30d count the accounts that reported on one of the last 7 or 30 UTC
	// days, today included.
	Active7d       int             `json:"active_7d"`
	Active30d      int             `json:"active_30d"`
	Versions       []VersionCount  `json:"versions"`
	Agents         []AgentCount    `json:"agents"`
	Audiences      []AudienceCount `json:"audiences"`
	Projects       int             `json:"projects"`
	SyncedProjects int             `json:"synced_projects"`
	CostMonth      CostMonth       `json:"cost_month"`
	// DailyActive is the accounts that reported on each of the last 30 UTC days, oldest first.
	DailyActive []DayCount `json:"daily_active"`
}

// VersionCount is how many machines run an app version. Lists of them are sorted by machines,
// most first, then by version.
type VersionCount struct {
	Version  string `json:"version"`
	Machines int    `json:"machines"`
}

// AgentCount is how many machines have an agent tool switched on, sorted like VersionCount.
type AgentCount struct {
	Agent    string `json:"agent"`
	Machines int    `json:"machines"`
}

// AudienceCount is how many machines are set to an audience, sorted like VersionCount.
type AudienceCount struct {
	Audience string `json:"audience"`
	Machines int    `json:"machines"`
}

// CostMonth is the estimated spend reported for Month (MonthLayout), in micro-dollars, in all
// and per agent tool.
type CostMonth struct {
	Month  string           `json:"month"`
	Micros int64            `json:"micros"`
	ByTool map[string]int64 `json:"by_tool"`
}

// DayCount is how many accounts reported on one UTC day (YYYY-MM-DD).
type DayCount struct {
	Day   string `json:"day"`
	Users int    `json:"users"`
}

// AdminUser is one account in GET /v1/admin/users, which lists the accounts that reported most
// recently first. Login and AppVersion are those of its latest report, CostMonthMicros the
// spend its machines reported for the current UTC month.
type AdminUser struct {
	Login           string    `json:"login"`
	Machines        int       `json:"machines"`
	AppVersion      string    `json:"app_version"`
	LastSeen        time.Time `json:"last_seen"`
	Projects        int       `json:"projects"`
	CostMonthMicros int64     `json:"cost_month_micros"`
}

// AdminSignIn is POST /v1/admin/signin: a GitHub device flow the service started for a browser.
// The browser shows UserCode, sends the user to VerificationURI, and polls with DeviceCode every
// Interval seconds until ExpiresIn seconds have passed.
type AdminSignIn struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURI string `json:"verification_uri"`
	ExpiresIn       int64  `json:"expires_in"`
	Interval        int64  `json:"interval"`
}

// AdminSignInPoll is the body of POST /v1/admin/signin/poll.
type AdminSignInPoll struct {
	DeviceCode string `json:"device_code"`
}

// Sign-in states a poll answers with.
const (
	SignInPending  = "pending"   // the code has not been entered yet
	SignInSlowDown = "slow_down" // polling too often: wait Interval seconds from now on
	SignInDone     = "signed_in" // AccessToken is the user's GitHub token
	SignInExpired  = "expired"   // the code expired; start again
	SignInDenied   = "denied"    // the user refused the sign-in on GitHub
)

// AdminSignInState answers POST /v1/admin/signin/poll. AccessToken is set only when Status is
// SignInDone, Interval only when GitHub gave a new one.
type AdminSignInState struct {
	Status      string `json:"status"`
	AccessToken string `json:"access_token,omitempty"`
	Interval    int64  `json:"interval,omitempty"`
}
