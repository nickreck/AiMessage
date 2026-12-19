package analytics

import (
	"fmt"

	"github.com/nickreck/aimessage/internal/store"
	"github.com/nickreck/aimessage/internal/usage"
)

// jobStepRows is one row per job event inside the window (the Job steps dataset).
func jobStepRows(st *store.Store, prices usage.Table, q Query) ([]frow, []string, error) {
	raw, titles, err := rawJobEvents(st, prices, "", q.From, false)
	if err != nil {
		return nil, nil, err
	}
	loc := q.From.Location()
	var rows []frow
	for _, r := range raw {
		if !q.To.IsZero() && !r.at.Before(q.To) {
			continue
		}
		e := r.ev
		row := newRow()
		row.stamp(r.at.In(loc))
		if w, ok := titles[e.WorkID]; ok {
			row.d["job"] = fmt.Sprintf("%s (%s)", w.Title, short(w.ID))
			row.d["project"] = w.Repo
		}
		row.d["kind"], row.d["role"], row.d["model"], row.d["effort"] = e.Kind, e.ActorRole, e.Model, e.Effort
		row.d["piece"], row.d["source"] = e.PieceID, e.Source
		if e.OK != nil {
			row.d["ok"] = yesNo(*e.OK)
		}
		row.add("steps", 1)
		if e.DurationMS > 0 {
			row.add("timed_steps", 1)
			row.add("duration_sec", float64(e.DurationMS)/1000)
		}
		row.add("cost", float64(e.CostMicros)/1e6)
		row.add("input_tokens", float64(e.InputTokens))
		row.add("output_tokens", float64(e.OutputTokens))
		switch e.Kind {
		case kindToolCall:
			row.add("tool_calls", 1)
			if e.OK != nil && !*e.OK {
				row.add("tool_errors", 1)
			}
		case kindReview:
			row.add("review_rounds", 1)
		case kindConsult:
			row.add("consults", 1)
		case kindSessionRelaunch:
			row.add("relaunches", 1)
		}
		rows = append(rows, *row)
	}
	return rows, nil, nil
}
