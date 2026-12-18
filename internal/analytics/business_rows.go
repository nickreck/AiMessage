package analytics

import (
	"time"

	"github.com/nickreck/aimessage/internal/config"
	"github.com/nickreck/aimessage/internal/store"
)

var requestMeasures = []Measure{
	{"requests", "Requests", "count", false},
	{"delivered", "Delivered", "count", false},
	{"cancelled", "Cancelled", "count", false},
	{"spend", "Spend", "usd", false},
	{"rework_spend", "Spend redoing work", "usd", false},
	{"lead_time", "Lead time (delivered)", "sec", false},
	{"planning_sec", "Time planning", "sec", false},
	{"awaiting_approval_sec", "Time awaiting approval", "sec", false},
	{"building_sec", "Time building", "sec", false},
	{"checking_sec", "Time checking", "sec", false},
	{"waiting_on_you_sec", "Time waiting on you", "sec", false},
	{"owner_sec", "Your time", "sec", false},
	{"agent_sec", "Agent time", "sec", false},
	{"estimated", "Delivered with an estimate", "count", false},
	{"within_estimate", "Delivered within estimate", "count", false},
	{"avg_lead_time_sec", "Average lead time", "sec", true},
	{"cost_per_request", "Spend per request", "usd", true},
	{"rework_share", "Share of spend redoing work", "pct", true},
	{"estimate_accuracy", "Delivered within estimate", "pct", true},
}

// requestRows is one row per request in the window, with its numbers inside the window, so the
// groups add up to the business report's headline.
func requestRows(st *store.Store, cfg config.Config, q Query) ([]frow, []string, error) {
	facts, err := loadFacts(st, cfg, time.Now())
	if err != nil {
		return nil, nil, err
	}
	var rows []frow
	for _, f := range facts {
		if !f.inWindow(q.From, q.To) {
			continue
		}
		r := newRow()
		r.stamp(f.created.In(q.From.Location()))
		r.d["project"], r.d["type"], r.d["type_source"], r.d["state"], r.d["shape"] = f.project, store.WorkTypeLabel(f.typ), f.typeSource, f.state, f.w.Shape
		r.d["request"] = f.w.Title
		r.add("requests", 1)
		sp := f.spend(q.From, q.To)
		r.add("spend", sumStages(sp))
		r.add("rework_spend", sp[stageRework])
		o, a := f.owner(q.From, q.To)
		r.add("owner_sec", float64(o))
		r.add("agent_sec", float64(a))
		st := f.stages(q.From, q.To)
		r.add("planning_sec", st.Planning.Seconds())
		r.add("awaiting_approval_sec", st.AwaitingApproval.Seconds())
		r.add("building_sec", st.Building.Seconds())
		r.add("checking_sec", st.Checking.Seconds())
		r.add("waiting_on_you_sec", st.WaitingOnYou.Seconds())
		switch f.state {
		case StateDelivered:
			if !f.deliveredAt.Before(q.From) && f.deliveredAt.Before(q.To) {
				r.add("delivered", 1)
				r.add("lead_time", f.leadTime().Seconds())
				if f.hasEst {
					r.add("estimated", 1)
					if actual := sumStages(f.spend(time.Unix(0, 0), now0)); actual >= f.estLow && actual <= f.estHigh {
						r.add("within_estimate", 1)
					}
				}
			}
		case StateCancelled:
			if !f.cancelledAt.Before(q.From) && f.cancelledAt.Before(q.To) {
				r.add("cancelled", 1)
			}
		}
		rows = append(rows, *r)
	}
	notes := []string{"Each request's spend, time and stages are those inside the window; lead time and estimate accuracy count requests delivered in it."}
	return rows, notes, nil
}
