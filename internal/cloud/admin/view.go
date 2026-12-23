package admin

import (
	"bytes"
	"cmp"
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/nickreck/guild/internal/cloud/wire"
)

// The messages a sign-in that cannot go on ends with.
const (
	SignInExpired = "The code expired before it was entered. Start again to get a new one."
	SignInDenied  = "The sign-in was refused on GitHub. Start again to try once more."
)

//go:embed templates/*.html
var templateFiles embed.FS

// views are the page's fragments, parsed once; they are never changed after.
var views = template.Must(template.New("").Funcs(template.FuncMap{"num": num}).ParseFS(templateFiles, "templates/*.html"))

// FromPage reports whether the page's htmx sent r: it sends HX-Request, a header a browser
// must ask the service about before sending it from another site, so no other site can post a
// plain form to the routes that check it.
func FromPage(r *http.Request) bool { return r.Header.Get("HX-Request") == "true" }

// render answers with the named view of data, all of it or, when it fails, nothing.
func render(w http.ResponseWriter, name string, data any) error {
	var b bytes.Buffer
	if err := views.ExecuteTemplate(&b, name, data); err != nil {
		return fmt.Errorf("rendering %s: %w", name, err)
	}
	write(w, name, "text/html; charset=utf-8", b.Bytes())
	return nil
}

// Dashboard answers with the statistics: the tiles, the charts and the tables of s, and the
// users.
func Dashboard(w http.ResponseWriter, s wire.AdminSummary, users []wire.AdminUser) error {
	return render(w, "dashboard", dashboardView(s, users))
}

// SignInCode is a started sign-in: the code to enter, where to enter it, and how often to ask
// whether it was.
type SignInCode struct {
	DeviceCode      string
	UserCode        string
	VerificationURI string
	Interval        time.Duration
}

// SignInStarted answers with the code card of c and the poller that asks after its Interval.
func SignInStarted(w http.ResponseWriter, c SignInCode) error {
	return render(w, "signin-code", codeView{UserCode: c.UserCode, VerificationURI: c.VerificationURI,
		Link: httpsLink(c.VerificationURI), Poll: pollView{c.DeviceCode, wholeSeconds(c.Interval)}})
}

// SignInPending answers with the poller alone, which asks about deviceCode again after interval.
func SignInPending(w http.ResponseWriter, deviceCode string, interval time.Duration) error {
	return render(w, "signin-poll", pollView{deviceCode, wholeSeconds(interval)})
}

// SignInEnded answers with the end of a sign-in that cannot go on, in place of the whole code
// card: why, and a button to start again.
func SignInEnded(w http.ResponseWriter, why string) error {
	w.Header().Set("HX-Retarget", "#signin-body")
	w.Header().Set("HX-Reswap", "innerHTML")
	return render(w, "signin-ended", why)
}

// SignedIn answers a finished sign-in: the poller goes, and the page gets token in the
// guild:signed-in event of the HX-Trigger header, never in the body.
func SignedIn(w http.ResponseWriter, token string) error {
	trigger, err := json.Marshal(map[string]any{"guild:signed-in": map[string]string{"token": token}})
	if err != nil {
		return fmt.Errorf("signed-in event: %w", err)
	}
	w.Header().Set("HX-Trigger", string(trigger))
	write(w, "signed-in", "text/html; charset=utf-8", nil)
	return nil
}

// codeView is the code card of a started sign-in. Link is VerificationURI when it is https, and
// empty when it must be shown as text only.
type codeView struct {
	UserCode, VerificationURI, Link string
	Poll                            pollView
}

// pollView is the form that asks once, after Seconds, whether DeviceCode was entered.
type pollView struct {
	DeviceCode string
	Seconds    int64
}

func wholeSeconds(d time.Duration) int64 { return int64(d / time.Second) }

// httpsLink is uri when it is an https URL with a host, else empty: GitHub's answer is only
// linked when it cannot run code or leave the web.
func httpsLink(uri string) string {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return ""
	}
	return u.String()
}

// dashboard is what the dashboard view shows.
type dashboard struct {
	Updated     string
	Tiles       []tile
	Versions    *chart
	Daily       *chart
	DailyTable  table
	Agents      table
	Audiences   table
	SpendPeriod string
	Spend       table
	Users       table
}

// tile is one headline number with its label and a note on what it counts.
type tile struct{ Label, Value, Note string }

// table is a table of text cells, or Empty when it has no rows.
type table struct {
	Columns []heading
	Rows    [][]cell
	Empty   string
}

