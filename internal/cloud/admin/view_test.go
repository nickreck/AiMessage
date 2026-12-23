package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/cloud/wire"
)

const hostile = `<script>alert(1)</script>"`

// answered checks rec is a whole HTML answer under the page's policy and returns its body.
func answered(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	h := rec.Header()
	if rec.Code != http.StatusOK || h.Get("Content-Type") != "text/html; charset=utf-8" ||
		h.Get("Content-Security-Policy") != ContentSecurityPolicy || h.Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("answered %d with %v", rec.Code, h)
	}
	return rec.Body.String()
}

func summary() wire.AdminSummary {
	days := make([]wire.DayCount, 30)
	for i := range days {
		days[i] = wire.DayCount{Day: time.Date(2026, 11, 24+i, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)}
	}
	days[29].Users = 1234
	return wire.AdminSummary{
		AsOf:  time.Date(2026, 12, 23, 14, 5, 0, 0, time.UTC),
		Users: 4321, Machines: 5678, LiveUsers: 12, LiveMachines: 1, Active7d: 345, Active30d: 1234,
		Versions:  []wire.VersionCount{{Version: "3.12.0", Machines: 30}, {Version: hostile, Machines: 2}},
		Agents:    []wire.AgentCount{{Agent: "claude", Machines: 31}, {Agent: hostile, Machines: 1}},
		Audiences: []wire.AudienceCount{{Audience: "engineer", Machines: 20}, {Audience: "domain_expert", Machines: 9}, {Audience: "", Machines: 3}},
		Projects:  2002, SyncedProjects: 1001,
		CostMonth: wire.CostMonth{Month: "2026-12", Micros: 1_234_560_000,
			ByTool: map[string]int64{"codex": 400_000, "claude": 9_000_000, "grok": 100}},
		DailyActive: days,
	}
}

func users() []wire.AdminUser {
	return []wire.AdminUser{
		{Login: "Alice", Machines: 2, AppVersion: "3.12.0", LastSeen: time.Date(2026, 12, 23, 13, 0, 0, 0, time.UTC),
			Projects: 5, CostMonthMicros: 1_500_000},
		{Login: hostile, Machines: 1, AppVersion: "", LastSeen: time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)},
	}
}

func dashboardHTML(t *testing.T, s wire.AdminSummary, u []wire.AdminUser) string {
	t.Helper()
	rec := httptest.NewRecorder()
	if err := Dashboard(rec, s, u); err != nil {
		t.Fatal(err)
	}
	return answered(t, rec)
}

// squeeze joins the text of html with single spaces, so a test can look for a tile's or a row's
// words in order.
func squeeze(html string) string {
	text := regexp.MustCompile(`<[^>]*>`).ReplaceAllString(html, " ")
	return strings.Join(strings.Fields(text), " ")
}

func TestDashboardShowsEveryNumber(t *testing.T) {
	page := dashboardHTML(t, summary(), users())
	text := squeeze(page)
	for _, want := range []string{
		"Updated Dec 23, 14:05 UTC",
		"Live now 12 1 machine, last 10 minutes",
		"Users (ever) 4,321 every account that reported",
		"Active 7 days 345 users, last 7 days",
		"Active 30 days 1,234 users, last 30 days",
		"Machines (ever) 5,678 every machine that reported",
		"Projects 2,002 1,001 synced, machines seen in 30 days",
		"Spend this month $1,234.56 estimated, December 2026 (UTC)",
		"3.12.0: 30 machines",
		"Dec 23: 1,234 users",
		"Day (UTC) Users Nov 24 0",
		"Dec 23 1,234",
		"Agent Machines claude 31",
		"Audience Machines Engineer 20 Domain expert 9 Not set 3",
		"Spend by agent estimated, December 2026 (UTC)",
		"Agent Spend claude $9.00 codex $0.40 grok $0.00",
		"Alice 2 3.12.0 Dec 23, 13:00 UTC 5 $1.50",
		"1 Unknown Dec 1, 09:30 UTC 0 $0.00",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the dashboard does not show %q:\n%s", want, text)
		}
	}
	if !strings.Contains(page, `<span id="updated" class="muted" hx-swap-oob="true">`) {
		t.Errorf("the update time is not swapped into the header")
	}
	if !strings.Contains(page, `<td class="num">1,234</td>`) || !strings.Contains(page, `<th scope="col" class="num">Machines</th>`) {
		t.Errorf("numbers are not in numeric cells")
	}
}

