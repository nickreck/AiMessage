package admin

import (
	"testing"
	"time"
)

func TestFormatInt(t *testing.T) {
	for n, want := range map[int64]string{0: "0", 7: "7", 999: "999", 1000: "1,000", 1234: "1,234",
		123456: "123,456", 1234567: "1,234,567", -1234: "-1,234", -12: "-12"} {
		if got := formatInt(n); got != want {
			t.Errorf("formatInt(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestFormatUSD(t *testing.T) {
	for micros, want := range map[int64]string{0: "$0.00", 100: "$0.00", 4_999: "$0.00", 5_000: "$0.01",
		1_500_107: "$1.50", 1_234_560_000: "$1,234.56", 1_234_567_890: "$1,234.57", 12_345_678_900_000: "$12,345,678.90",
		-2_500_000: "-$2.50"} {
		if got := formatUSD(micros); got != want {
			t.Errorf("formatUSD(%d) = %q, want %q", micros, got, want)
		}
	}
}

func TestPlural(t *testing.T) {
	for n, want := range map[int]string{0: "0 machines", 1: "1 machine", 2: "2 machines", 1200: "1,200 machines"} {
		if got := plural(n, "machine", "machines"); got != want {
			t.Errorf("plural(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestFormatDayAndMonth(t *testing.T) {
	for day, want := range map[string]string{"2026-12-23": "Dec 23", "2023-11-04": "Nov 4", "not a day": "not a day"} {
		if got := formatDay(day); got != want {
			t.Errorf("formatDay(%q) = %q, want %q", day, got, want)
		}
	}
	for month, want := range map[string]string{"2026-12": "December 2026", "2023-01": "January 2023", "": ""} {
		if got := formatMonth(month); got != want {
			t.Errorf("formatMonth(%q) = %q, want %q", month, got, want)
		}
	}
}

// A time is shown in UTC wherever it was taken, and says so.
func TestFormatTimeIsUTC(t *testing.T) {
	tokyo := time.FixedZone("JST", 9*60*60)
	for at, want := range map[time.Time]string{
		time.Date(2026, 12, 23, 14, 5, 0, 0, time.UTC): "Dec 23, 14:05 UTC",
		time.Date(2026, 12, 24, 8, 5, 59, 0, tokyo):    "Dec 23, 23:05 UTC",
		time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC):    "Jan 2, 00:00 UTC",
	} {
		if got := formatTime(at); got != want {
			t.Errorf("formatTime(%v) = %q, want %q", at, got, want)
		}
	}
}

func TestNames(t *testing.T) {
	for audience, want := range map[string]string{"engineer": "Engineer", "domain_expert": "Domain expert",
		"": "Not set", "pilot": "pilot"} {
		if got := audienceName(audience); got != want {
			t.Errorf("audienceName(%q) = %q, want %q", audience, got, want)
		}
	}
	if got := versionName(""); got != "Unknown" {
		t.Errorf("versionName(\"\") = %q", got)
	}
	if got := versionName("3.12.0"); got != "3.12.0" {
		t.Errorf("versionName(3.12.0) = %q", got)
	}
}
