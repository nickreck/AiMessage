package kit

// Report is the part of evalkit's report.json that Guild reads and passes on. Numbers that
// evalkit leaves null (too few requests to say) are nil here.
type Report struct {
	SchemaVersion int             `json:"schema_version"`
	Suite         string          `json:"suite"`
	RunID         string          `json:"run_id"`
	Variants      []VariantReport `json:"variants"`
	Comparisons   []Comparison    `json:"comparisons"`
	Notes         []string        `json:"notes"`
}

// VariantReport is one predictor's results: overall and broken down by each segment (a tag such
// as horizon or type).
type VariantReport struct {
	// Variant is "<predictor>@<version>".
	Variant string `json:"variant"`
	// NFilteredOut counts the trials the suite's filter left out of the overall numbers.
	NFilteredOut int                     `json:"n_filtered_out"`
	Overall      ScoreGroup              `json:"overall"`
	By           map[string][]ScoreGroup `json:"by"`
}

// ScoreGroup is the numbers of one set of requests: a variant overall, or one value of a segment
// (Key). Every count is of requests ("units") unless it says trials.
type ScoreGroup struct {
	// Key is the segment value; empty for a variant's overall numbers.
	Key       string `json:"key,omitempty"`
	NUnits    int    `json:"n_units"`
	NTasks    int    `json:"n_tasks"`
	NTrials   int    `json:"n_trials"`
	NErrors   int    `json:"n_errors"`
	NPending  int    `json:"n_pending"`
	NExcluded int    `json:"n_excluded"`
	NUnknown  int    `json:"n_unknown"`
	// LowSample is true when there are fewer requests than the minimum for firm conclusions.
	LowSample bool                  `json:"low_sample"`
	Scores    map[string]ScoreStats `json:"scores"`
	Metrics   map[string]ScoreStats `json:"metrics"`
	Forecast  *ForecastMetrics      `json:"forecast"`
}

// ScoreStats describes one score or metric over a group's trials. Mean is the mean of request means;
// Median and P85 are quantiles over trials with each request's weight split between its trials.
type ScoreStats struct {
	Mean   *float64 `json:"mean"`
	Median *float64 `json:"median"`
	P85    *float64 `json:"p85"`
	Sum    float64  `json:"sum"`
	N      int      `json:"n"`
	NUnits int      `json:"n_units"`
}

// ForecastMetrics is how accurate a group's forecasts were. Errors are predicted minus actual, in the
// target's unit (seconds, dollars): positive means too high.
type ForecastMetrics struct {
	NUnits       int      `json:"n_units"`
	Bias         *float64 `json:"bias"`
	MAE          *float64 `json:"mae"`
	RMSE         *float64 `json:"rmse"`
	MAPEPct      *float64 `json:"mape_pct"`
	MDAPEPct     *float64 `json:"mdape_pct"`
	NUnitsPct    int      `json:"n_units_pct"`
	TypicalRatio *float64 `json:"typical_ratio"`
	NUnitsRatio  int      `json:"n_units_ratio"`
	// CoveragePct is how often the actual fell inside the stated interval; nil below the
	// minimum number of requests.
	CoveragePct    *float64          `json:"coverage_pct"`
	MeanWidth      *float64          `json:"mean_width"`
	NUnitsInterval int               `json:"n_units_interval"`
	Quantiles      []QuantileMetrics `json:"quantiles"`
}

// QuantileMetrics is how a stated quantile (a "P50" or "P85" forecast) held up: ObservedPct is how often
// the actual came in at or under it, which should be close to P*100.
type QuantileMetrics struct {
	P               float64  `json:"p"`
	Name            string   `json:"name"`
	ObservedPct     *float64 `json:"observed_pct"`
	ObservedLowPct  *float64 `json:"observed_low_pct"`
	ObservedHighPct *float64 `json:"observed_high_pct"`
	Pinball         *float64 `json:"pinball"`
	NUnits          int      `json:"n_units"`
	// NIndeterminate counts requests still open whose outcome could not settle this quantile.
	NIndeterminate int `json:"n_indeterminate"`
}

// Comparison is a paired comparison of two predictors on one score: B against A.
type Comparison struct {
	A      string `json:"a"`
	B      string `json:"b"`
	Metric string `json:"metric"`
	Source string `json:"source"`
	// Better is "lower" or "higher": which direction is an improvement for this metric.
	Better   string   `json:"better"`
	NUnits   int      `json:"n_units"`
	NPairs   int      `json:"n_pairs"`
	MeanA    *float64 `json:"mean_a"`
	MeanB    *float64 `json:"mean_b"`
	MeanDiff *float64 `json:"mean_diff"`
	// WinsB, LossesB and Ties count requests where B was better, worse or the same as A.
	WinsB     int      `json:"wins_b"`
	LossesB   int      `json:"losses_b"`
	Ties      int      `json:"ties"`
	SignP     *float64 `json:"sign_p"`
	LowSample bool     `json:"low_sample"`
}
