package analytics

import (
	"bytes"
	"encoding/csv"
	"strconv"
)

// BusinessCSVHeader is the column order of the requests CSV; the JSON rows have the same fields.
var BusinessCSVHeader = []string{"id", "title", "project", "type", "type_label", "type_source", "state", "started_at", "delivered_at",
	"lead_time_sec", "owner_sec", "agent_sec", "spend_usd", "est_low_usd", "est_high_usd", "pr_url", "pr_number", "pr_merged"}

// RequestsCSV renders the report's request list as CSV text.
func (r BusinessReport) RequestsCSV() string {
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	_ = w.Write(BusinessCSVHeader)
	money := func(p *float64) string {
		if p == nil {
			return ""
		}
		return strconv.FormatFloat(*p, 'f', 2, 64)
	}
	for _, q := range r.Requests {
		delivered := ""
		if q.DeliveredAt != nil {
			delivered = *q.DeliveredAt
		}
		_ = w.Write([]string{q.ID, q.Title, q.Project, q.Type, q.TypeLabel, q.TypeSource, q.State, q.StartedAt, delivered,
			strconv.Itoa(q.LeadTimeSec), strconv.Itoa(q.OwnerSec), strconv.Itoa(q.AgentSec), strconv.FormatFloat(q.SpendUSD, 'f', 2, 64),
			money(q.EstLowUSD), money(q.EstHighUSD), q.PRURL, strconv.Itoa(q.PRNumber), strconv.FormatBool(q.PRMerged)})
	}
	w.Flush()
	return b.String()
}
