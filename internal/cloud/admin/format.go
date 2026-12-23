package admin

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// formatInt writes n with a comma between each group of three digits: 1234567 is "1,234,567".
func formatInt[N ~int | ~int64](n N) string {
	digits := strconv.FormatInt(int64(n), 10)
	sign := ""
	if n < 0 {
		sign, digits = "-", digits[1:]
	}
	var b strings.Builder
	b.WriteString(sign)
	for i, d := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(d)
	}
	return b.String()
}

// formatUSD writes micro-dollars as dollars and cents, rounded half away from zero: 1234567890
// is "$1,234.57".
func formatUSD(micros int64) string {
	sign := ""
	if micros < 0 {
		sign, micros = "-", -micros
	}
	cents := (micros + 5_000) / 10_000
	return fmt.Sprintf("%s$%s.%02d", sign, formatInt(cents/100), cents%100)
}

// plural is n and the noun that agrees with it: "1 machine", "2 machines".
func plural(n int, one, many string) string {
	if n == 1 {
		return formatInt(n) + " " + one
	}
	return formatInt(n) + " " + many
}

// formatDay writes a UTC day (YYYY-MM-DD) as "Dec 23"; anything else is shown as it is.
func formatDay(day string) string {
	t, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return day
	}
	return t.Format("Jan 2")
}

// formatMonth writes a month (YYYY-MM) as "December 2026"; anything else is shown as it is.
func formatMonth(month string) string {
	t, err := time.Parse("2006-01", month)
	if err != nil {
		return month
	}
	return t.Format("January 2006")
}

// formatTime writes a moment in UTC, and says so: "Dec 23, 14:05 UTC".
func formatTime(t time.Time) string { return t.UTC().Format("Jan 2, 15:04") + " UTC" }

// audienceNames are the names the setup wizard gives each audience.
var audienceNames = map[string]string{"engineer": "Engineer", "domain_expert": "Domain expert", "": "Not set"}

// audienceName is the name of an audience setting, or the setting itself when it is not known.
func audienceName(audience string) string {
	if name, ok := audienceNames[audience]; ok {
		return name
	}
	return audience
}

// versionName is an app version, or "Unknown" for a report that gave none.
func versionName(version string) string {
	if version == "" {
		return "Unknown"
	}
	return version
}
