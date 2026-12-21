package eval

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"time"

	"github.com/nickreck/guild/internal/eval/asof"
	"github.com/nickreck/guild/internal/eval/predict"
	"github.com/nickreck/guild/internal/eval/record"
	"github.com/nickreck/guild/internal/store"
)

// ExportParams say what to export: one target's forecasts for the requests of the window
// [From, To), settled with what was known at AsOf.
type ExportParams struct {
	Target   string
	From, To time.Time
	AsOf     time.Time
}

// Bundle is an evalkit bring-your-own-trials bundle, in evalkit's wire format: compact JSON lines
// with sorted keys, one newline after each.
type Bundle struct {
	Suite, Tasks, Trials, References []byte
}

// Bundle file names.
const (
	SuiteFile      = "suite.json"
	TasksFile      = "tasks.jsonl"
	TrialsFile     = "trials.jsonl"
	ReferencesFile = "references.jsonl"
)

// Files are the bundle's files by name.
func (b Bundle) Files() map[string][]byte {
	return map[string][]byte{SuiteFile: b.Suite, TasksFile: b.Tasks, TrialsFile: b.Trials, ReferencesFile: b.References}
}

// WriteDir writes the bundle's files into dir.
func (b Bundle) WriteDir(dir string) error {
	for name, data := range b.Files() {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			return err
		}
	}
	return nil
}

// Counts are the requests (and pieces) of the window that are not scored, and why, next to those
// that are. Cancelled, unpriced and no-ledger requests and unmerged pieces of ended requests are
// left out of the bundle entirely and only counted here.
type Counts struct {
	Delivered              int `json:"delivered"`
	OpenPending            int `json:"open_pending"`
	CancelledExcluded      int `json:"cancelled_excluded"`
	NoForecast             int `json:"no_forecast"`
	UnpricedExcluded       int `json:"unpriced_excluded"`
	NoLedger               int `json:"no_ledger"`
	PieceNotMergedExcluded int `json:"piece_not_merged_excluded"`
}

// CostGap compares the plan-time estimate with what delivered requests actually cost, in mean US
// dollars per request, with the actual split by stage. Spend after delivery is shown apart; it is
// not part of the actual.
type CostGap struct {
	Requests         int     `json:"requests"`
	EstimateUSD      float64 `json:"estimate_usd"`
	ActualUSD        float64 `json:"actual_usd"`
	BuildingUSD      float64 `json:"building_usd"`
	ReworkUSD        float64 `json:"rework_usd"`
	PlanningUSD      float64 `json:"planning_usd"`
	CheckingUSD      float64 `json:"checking_usd"`
	AfterDeliveryUSD float64 `json:"after_delivery_usd"`
}

// Extras are what the bundle does not carry: the counts and, for request cost, the cost gap.
type Extras struct {
	Counts  Counts   `json:"counts"`
	CostGap *CostGap `json:"cost_gap"`
}

// Horizons of cost forecasts: the estimate in force when the plan was approved (request) or the
// piece started (piece), and every other one.
const (
	HorizonAtPlan  = "at_plan"
	HorizonAtStart = "at_start"
	HorizonRevised = "revised"
)

// targetConfig is how each target is reported.
var targetConfig = map[string]struct {
	pctFloor float64
	// headline is the horizon the overall numbers count ("" for every forecast).
	headline string
	// compare lists the scores a shadow predictor is compared on (all lower is better).
	compare []string
}{
	record.TargetRemainingSec: {pctFloor: 60, compare: []string{"abs_error", "q50_pinball", "q85_pinball"}},
	record.TargetRequestCost:  {pctFloor: 0.5, headline: HorizonAtPlan, compare: []string{"abs_error"}},
	record.TargetPieceCost:    {pctFloor: 0.5, headline: HorizonAtStart, compare: []string{"abs_error"}},
}

// segments are the tags the report breaks results down by.
var segments = []string{"horizon", "type", "guessed_type", "grade", "pieces", "size", "model", "effort", "month"}

// minUnits is how many requests a group needs before calibration and coverage are shown.
const minUnits = 10

