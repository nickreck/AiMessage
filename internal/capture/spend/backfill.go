package spend

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nickreck/aimessage/internal/pricing"
	"github.com/nickreck/aimessage/internal/store"
)

// Backfill reads every Claude Code transcript under a projects directory that
// was written since a time, so spend counts what was used before aimessage
// started (or outside it), back to the start of the period. It keeps its own
// offsets: later passes read only what the transcripts gained.
type Backfill struct {
	r *Reader
}

// NewBackfill builds a backfill over a catalog (nil means the built-in one).
func NewBackfill(c *pricing.Catalog) *Backfill { return &Backfill{r: NewReader(c)} }

// Scan returns rows that are new or changed since the last pass, for messages
// at or after since. A transcript is named for its session, so that id labels
// its rows. Sub-agent transcripts are read with their parent.
func (b *Backfill) Scan(projectsDir string, since time.Time) ([]store.Usage, error) {
	files, err := filepath.Glob(filepath.Join(projectsDir, "*", "*.jsonl"))
	if err != nil {
		return nil, err
	}
	var targets []Target
	for _, p := range files {
		if !touchedSince(p, since) {
			continue
		}
		targets = append(targets, Target{SessionID: strings.TrimSuffix(filepath.Base(p), ".jsonl"), Transcript: p})
	}
	rows, err := b.r.Refresh(targets)
	out := rows[:0]
	for _, row := range rows {
		if !row.At.Before(since) {
			out = append(out, row)
		}
	}
	return out, err
}

// touchedSince reports whether a transcript, or a sub-agent transcript of it,
// was modified at or after since.
func touchedSince(path string, since time.Time) bool {
	if st, err := os.Stat(path); err == nil && !st.ModTime().Before(since) {
		return true
	}
	sub, _ := filepath.Glob(filepath.Join(strings.TrimSuffix(path, ".jsonl"), "subagents", "*.jsonl"))
	for _, p := range sub {
		if st, err := os.Stat(p); err == nil && !st.ModTime().Before(since) {
			return true
		}
	}
	return false
}
