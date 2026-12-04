package usage

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strings"

	_ "embed"
)

//go:embed default.json
var defaultPricing []byte

type Rate struct {
	Provider              string  `json:"provider"`
	Model                 string  `json:"model"`
	InputPerMillion       float64 `json:"input_per_million"`
	OutputPerMillion      float64 `json:"output_per_million"`
	CachedInputPerMillion float64 `json:"cached_input_per_million"`
	CacheWritePerMillion  float64 `json:"cache_write_per_million"`
	Currency              string  `json:"currency"`
}

type Table struct {
	Version string `json:"version"`
	Models  []Rate `json:"models"`
}

func Load(path string) (Table, error) {
	data := defaultPricing
	if path != "" {
		if b, err := os.ReadFile(path); err == nil {
			data = b
		} else if !os.IsNotExist(err) {
			return Table{}, err
		}
	}
	var table Table
	if err := json.Unmarshal(data, &table); err != nil {
		return Table{}, fmt.Errorf("pricing: %w", err)
	}
	if table.Version == "" {
		return Table{}, fmt.Errorf("pricing version is required")
	}
	return table, nil
}

func (t Table) Cost(provider, model string, input, output, cached, cacheWrite int64) (int64, bool) {
	rate, ok := t.rate(provider, model)
	if !ok {
		return 0, false
	}
	total := tokensToMicros(input, rate.InputPerMillion) +
		tokensToMicros(output, rate.OutputPerMillion) +
		tokensToMicros(cached, rate.CachedInputPerMillion) +
		tokensToMicros(cacheWrite, rate.CacheWritePerMillion)
	return total, true
}

func (t Table) rate(provider, model string) (Rate, bool) {
	for _, rate := range t.Models {
		if strings.EqualFold(rate.Provider, provider) && rate.Model == model {
			if rate.Currency != "" && !strings.EqualFold(rate.Currency, "USD") {
				return Rate{}, false
			}
			return rate, true
		}
	}
	return Rate{}, false
}

func tokensToMicros(tokens int64, dollarsPerMillion float64) int64 {
	if tokens == 0 || dollarsPerMillion == 0 {
		return 0
	}
	return int64(math.Round(float64(tokens) * dollarsPerMillion))
}
