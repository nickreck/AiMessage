package admin

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/cloud/wire"
)

// The golden paths are what the dashboard's JavaScript drew for the same numbers.
func TestBarAndColumnPaths(t *testing.T) {
	for _, tc := range []struct{ got, want string }{
		{barPath(120, 6, 412, 16), "M120 6H528Q532 6 532 10V18Q532 22 528 22H120Z"},
		{barPath(120, 6, 3, 16), "M120 6H121.5Q123 6 123 7.5V20.5Q123 22 121.5 22H120Z"},
		{barPath(120, 34, 137.33333333333334, 16),
			"M120 34H253.33333333333337Q257.33333333333337 34 257.33333333333337 38V46Q257.33333333333337 50 253.33333333333337 50H120Z"},
		{columnPath(41.6, 176, 14.666666666666666, 53.333333333333336),
			"M41.6 176V126.66666666666666Q41.6 122.66666666666666 45.6 122.66666666666666H52.266666666666666Q56.266666666666666 122.66666666666666 56.266666666666666 126.66666666666666V176Z"},
		{columnPath(40, 176, 24, 2), "M40 176V176Q40 174 42 174H62Q64 174 64 176V176Z"},
	} {
		if tc.got != tc.want {
			t.Errorf("path\n got %s\nwant %s", tc.got, tc.want)
		}
	}
}

func TestNiceStep(t *testing.T) {
	for peak, want := range map[int]int{0: 1, 1: 1, 4: 1, 7: 2, 100: 50, 1000: 500, 1234: 500} {
		if got := niceStep(peak); got != want {
			t.Errorf("niceStep(%d) = %d, want %d", peak, got, want)
		}
	}
}

func versionCounts(n int) []wire.VersionCount {
	vs := make([]wire.VersionCount, n)
	for i := range vs {
		vs[i] = wire.VersionCount{Version: fmt.Sprintf("3.%d.0", n-i), Machines: n - i}
	}
	return vs
}

func TestVersionsWithOther(t *testing.T) {
	ten := versionCounts(10)
	if got := versionsWithOther(ten, 10); !reflect.DeepEqual(got, ten) {
		t.Errorf("10 versions became %v", got)
	}
	eleven := versionCounts(11)
	got := versionsWithOther(eleven, 10)
	want := append(versionCounts(11)[:9], wire.VersionCount{Version: "Other", Machines: 2 + 1})
	if !reflect.DeepEqual(got, want) {
		t.Errorf("11 versions became\n%v, want\n%v", got, want)
	}
	if !reflect.DeepEqual(eleven, versionCounts(11)) {
		t.Errorf("folding changed its input: %v", eleven)
	}
}

func TestShortLabel(t *testing.T) {
	sixteen := strings.Repeat("a", 16)
	for label, want := range map[string]string{sixteen: sixteen, sixteen + "b": strings.Repeat("a", 15) + "…",
		strings.Repeat("é", 17): strings.Repeat("é", 15) + "…", "": ""} {
		if got := shortLabel(label); got != want {
			t.Errorf("shortLabel(%q) = %q, want %q", label, got, want)
		}
	}
}

func TestVersionsChart(t *testing.T) {
	if c := versionsChart(nil); c != nil {
		t.Fatalf("no versions drew %+v", c)
	}
	c := versionsChart([]wire.VersionCount{{Version: "3.12.0", Machines: 3}, {Version: "", Machines: 0}})
	if c.Height != 56 || len(c.Marks) != 2 || c.Lines[0] != (line{Class: "axis", X1: 120, X2: 120, Y2: 56}) {
		t.Fatalf("chart %+v", c)
	}
	full, zero := c.Marks[0], c.Marks[1]
	if full.Title != "3.12.0: 3 machines" || full.Bar != barPath(120, 6, 392, 16) ||
		full.Texts[1] != (text{Class: "value", X: 518, Y: 14, Text: "3"}) {
		t.Errorf("full bar %+v", full)
	}
	if zero.Title != "Unknown: 0 machines" || zero.Bar != "" || zero.Texts[0].Text != "Unknown" {
		t.Errorf("a zero value drew %+v", zero)
	}
	if n := len(versionsChart(versionCounts(12)).Marks); n != maxVersionBars {
		t.Errorf("12 versions drew %d bars", n)
	}
}

func TestDailyChart(t *testing.T) {
	days := make([]wire.DayCount, 30)
	for i := range days {
		days[i] = wire.DayCount{Day: fmt.Sprintf("2026-11-%02d", i+1)}
	}
	days[29].Users = 7
	c := dailyChart(days)
	// A peak of 7 is ticked in steps of 2 up to 8.
	var ticks []string
	for _, tx := range c.Texts {
		if tx.Anchor == "end" && tx.X == 34 {
			ticks = append(ticks, tx.Text)
		}
	}
	if !reflect.DeepEqual(ticks, []string{"0", "2", "4", "6", "8"}) || len(c.Lines) != 5 || c.Lines[0].Class != "axis" {
		t.Errorf("ticks %v, lines %+v", ticks, c.Lines)
	}
	var labels []string
	for _, tx := range c.Texts {
		if tx.Y == 192 {
			labels = append(labels, tx.Text+"/"+tx.Anchor)
		}
	}
	if want := []string{"Nov 2/middle", "Nov 9/middle", "Nov 16/middle", "Nov 23/middle", "Nov 30/end"}; !reflect.DeepEqual(labels, want) {
		t.Errorf("day labels %v, want %v", labels, want)
	}
	slot := 520 / float64(len(days))
	last := c.Texts[len(c.Texts)-1]
	if last != (text{Class: "value", X: 40 + 29.5*slot, Y: 176 - 140 - 6, Anchor: "middle", Text: "7"}) {
		t.Errorf("last value %+v", last)
	}
	if c.Marks[0].Bar != "" || c.Marks[0].Title != "Nov 1: 0 users" || c.Marks[29].Title != "Nov 30: 7 users" {
		t.Errorf("marks %+v / %+v", c.Marks[0], c.Marks[29])
	}
	if c.Marks[29].Bar != columnPath(40+29*slot+1, 176, slot-2, 140) {
		t.Errorf("last column %q", c.Marks[29].Bar)
	}
	if empty := dailyChart(nil); len(empty.Marks) != 0 || len(empty.Lines) != 2 {
		t.Errorf("no days drew %+v", empty)
	}
}