// Every value from the reports is text: a login, version or agent that looks like markup is
// shown as it is and runs nothing.
func TestDashboardEscapesReportedText(t *testing.T) {
	page := dashboardHTML(t, summary(), users())
	if strings.Contains(page, "<script") || strings.Contains(page, `"<`) {
		t.Fatalf("reported text reached the page as markup:\n%s", page)
	}
	escaped := "&lt;script&gt;alert(1)&lt;/script&gt;&#34;"
	if n := strings.Count(page, escaped); n != 3 { // the version's title, the agent and the login
		t.Errorf("the hostile text is escaped %d times, want 3:\n%s", n, page)
	}
	if !strings.Contains(page, `>&lt;script&gt;alert(1…</text>`) {
		t.Errorf("the hostile version's label is not escaped and cut")
	}
}

func TestDashboardEmptyStates(t *testing.T) {
	s := wire.AdminSummary{CostMonth: wire.CostMonth{Month: "2026-12"}, Versions: []wire.VersionCount{},
		Agents: []wire.AgentCount{}, Audiences: []wire.AudienceCount{}}
	text := squeeze(dashboardHTML(t, s, nil))
	for _, want := range []string{"App versions machines seen in the last 30 days No reports in the last 30 days.",
		"Show as a table No reports yet.", "Agents machines seen in the last 30 days No reports yet.",
		"Audience machines seen in the last 30 days No reports yet.", "No spend reported this month.",
		"Users most recently seen first No reports yet.", "Spend this month $0.00"} {
		if !strings.Contains(text, want) {
			t.Errorf("the empty dashboard does not show %q:\n%s", want, text)
		}
	}
}

func TestSpendByToolIsLargestFirst(t *testing.T) {
	got := spendByTool(map[string]int64{"b": 5, "a": 5, "c": 9, "d": 1})
	want := []toolSpend{{"c", 9}, {"a", 5}, {"b", 5}, {"d", 1}}
	if len(got) != len(want) {
		t.Fatalf("spend %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("spend %v, want %v", got, want)
		}
	}
}

func signInHTML(t *testing.T, c SignInCode) string {
	t.Helper()
	rec := httptest.NewRecorder()
	if err := SignInStarted(rec, c); err != nil {
		t.Fatal(err)
	}
	return answered(t, rec)
}

// Only an https link to GitHub is linked; anything else is shown as text to copy.
func TestSignInLinksOnlyHTTPS(t *testing.T) {
	page := signInHTML(t, SignInCode{DeviceCode: "dev-1", UserCode: "ABCD-1234",
		VerificationURI: "https://github.com/login/device", Interval: 5 * time.Second})
	if !strings.Contains(page, `<a href="https://github.com/login/device" target="_blank" rel="noopener noreferrer">Open GitHub to enter the code</a>`) {
		t.Errorf("the https page is not linked:\n%s", page)
	}
	for _, uri := range []string{"javascript:alert(1)", "http://github.com/login/device", "https:///nohost", "github.com/login/device"} {
		page := signInHTML(t, SignInCode{DeviceCode: "dev-1", UserCode: "ABCD-1234", VerificationURI: uri, Interval: 5 * time.Second})
		if strings.Contains(page, "<a ") || strings.Contains(page, "href") {
			t.Errorf("%q is linked:\n%s", uri, page)
		}
		if !strings.Contains(page, "<p>"+uri+"</p>") {
			t.Errorf("%q is not shown as text:\n%s", uri, page)
		}
	}
	if httpsLink("https://github.com/login/device") != "https://github.com/login/device" || httpsLink("%zz") != "" {
		t.Errorf("httpsLink is wrong")
	}
}