// Export turns forecasts into an evalkit bundle for one target. The requests are those delivered
// in the window plus those open at its end (or at AsOf, if earlier); each forecast's actual is what
// was known at AsOf: final, or pending with a lower bound. Forecasts made after AsOf are left out.
// Each predictor's forecasts must be all recorded ones or all of one backtest run; predictors may
// differ, so that a backtest's re-priced estimates can be scored beside the recorded ones.
func Export(src *asof.Source, forecasts []record.Forecast, p ExportParams) (Bundle, Extras, error) {
	cfg, ok := targetConfig[p.Target]
	switch {
	case !ok:
		return Bundle{}, Extras{}, badParams("unknown target %q", p.Target)
	case !p.From.Before(p.To):
		return Bundle{}, Extras{}, badParams("the window must start before it ends")
	case p.AsOf.IsZero():
		return Bundle{}, Extras{}, badParams("the export needs the time its actuals are known at")
	}
	x := exporter{src: src, o: src.Outcomes(p.AsOf), p: p, refs: map[int64]asof.Outcome{}, unpriced: map[string]bool{}, notMerged: map[string]bool{}}
	cohort := x.cohort()
	byWork := map[string][]record.Forecast{}
	source := map[string]string{} // variant -> where its forecasts come from
	for _, f := range forecasts {
		variant, from := variantOf(f), f.Provenance+" "+f.RunID
		if prev, seen := source[variant]; seen && prev != from {
			return Bundle{}, Extras{}, badParams("%s has forecasts of more than one provenance or run; a predictor is scored from one source, never twice", variant)
		}
		source[variant] = from
		if f.Target == p.Target && cohort[f.WorkID] && !f.MadeAt.After(p.AsOf) {
			byWork[f.WorkID] = append(byWork[f.WorkID], f)
		}
	}
	for _, id := range src.RequestIDs() {
		if cohort[id] && len(byWork[id]) == 0 {
			x.counts.NoForecast++
		}
	}
	horizons := x.horizons(byWork)
	var kept []record.Forecast
	for _, id := range src.RequestIDs() {
		for _, f := range byWork[id] {
			if ref, ok := x.reference(f); ok {
				x.refs[f.ID] = ref
				kept = append(kept, f)
			}
		}
	}
	sort.Slice(kept, func(i, j int) bool { return kept[i].ID < kept[j].ID })

	b, err := x.bundle(kept, horizons, cfg.pctFloor, cfg.headline, cfg.compare)
	if err != nil {
		return Bundle{}, Extras{}, err
	}
	ex := Extras{Counts: x.countExported(kept)}
	if p.Target == record.TargetRequestCost {
		ex.CostGap = x.costGap(kept, horizons)
	}
	return b, ex, nil
}

// exporter holds an export's state.
type exporter struct {
	src    *asof.Source
	o      asof.Outcomes
	p      ExportParams
	counts Counts
	refs   map[int64]asof.Outcome
	// unpriced and notMerged are the requests and pieces already counted as excluded.
	unpriced, notMerged map[string]bool
}

// cohort is the requests of the window: delivered in it, or open at its end. Cancelled and
// no-ledger requests are counted, not included.
func (x *exporter) cohort() map[string]bool {
	end := x.p.To
	if x.p.AsOf.Before(end) {
		end = x.p.AsOf
	}
	in := func(t time.Time) bool { return !t.Before(x.p.From) && t.Before(x.p.To) }
	out := map[string]bool{}
	v := x.o.View()
	for _, id := range x.src.RequestIDs() {
		r, ok := v.Request(id)
		if !ok {
			continue
		}
		state, at := x.o.State(id)
		switch state {
		case asof.StateNoLedger:
			if in(r.CreatedAt) {
				x.counts.NoLedger++
			}
		case asof.StateCancelled:
			if in(at) {
				x.counts.CancelledExcluded++
			}
		case asof.StateDelivered:
			out[id] = in(at) || (r.CreatedAt.Before(end) && !at.Before(end))
		case asof.StateOpen:
			out[id] = !r.CreatedAt.After(end)
		}
	}
	return out
}

