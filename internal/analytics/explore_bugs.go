package analytics

import (
	"strings"
	"time"

	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/store"
)

var bugMeasures = []Measure{
	{"bugs", "Bugs found", "count", false},
	{"fixed", "Fixed", "count", false},
	{"open", "Still open, being fixed or waiting for a deploy", "count", false},
	{"wont_fix", "Won't fix", "count", false},
	{"duplicate", "Duplicates", "count", false},
	{"reopens", "Times reopened", "count", false},
	{"triage_failed", "Not triaged (triage failed)", "count", false},
	{"fix_cost", "Fix spend", "usd", false},
	{"found_to_fixed_sec", "Found to fixed (total)", "sec", false},
	{"deploy_wait_sec", "Fix merged to deployed (total)", "sec", false},
	{"fix_rate", "Fix rate", "pct", true},
	{"avg_found_to_fixed_sec", "Average time from found to fixed", "sec", true},
	{"fix_cost_per_bug", "Fix spend per bug", "usd", true},
}

// bugDataset is the explorer's bugs dataset: the quality report's dimensions, the bug's status and
// its commission.
func bugDataset() Dataset {
	extra := append([]Dim{{"status", "Status", false}, {"commission", "Commission", false}}, bugDims...)
	return Dataset{Key: "bugs", Label: "Bugs", About: "One row per bug found in the window: where it came from, what the feature it was found in was like, how it was fixed and what the fix cost.",
		Dims: dims(extra...), Measures: bugMeasures}
}

// bugRows is one row per bug found inside the window. A feature built by several models shows them
// together, so no bug is counted twice.
func bugRows(st *store.Store, cfg config.Config, q Query) ([]frow, []string, error) {
	d, err := loadQuality(st, cfg, time.Now())
	if err != nil {
		return nil, nil, err
	}
	var rows []frow
	for _, bf := range d.bugs {
		b := bf.b
		if !inSpan(b.FoundAt, q.From, q.To) {
			continue
		}
		r := newRow()
		r.stamp(b.FoundAt.In(q.From.Location()))
		for k, vs := range bf.dims {
			r.d[k] = strings.Join(vs, ", ")
		}
		r.d["status"] = b.Status
		r.d["commission"] = b.WorkID
		if b.WorkID == "" {
			r.d["commission"] = labelNoCommission
		}
		if bf.feature != nil {
			r.d["commission"] = bf.feature.w.Title
		}
		r.add("bugs", 1)
		switch {
		case b.Status == store.BugFixed:
			r.add("fixed", 1)
			if b.FixedAt != nil {
				r.add("found_to_fixed_sec", b.FixedAt.Sub(b.FoundAt).Seconds())
			}
		case stillToFix(b.Status):
			r.add("open", 1)
		case b.Status == store.BugWontFix:
			r.add("wont_fix", 1)
		case b.Status == store.BugDuplicate:
			r.add("duplicate", 1)
		}
		if wait, ok := deployWait(b); ok {
			r.add("deploy_wait_sec", wait.Seconds())
		}
		r.add("reopens", float64(b.ReopenCount))
		if b.TriageFailed {
			r.add("triage_failed", 1)
		}
		r.add("fix_cost", bf.fixCost)
		rows = append(rows, *r)
	}
	return rows, []string{"Each bug is in the window it was found in, with the status it has now."}, nil
}
