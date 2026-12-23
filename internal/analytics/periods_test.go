//go:build integration

package analytics

import (
	"math"
	"testing"
	"time"
)

// pnow is Friday 18 December 2026, midday.
var pnow = time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

func pd(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

// Every period has a current window (page 0), the one before (page 1) and, for page 1, its own
// previous window (page 2) that the reports compare against. Range and BusinessRange agree.
func TestPeriodWindows(t *testing.T) {
	type win struct{ from, to time.Time }
	for _, tc := range []struct {
		period              string
		page0, page1, page2 win
	}{
		{"day", win{pd(2026, 12, 18), pd(2026, 12, 19)}, win{pd(2026, 12, 17), pd(2026, 12, 18)}, win{pd(2026, 12, 16), pd(2026, 12, 17)}},
		{"week", win{pd(2026, 12, 14), pd(2026, 12, 21)}, win{pd(2026, 12, 7), pd(2026, 12, 14)}, win{pd(2026, 11, 30), pd(2026, 12, 7)}},
		{"month", win{pd(2026, 12, 1), pd(2027, 1, 1)}, win{pd(2026, 11, 1), pd(2026, 12, 1)}, win{pd(2026, 10, 1), pd(2026, 11, 1)}},
		{"quarter", win{pd(2026, 10, 1), pd(2027, 1, 1)}, win{pd(2026, 7, 1), pd(2026, 10, 1)}, win{pd(2026, 4, 1), pd(2026, 7, 1)}},
		{"year", win{pd(2026, 1, 1), pd(2027, 1, 1)}, win{pd(2025, 1, 1), pd(2026, 1, 1)}, win{pd(2024, 1, 1), pd(2025, 1, 1)}},
	} {
		for page, want := range []win{tc.page0, tc.page1, tc.page2} {
			f, to := Range(tc.period, page, pnow)
			if !f.Equal(want.from) || !to.Equal(want.to) {
				t.Errorf("Range(%s, %d) = %v..%v, want %v..%v", tc.period, page, f, to, want.from, want.to)
			}
			bf, bto, err := BusinessRange(tc.period, page, pnow)
			if err != nil || !bf.Equal(want.from) || !bto.Equal(want.to) {
				t.Errorf("BusinessRange(%s, %d) = %v..%v %v, want %v..%v", tc.period, page, bf, bto, err, want.from, want.to)
			}
		}
		// The previous window ends where the current one starts, like with like.
		if !tc.page1.to.Equal(tc.page0.from) || !tc.page2.to.Equal(tc.page1.from) {
			t.Errorf("%s: windows are not back to back", tc.period)
		}
	}
}

// A week starting on Sunday still runs Monday to Monday; a quarter is picked by the month.
func TestPeriodWindowEdges(t *testing.T) {
	sunday := time.Date(2026, 12, 20, 23, 0, 0, 0, time.UTC)
	if f, to := Range("week", 0, sunday); !f.Equal(pd(2026, 12, 14)) || !to.Equal(pd(2026, 12, 21)) {
		t.Errorf("Sunday's week = %v..%v", f, to)
	}
	for m, start := range map[time.Month]time.Month{1: 1, 3: 1, 4: 4, 6: 4, 7: 7, 9: 7, 10: 10, 12: 10} {
		f, _ := Range("quarter", 0, time.Date(2026, m, 15, 0, 0, 0, 0, time.UTC))
		if f.Month() != start || f.Day() != 1 {
			t.Errorf("quarter of month %d starts %v", m, f)
		}
	}
	// Paging a quarter back over a year boundary.
	if f, to := Range("quarter", 4, pnow); !f.Equal(pd(2025, 10, 1)) || !to.Equal(pd(2026, 1, 1)) {
		t.Errorf("quarter page 4 = %v..%v", f, to)
	}
}

// Empty or unknown periods: Range falls back to month, BusinessRange takes empty as month and
// refuses an unknown one.
func TestPeriodDefaults(t *testing.T) {
	mf, mt := Range("month", 0, pnow)
	for _, p := range []string{"", "decade"} {
		if f, to := Range(p, 0, pnow); !f.Equal(mf) || !to.Equal(mt) {
			t.Errorf("Range(%q) = %v..%v, want the month", p, f, to)
		}
	}
	if f, to, err := BusinessRange("", 0, pnow); err != nil || !f.Equal(mf) || !to.Equal(mt) {
		t.Errorf("BusinessRange(\"\") = %v..%v %v", f, to, err)
	}
	if _, _, err := BusinessRange("decade", 0, pnow); err == nil {
		t.Error("an unknown period is refused")
	}
}

// The business and delivery reports build for every period, the previous window is the one
// before, and a one-day window yields finite numbers.
func TestReportsEveryPeriod(t *testing.T) {
	b := newBizEnv(t)
	b.fixture()
	for _, p := range Periods {
		for page := range 2 {
			from, to, _ := BusinessRange(p, page, bnow)
			pfrom, pto, _ := BusinessRange(p, page+1, bnow)
			day := "2006-01-02"
			biz, err := Business(b.st, b.cfg, p, page, bnow)
			if err != nil {
				t.Fatalf("business %s/%d: %v", p, page, err)
			}
			if biz.Period != p || biz.From != from.Format(day) || biz.To != to.AddDate(0, 0, -1).Format(day) ||
				biz.PreviousFrom != pfrom.Format(day) || biz.PreviousTo != pto.AddDate(0, 0, -1).Format(day) {
				t.Errorf("business %s/%d window: %s..%s prev %s..%s", p, page, biz.From, biz.To, biz.PreviousFrom, biz.PreviousTo)
			}
			del, err := Delivery(b.st, b.cfg, p, page, bnow)
			if err != nil {
				t.Fatalf("delivery %s/%d: %v", p, page, err)
			}
			if del.Period != p || del.From != biz.From || del.PreviousFrom != biz.PreviousFrom || del.PreviousTo != biz.PreviousTo {
				t.Errorf("delivery %s/%d window: %s prev %s..%s", p, page, del.From, del.PreviousFrom, del.PreviousTo)
			}
			h, d := biz.Headline, del.Headline
			for name, v := range map[string]float64{
				"cost per delivered": h.CostPerDeliveredUSD.Value, "lead": h.AvgLeadTimeSec.Value, "ratio": h.AgentHoursPerOwnerHr.Value,
				"throughput": d.ThroughputPerWeek.Value, "throughput prev": d.ThroughputPerWeek.Previous,
				"p50": d.CycleTimeP50Sec.Value, "first try": d.FirstTryPct.Value,
			} {
				if math.IsNaN(v) || math.IsInf(v, 0) {
					t.Errorf("%s/%d %s is %v", p, page, name, v)
				}
			}
		}
	}
}