// reference settles a forecast; ok is false (and the reason counted) for one left out.
func (x *exporter) reference(f record.Forecast) (asof.Outcome, bool) {
	var out asof.Outcome
	switch f.Target {
	case record.TargetRemainingSec:
		out = x.o.Remaining(f.WorkID, f.MadeAt)
	case record.TargetRequestCost:
		out = x.o.RequestCost(f.WorkID)
	case record.TargetPieceCost:
		out = x.o.PieceCost(f.WorkID, f.PieceID)
	}
	if out.Status != asof.OutcomeExcluded {
		return out, true
	}
	switch out.Reason {
	case asof.ReasonUnpriced:
		if !x.unpriced[f.WorkID] {
			x.unpriced[f.WorkID] = true
			x.counts.UnpricedExcluded++
		}
	case asof.ReasonPieceNotMerged:
		if key := f.WorkID + "|" + f.PieceID; !x.notMerged[key] {
			x.notMerged[key] = true
			x.counts.PieceNotMergedExcluded++
		}
	}
	return out, false
}

// countExported counts the requests in the bundle by whether their actual is known.
func (x *exporter) countExported(kept []record.Forecast) Counts {
	c := x.counts
	seen := map[string]bool{}
	for _, f := range kept {
		if seen[f.WorkID] {
			continue
		}
		seen[f.WorkID] = true
		if state, _ := x.o.State(f.WorkID); state == asof.StateDelivered {
			c.Delivered++
		} else {
			c.OpenPending++
		}
	}
	return c
}

// variantOf is how evaluation names a forecast's predictor: "<name>@<version>".
func variantOf(f record.Forecast) string {
	return predict.Info{Name: f.Predictor, Version: f.PredictorVersion}.Variant()
}

// horizons tags each forecast with when it was made: the milestone reached by then for finish
// forecasts; for cost, the headline estimate (the one in force at the first approval of the plan,
// or when the piece first started; the first one when that never happened) and the revised others.
// Each predictor has its own headline for a request or piece, chosen among its own forecasts.
func (x *exporter) horizons(byWork map[string][]record.Forecast) map[int64]string {
	out := map[int64]string{}
	for id, fs := range byWork {
		if x.p.Target == record.TargetRemainingSec {
			for _, f := range fs {
				m, _ := x.src.At(f.MadeAt).Milestones(id).Furthest()
				out[f.ID] = m.String()
			}
			continue
		}
		entries := x.o.View().Entries(id)
		type key struct{ piece, variant string }
		groups := map[key][]record.Forecast{}
		for _, f := range fs {
			k := key{f.PieceID, variantOf(f)}
			groups[k] = append(groups[k], f)
		}
		for k, group := range groups {
			piece := k.piece
			sort.Slice(group, func(i, j int) bool {
				if !group[i].MadeAt.Equal(group[j].MadeAt) {
					return group[i].MadeAt.Before(group[j].MadeAt)
				}
				return group[i].ID < group[j].ID
			})
			label, cutoff := HorizonAtPlan, asof.FirstHandoffApproval(entries)
			if x.p.Target == record.TargetPieceCost {
				label, cutoff = HorizonAtStart, firstStart(entries, piece)
			}
			head := group[0].ID
			for _, f := range group {
				if !cutoff.IsZero() && !f.MadeAt.After(cutoff) {
					head = f.ID
				}
			}
			for _, f := range group {
				out[f.ID] = HorizonRevised
			}
			out[head] = label
		}
	}
	return out
}

// firstStart is when a piece's first builder started; zero when none did.
func firstStart(entries []store.WorkEntry, piece string) time.Time {
	for _, e := range entries {
		if p, _ := e.Data["piece"].(string); e.Kind == asof.KindPieceStarted && p == piece {
			return e.At
		}
	}
	return time.Time{}
}