// heading is a column's heading; a numeric column is right-aligned with tabular figures.
type heading struct {
	Text    string
	Numeric bool
}

// cell is one table cell.
type cell struct {
	Text    string
	Numeric bool
}

// column is a column of a table of Ts: its heading and the text of its cell in each row.
type column[T any] struct {
	heading
	text func(T) string
}

// newTable builds a table of rows, shown as empty when there are none.
func newTable[T any](columns []column[T], rows []T, empty string) table {
	t := table{Empty: empty}
	for _, c := range columns {
		t.Columns = append(t.Columns, c.heading)
	}
	for _, r := range rows {
		cells := make([]cell, len(columns))
		for i, c := range columns {
			cells[i] = cell{Text: c.text(r), Numeric: c.Numeric}
		}
		t.Rows = append(t.Rows, cells)
	}
	return t
}

// noReports is what an empty table says.
const noReports = "No reports yet."

// toolSpend is one agent tool's estimated spend this month.
type toolSpend struct {
	tool   string
	micros int64
}

// spendByTool is the spend of each tool, largest first, then by name.
func spendByTool(byTool map[string]int64) []toolSpend {
	spend := make([]toolSpend, 0, len(byTool))
	for _, tool := range slices.Sorted(maps.Keys(byTool)) {
		spend = append(spend, toolSpend{tool, byTool[tool]})
	}
	slices.SortStableFunc(spend, func(a, b toolSpend) int { return cmp.Compare(b.micros, a.micros) })
	return spend
}

func dashboardView(s wire.AdminSummary, users []wire.AdminUser) dashboard {
	period := "estimated, " + formatMonth(s.CostMonth.Month) + " (UTC)"
	return dashboard{
		Updated: formatTime(s.AsOf),
		Tiles: []tile{
			{"Live now", formatInt(s.LiveUsers), plural(s.LiveMachines, "machine", "machines") + ", last 10 minutes"},
			{"Users (ever)", formatInt(s.Users), "every account that reported"},
			{"Active 7 days", formatInt(s.Active7d), "users, last 7 days"},
			{"Active 30 days", formatInt(s.Active30d), "users, last 30 days"},
			{"Machines (ever)", formatInt(s.Machines), "every machine that reported"},
			{"Projects", formatInt(s.Projects), formatInt(s.SyncedProjects) + " synced, machines seen in 30 days"},
			{"Spend this month", formatUSD(s.CostMonth.Micros), period},
		},
		Versions: versionsChart(s.Versions),
		Daily:    dailyChart(s.DailyActive),
		DailyTable: newTable([]column[wire.DayCount]{
			{heading{"Day (UTC)", false}, func(d wire.DayCount) string { return formatDay(d.Day) }},
			{heading{"Users", true}, func(d wire.DayCount) string { return formatInt(d.Users) }},
		}, s.DailyActive, noReports),
		Agents: newTable([]column[wire.AgentCount]{
			{heading{"Agent", false}, func(a wire.AgentCount) string { return a.Agent }},
			{heading{"Machines", true}, func(a wire.AgentCount) string { return formatInt(a.Machines) }},
		}, s.Agents, noReports),
		Audiences: newTable([]column[wire.AudienceCount]{
			{heading{"Audience", false}, func(a wire.AudienceCount) string { return audienceName(a.Audience) }},
			{heading{"Machines", true}, func(a wire.AudienceCount) string { return formatInt(a.Machines) }},
		}, s.Audiences, noReports),
		SpendPeriod: period,
		Spend: newTable([]column[toolSpend]{
			{heading{"Agent", false}, func(t toolSpend) string { return t.tool }},
			{heading{"Spend", true}, func(t toolSpend) string { return formatUSD(t.micros) }},
		}, spendByTool(s.CostMonth.ByTool), "No spend reported this month."),
		Users: newTable([]column[wire.AdminUser]{
			{heading{"GitHub login", false}, func(u wire.AdminUser) string { return u.Login }},
			{heading{"Machines", true}, func(u wire.AdminUser) string { return formatInt(u.Machines) }},
			{heading{"Version", false}, func(u wire.AdminUser) string { return versionName(u.AppVersion) }},
			{heading{"Last seen", false}, func(u wire.AdminUser) string { return formatTime(u.LastSeen) }},
			{heading{"Projects", true}, func(u wire.AdminUser) string { return formatInt(u.Projects) }},
			{heading{"Spend this month", true}, func(u wire.AdminUser) string { return formatUSD(u.CostMonthMicros) }},
		}, users, noReports),
	}
}
