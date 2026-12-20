package eval_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/nickreck/guild/internal/eval"
	"github.com/nickreck/guild/internal/eval/asof/asoftest"
	"github.com/nickreck/guild/internal/eval/record"
)

// goldenDir is evalkit's forecast bundle fixture: the contract between Guild's export and evalkit.
var goldenDir = filepath.Join("..", "..", "evalkit", "tests", "fixtures", "forecast_bundle")

// updateGoldenEnv, set to 1, rewrites the golden bundle's input files from the export instead of
// comparing them. evalkit's expected_report.json must then be regenerated from them (see the
// fixture's README).
const updateGoldenEnv = "GUILD_UPDATE_FORECAST_BUNDLE"

// goldenBundle is the finish-forecast bundle of November 2026 for asoftest.History, captured
// through Capture at every moment anything happened, settled at HistoryAsOf.
func goldenBundle(t *testing.T) (eval.Bundle, eval.Extras) {
	t.Helper()
	e := asoftest.New(t)
	asoftest.History(e)
	es := openRecords(t)
	src := load(t, e)
	captureEverything(t, src, es, asoftest.HistoryAsOf)
	fs, err := es.List(record.Filter{Provenance: record.ProvenanceRecorded})
	if err != nil {
		t.Fatal(err)
	}
	b, ex, err := eval.Export(src, fs, eval.ExportParams{Target: record.TargetRemainingSec, From: asoftest.T(11, 1, 0, 0), To: asoftest.T(12, 1, 0, 0),
		AsOf: asoftest.HistoryAsOf})
	if err != nil {
		t.Fatal(err)
	}
	return b, ex
}

func TestTheExportIsEvalkitsGoldenBundle(t *testing.T) {
	b, _ := goldenBundle(t)
	if os.Getenv(updateGoldenEnv) == "1" {
		if err := b.WriteDir(goldenDir); err != nil {
			t.Fatal(err)
		}
		t.Logf("rewrote the bundle in %s; regenerate expected_report.json", goldenDir)
		return
	}
	for name, got := range b.Files() {
		want, err := os.ReadFile(filepath.Join(goldenDir, name))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s differs from evalkit's golden bundle (set %s=1 to rewrite it on purpose):\n got %s\nwant %s", name, updateGoldenEnv, got, want)
		}
	}
}