// bundle writes the suite, tasks, trials and references.
func (x *exporter) bundle(kept []record.Forecast, horizons map[int64]string, pctFloor float64, headline string, compareScores []string) (Bundle, error) {
	tasks := map[string]map[string]any{}
	var trials, refs []any
	for _, f := range kept {
		taskID := f.WorkID + "|" + f.PieceID + "|" + f.Target
		if tasks[taskID] == nil {
			tasks[taskID] = x.task(taskID, f)
		}
		output := map[string]any{}
		for k, ptr := range map[string]*float64{"point": f.Point, "low": f.Low, "high": f.High} {
			if ptr != nil {
				output[k] = *ptr
			}
		}
		if len(f.Quantiles) > 0 {
			qs := make([]any, 0, len(f.Quantiles))
			for _, q := range f.Quantiles {
				qs = append(qs, map[string]any{"p": q.P, "value": q.Value})
			}
			output["quantiles"] = qs
		}
		tags := map[string]any{"horizon": horizons[f.ID], "guessed_type": x.src.At(f.MadeAt).GuessedType(f.WorkID),
			"month": f.MadeAt.UTC().Format("2006-01")}
		// Finish forecasts of two predictors are paired by the event that triggered them. Cost
		// estimates of two predictors come from different entries, so each predictor's headline
		// estimate of a request or piece pairs with the other's; revised ones pair with nothing.
		switch {
		case x.p.Target == record.TargetRemainingSec:
			tags["pair"] = f.TriggerRef
		case horizons[f.ID] != HorizonRevised:
			tags["pair"] = horizons[f.ID]
		}
		for _, k := range []string{"model", "effort"} {
			if s, _ := f.Inputs[k].(string); s != "" {
				tags[k] = s
			}
		}
		id := strconv.FormatInt(f.ID, 10)
		trials = append(trials, map[string]any{"id": id, "task_id": taskID, "variant": variantOf(f),
			"attempt": 1, "output": output, "at": f.MadeAt.UTC().Truncate(time.Second).Format(time.RFC3339), "tags": tags})
		ref := x.refs[f.ID]
		r := map[string]any{"trial_id": id, "status": ref.Status}
		if ref.Status == asof.OutcomeFinal {
			r["value"] = ref.Value
		} else {
			r["lower_bound"] = ref.LowerBound
		}
		refs = append(refs, r)
	}
	ids := make([]string, 0, len(tasks))
	for id := range tasks {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	taskLines := make([]any, 0, len(ids))
	for _, id := range ids {
		taskLines = append(taskLines, tasks[id])
	}

	report := map[string]any{"min_units": minUnits, "pct_floor": pctFloor, "segments": segments, "pair_by": "pair"}
	if headline != "" {
		report["where"] = map[string]any{"horizon": []string{headline}}
	}
	// evalkit refuses a pair with a predictor that has no trial, so a pair is compared only when both
	// have a trial the suite counts: with a headline horizon, only trials of that horizon count.
	counted := map[string]bool{}
	for _, f := range kept {
		if headline == "" || horizons[f.ID] == headline {
			counted[variantOf(f)] = true
		}
	}
	var compare [][]string
	for _, shadow := range predict.All() {
		if !shadow.Shadow || shadow.Target != x.p.Target || !counted[shadow.Variant()] {
			continue
		}
		for _, base := range predict.All() {
			if !base.Shadow && base.Target == x.p.Target && counted[base.Variant()] {
				compare = append(compare, []string{base.Variant(), shadow.Variant()})
			}
		}
	}
	if len(compare) > 0 {
		metrics := make([]any, 0, len(compareScores))
		for _, name := range compareScores {
			metrics = append(metrics, map[string]any{"name": name, "source": "score", "better": "lower"})
		}
		report["compare"], report["compare_metrics"] = compare, metrics
	}
	suite := map[string]any{"schema_version": 1, "name": x.p.Target, "tasks": TasksFile, "trials": TrialsFile, "references": ReferencesFile,
		"graders": []any{map[string]any{"type": "forecast"}}, "pass": map[string]any{"mode": "none"}, "report": report}

	var b Bundle
	var err error
	if b.Suite, err = jsonLines([]any{suite}); err != nil {
		return Bundle{}, err
	}
	if b.Tasks, err = jsonLines(taskLines); err != nil {
		return Bundle{}, err
	}
	if b.Trials, err = jsonLines(trials); err != nil {
		return Bundle{}, err
	}
	if b.References, err = jsonLines(refs); err != nil {
		return Bundle{}, err
	}
	return b, nil
}

// task is the evalkit task of a request (or piece) and target, tagged with what is known at AsOf.
func (x *exporter) task(id string, f record.Forecast) map[string]any {
	v := x.o.View()
	pieces := v.Pieces(f.WorkID)
	grade := v.PlanGrade(f.WorkID)
	input := map[string]any{"target": f.Target, "work_id": f.WorkID}
	if f.PieceID != "" {
		input["piece_id"] = f.PieceID
		grade = 0
		for _, p := range pieces {
			if p.ID == f.PieceID {
				grade = p.Grade
			}
		}
	}
	tags := map[string]any{"target": f.Target, "type": x.o.Type(f.WorkID)}
	if grade > 0 {
		tags["grade"] = strconv.Itoa(grade)
	}
	if len(pieces) > 0 {
		tags["pieces"] = piecesBucket(len(pieces))
	}
	if size := x.size(f); size != "" {
		tags["size"] = size
	}
	return map[string]any{"id": id, "unit": f.WorkID, "input": input, "tags": tags}
}

// size buckets the task's actual: the request's lead time for finish forecasts, the cost for cost
// forecasts; "" while it is not known.
func (x *exporter) size(f record.Forecast) string {
	if f.Target == record.TargetRemainingSec {
		state, at := x.o.State(f.WorkID)
		if state != asof.StateDelivered {
			return ""
		}
		r, _ := x.o.View().Request(f.WorkID)
		return bucket(at.Sub(r.CreatedAt).Hours(), []float64{1, 8, 24, 72}, []string{"under 1h", "1-8h", "8-24h", "1-3d", "over 3d"})
	}
	ref := x.refs[f.ID]
	if ref.Status != asof.OutcomeFinal {
		return ""
	}
	return bucket(ref.Value, []float64{1, 5, 20, 100}, []string{"under $1", "$1-5", "$5-20", "$20-100", "over $100"})
}

func piecesBucket(n int) string {
	return bucket(float64(n), []float64{2, 4, 7}, []string{"1", "2-3", "4-6", "7+"})
}

// bucket is the label of the first bound v is below, else the last label.
func bucket(v float64, bounds []float64, labels []string) string {
	for i, b := range bounds {
		if v < b {
			return labels[i]
		}
	}
	return labels[len(labels)-1]
}

// costGap is the mean plan-time estimate against the mean actual of delivered requests.
func (x *exporter) costGap(kept []record.Forecast, horizons map[int64]string) *CostGap {
	var g CostGap
	for _, f := range kept {
		ref := x.refs[f.ID]
		if horizons[f.ID] != HorizonAtPlan || ref.Status != asof.OutcomeFinal || f.Point == nil || ref.Split == nil {
			continue
		}
		g.Requests++
		g.EstimateUSD += *f.Point
		g.ActualUSD += ref.Value
		g.BuildingUSD += ref.Split.BuildingUSD
		g.ReworkUSD += ref.Split.ReworkUSD
		g.PlanningUSD += ref.Split.PlanningUSD
		g.CheckingUSD += ref.Split.CheckingUSD
		g.AfterDeliveryUSD += ref.Split.AfterDeliveryUSD
	}
	if g.Requests == 0 {
		return &g
	}
	n := float64(g.Requests)
	for _, v := range []*float64{&g.EstimateUSD, &g.ActualUSD, &g.BuildingUSD, &g.ReworkUSD, &g.PlanningUSD, &g.CheckingUSD, &g.AfterDeliveryUSD} {
		*v = math.Round(*v/n*1e6) / 1e6
	}
	return &g
}

// jsonLines writes records as compact JSON, one per line, keys sorted, nothing escaped that need
// not be.
func jsonLines(records []any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	for _, r := range records {
		if err := enc.Encode(r); err != nil {
			return nil, err
		}
	}
	return buf.Bytes(), nil
}