func TestSignInCardAndPoller(t *testing.T) {
	page := signInHTML(t, SignInCode{DeviceCode: "dev-" + hostile, UserCode: "ABCD-1234",
		VerificationURI: "https://github.com/login/device", Interval: 7*time.Second + 900*time.Millisecond})
	if !strings.Contains(squeeze(page), "Enter this code on GitHub: ABCD-1234") {
		t.Errorf("no code shown:\n%s", page)
	}
	code := `value="dev-&lt;script&gt;alert(1)&lt;/script&gt;&#34;"`
	if strings.Count(page, "dev-") != 1 || !strings.Contains(page, `<input type="hidden" name="device_code" `+code+`>`) {
		t.Errorf("the device code is not only in its hidden input:\n%s", page)
	}
	if !strings.Contains(page, `<form hx-post="/admin/signin/poll" hx-trigger="load delay:7s" hx-swap="outerHTML">`) ||
		!strings.Contains(page, `<input type="hidden" name="interval" value="7">`) {
		t.Errorf("the poller does not wait the interval:\n%s", page)
	}

	rec := httptest.NewRecorder()
	if err := SignInPending(rec, "dev-2", 10*time.Second); err != nil {
		t.Fatal(err)
	}
	pending := answered(t, rec)
	if !strings.HasPrefix(pending, `<form hx-post="/admin/signin/poll" hx-trigger="load delay:10s"`) ||
		!strings.Contains(pending, `name="device_code" value="dev-2"`) || strings.Contains(pending, "ABCD") {
		t.Errorf("pending poller:\n%s", pending)
	}
}

func TestSignInEnded(t *testing.T) {
	rec := httptest.NewRecorder()
	if err := SignInEnded(rec, SignInExpired); err != nil {
		t.Fatal(err)
	}
	page := answered(t, rec)
	if rec.Header().Get("HX-Retarget") != "#signin-body" || rec.Header().Get("HX-Reswap") != "innerHTML" {
		t.Errorf("the end does not replace the card: %v", rec.Header())
	}
	if !strings.Contains(page, "<p>"+SignInExpired+"</p>") ||
		!strings.Contains(page, `<button type="button" hx-post="/admin/signin" hx-target="#signin-body">Start again</button>`) {
		t.Errorf("ended:\n%s", page)
	}
}

// The token reaches the page only in the HX-Trigger event, built as JSON whatever it holds.
func TestSignedInSendsTheTokenInTheTrigger(t *testing.T) {
	rec := httptest.NewRecorder()
	token := `gho_"x\y</script>`
	if err := SignedIn(rec, token); err != nil {
		t.Fatal(err)
	}
	if body := answered(t, rec); body != "" {
		t.Errorf("signed-in body %q", body)
	}
	var trigger map[string]struct{ Token string }
	if err := json.Unmarshal([]byte(rec.Header().Get("HX-Trigger")), &trigger); err != nil {
		t.Fatalf("HX-Trigger %q: %v", rec.Header().Get("HX-Trigger"), err)
	}
	if len(trigger) != 1 || trigger["guild:signed-in"].Token != token {
		t.Errorf("HX-Trigger %q", rec.Header().Get("HX-Trigger"))
	}
}

func TestFromPage(t *testing.T) {
	for value, want := range map[string]bool{"true": true, "": false, "false": false, "1": false} {
		r := httptest.NewRequest(http.MethodPost, "/admin/signin", nil)
		if value != "" {
			r.Header.Set("HX-Request", value)
		}
		if got := FromPage(r); got != want {
			t.Errorf("HX-Request %q: FromPage %v, want %v", value, got, want)
		}
	}
}
