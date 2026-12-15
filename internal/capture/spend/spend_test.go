package spend

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/aimessage/internal/claudetranscript"
	"github.com/nickreck/aimessage/internal/pricing"
	"github.com/nickreck/aimessage/internal/store"
)

var t0 = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

func snap(min int, in, out int64) Snapshot {
	return Snapshot{At: t0.Add(time.Duration(min) * time.Minute), Usage: pricing.UsageBreakdown{Input: in, Output: out}}
}

func total(incs []Increase) (n int64) {
	for _, i := range incs {
		n += i.Usage.Total()
	}
	return
}

func TestIncreasesBasic(t *testing.T) {
	got := Increases([]Snapshot{snap(1, 10, 5), snap(2, 30, 10), snap(3, 30, 10), snap(4, 50, 20)})
	// 15, then +25, then replay (nothing), then +30
	if len(got) != 3 || got[0].Usage.Total() != 15 || got[1].Usage.Total() != 25 || got[2].Usage.Total() != 30 {
		t.Fatalf("%+v", got)
	}
	if !got[1].At.Equal(t0.Add(2 * time.Minute)) {
		t.Errorf("increase must be stamped at its snapshot's time: %v", got[1].At)
	}
}

func TestIncreasesReplayAndOutOfOrderNeverDoubleCount(t *testing.T) {
	ordered := []Snapshot{snap(1, 10, 0), snap(2, 30, 0), snap(3, 60, 0)}
	shuffled := []Snapshot{snap(3, 60, 0), snap(1, 10, 0), snap(2, 30, 0), snap(2, 30, 0), snap(1, 10, 0), snap(3, 60, 0)}
	if a, b := total(Increases(ordered)), total(Increases(shuffled)); a != 60 || b != 60 {
		t.Errorf("ordered %d shuffled %d", a, b)
	}
	// a late snapshot in the middle changes only the neighbours' split
	late := append(append([]Snapshot{}, ordered...), snap(0, 5, 0))
	if got := total(Increases(late)); got != 60 {
		t.Errorf("late total %d", got)
	}
}

func TestIncreasesFallingTotalStartsOver(t *testing.T) {
	got := Increases([]Snapshot{snap(1, 100, 50), snap(2, 20, 5), snap(3, 30, 5)})
	// 150, restart at 25 (not -125), then +10
	want := []int64{150, 25, 10}
	if len(got) != 3 {
		t.Fatalf("%+v", got)
	}
	for i, w := range want {
		if got[i].Usage.Total() != w {
			t.Errorf("increase %d = %d, want %d", i, got[i].Usage.Total(), w)
		}
	}
	for _, i := range got {
		if i.Usage.Input < 0 || i.Usage.Output < 0 {
			t.Errorf("negative increase %+v", i)
		}
	}
}

func TestIncreasesCostFollowsTokens(t *testing.T) {
	c := func(v int64) *int64 { return &v }
	a, b := snap(1, 10, 0), snap(2, 20, 0)
	a.CostMicros, b.CostMicros = c(100), c(250)
	got := Increases([]Snapshot{a, b})
	if len(got) != 2 || *got[0].CostMicros != 100 || *got[1].CostMicros != 150 {
		t.Fatalf("%+v", got)
	}
	// no cost reported: none invented
	got = Increases([]Snapshot{snap(1, 10, 0)})
	if got[0].CostMicros != nil {
		t.Error("cost must stay unset")
	}
}

func TestSessionCaps(t *testing.T) {
	s := newSessions()
	for i := 0; i < MaxSnapshotsPerSess+10; i++ {
		s.add("a", snap(i, int64(i+1), 0))
	}
	if n := len(s.m["a"]); n != MaxSnapshotsPerSess {
		t.Errorf("kept %d", n)
	}
	// dropping old snapshots must not change what the rest add up to
	if got := total(s.increases("a")) + s.base["a"].Usage.Total(); got != int64(MaxSnapshotsPerSess+10) {
		t.Errorf("baseline plus increases = %d, want %d", got, MaxSnapshotsPerSess+10)
	}
	// a poll that saw no growth adds no snapshot
	n := len(s.m["a"])
	s.add("a", snap(MaxSnapshotsPerSess+100, int64(MaxSnapshotsPerSess+10), 0))
	if len(s.m["a"]) != n {
		t.Errorf("a no-growth poll grew the list")
	}
	for i := 0; i < MaxSessions+5; i++ {
		s.add(fmt.Sprint("s", i), snap(0, 1, 0))
	}
	if len(s.m) > MaxSessions {
		t.Errorf("sessions %d", len(s.m))
	}
	if s.add("brand-new", snap(0, 1, 0)) {
		t.Error("a new session past the cap must be refused")
	}
}

// --- reader

func line(id, model string, at time.Time, in, out, read, c5, c1 int64) string {
	return fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"id":%q,"model":%q,"usage":{"input_tokens":%d,"output_tokens":%d,"cache_read_input_tokens":%d,"cache_creation_input_tokens":%d,"cache_creation":{"ephemeral_5m_input_tokens":%d,"ephemeral_1h_input_tokens":%d}}}}`+"\n",
		at.Format(time.RFC3339), id, model, in, out, read, c5+c1, c5, c1)
}

func appendTo(t *testing.T, path string, s string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(s); err != nil {
		t.Fatal(err)
	}
}

func byKey(rows []store.Usage) map[string]store.Usage {
	m := map[string]store.Usage{}
	for _, r := range rows {
		m[r.DedupeKey] = r
	}
	return m
}

func TestRefreshPricesEachMessageWithItsOwnModel(t *testing.T) {
	dir := t.TempDir()
	tr := filepath.Join(dir, "sess.jsonl")
	appendTo(t, tr, line("m1", "claude-opus-5-5", t0, 1_000_000, 0, 0, 0, 0)+
		line("m2", "claude-haiku-5-5", t0.Add(time.Minute), 100_000, 0, 0, 0, 0)+
		line("m3", "some-future-model", t0.Add(2*time.Minute), 500, 500, 0, 0, 0))
	r := NewReader(nil)
	rows, err := r.Refresh([]Target{{SessionID: "S", Transcript: tr}})
	if err != nil || len(rows) != 3 {
		t.Fatalf("%v %v", rows, err)
	}
	k := byKey(rows)
	if *k["claude:m1"].CostMicros != 4_000_000 {
		t.Errorf("opus %v", *k["claude:m1"].CostMicros)
	}
	if *k["claude:m2"].CostMicros != 10_000 {
		t.Errorf("haiku %v", *k["claude:m2"].CostMicros)
	}
	m3 := k["claude:m3"]
	if m3.CostMicros != nil || m3.Classification != ClassUnavail || *m3.InputTokens != 500 || m3.Model != "some-future-model" {
		t.Errorf("an unpriced model keeps its tokens and has no cost: %+v", m3)
	}
	if k["claude:m1"].Source != Source || k["claude:m1"].Scope != ScopeMessage || k["claude:m1"].Method != MethodClaude {
		t.Errorf("labels %+v", k["claude:m1"])
	}
	if !k["claude:m2"].At.Equal(t0.Add(time.Minute)) {
		t.Errorf("at %v", k["claude:m2"].At)
	}
}

func TestRefreshCacheWriteKindsPricedApart(t *testing.T) {
	dir := t.TempDir()
	tr := filepath.Join(dir, "s.jsonl")
	appendTo(t, tr, line("a", "claude-sonnet-4-6", t0, 0, 0, 1_000_000, 1_000_000, 0)+line("b", "claude-sonnet-4-6", t0, 0, 0, 0, 0, 1_000_000))
	rows, _ := NewReader(nil).Refresh([]Target{{SessionID: "S", Transcript: tr}})
	k := byKey(rows)
	// a: read 0.30 + 5m write 3.75; b: 1h write 6.00
	if *k["claude:a"].CostMicros != 4_050_000 || *k["claude:b"].CostMicros != 6_000_000 {
		t.Errorf("a=%d b=%d", *k["claude:a"].CostMicros, *k["claude:b"].CostMicros)
	}
	if *k["claude:a"].CachedTokens != 2_000_000 || *k["claude:b"].Cache1hTokens != 1_000_000 {
		t.Errorf("%+v", k)
	}
}

func TestRefreshIsIncrementalAndIdempotent(t *testing.T) {
	dir := t.TempDir()
	tr := filepath.Join(dir, "s.jsonl")
	tg := []Target{{SessionID: "S", Transcript: tr}}
	appendTo(t, tr, line("m1", "claude-opus-5-5", t0, 10, 5, 0, 0, 0))
	r := NewReader(nil)
	if rows, _ := r.Refresh(tg); len(rows) != 1 {
		t.Fatalf("first %d", len(rows))
	}
	if rows, _ := r.Refresh(tg); len(rows) != 0 {
		t.Fatalf("nothing changed, got %d rows", len(rows))
	}
	// a repeat of m1 (another content block) with grown output, plus a new message
	appendTo(t, tr, line("m1", "claude-opus-5-5", t0, 10, 99, 0, 0, 0)+line("m2", "claude-opus-5-5", t0.Add(time.Minute), 1, 1, 0, 0, 0))
	rows, _ := r.Refresh(tg)
	k := byKey(rows)
	if len(rows) != 2 || *k["claude:m1"].OutputTokens != 99 {
		t.Fatalf("%+v", rows)
	}
	// a fresh reader over the whole file gives the same rows
	all, _ := NewReader(nil).Refresh(tg)
	if len(all) != 2 || *byKey(all)["claude:m1"].OutputTokens != 99 {
		t.Errorf("full re-read differs: %+v", all)
	}
}

func TestRefreshWaitsForUnfinishedLineAndRereadsShrunkFile(t *testing.T) {
	dir := t.TempDir()
	tr := filepath.Join(dir, "s.jsonl")
	tg := []Target{{SessionID: "S", Transcript: tr}}
	full := line("m1", "claude-opus-5-5", t0, 10, 5, 0, 0, 0)
	appendTo(t, tr, full[:len(full)/2])
	r := NewReader(nil)
	if rows, _ := r.Refresh(tg); len(rows) != 0 {
		t.Fatalf("half a line produced %v", rows)
	}
	appendTo(t, tr, full[len(full)/2:])
	if rows, _ := r.Refresh(tg); len(rows) != 1 {
		t.Fatalf("finished line: %v", rows)
	}
	// the file is replaced by a shorter one: read again from the start
	if err := os.WriteFile(tr, []byte(line("n1", "claude-opus-5-5", t0, 1, 1, 0, 0, 0)), 0o600); err != nil {
		t.Fatal(err)
	}
	rows, _ := r.Refresh(tg)
	if len(rows) != 1 || rows[0].DedupeKey != "claude:n1" {
		t.Fatalf("shrunk file: %+v", rows)
	}
}

func TestRefreshReadsSubagentsOnce(t *testing.T) {
	dir := t.TempDir()
	tr := filepath.Join(dir, "S.jsonl")
	appendTo(t, tr, line("main", "claude-opus-5-5", t0, 1, 1, 0, 0, 0))
	if err := os.MkdirAll(filepath.Join(dir, "S", "subagents"), 0o700); err != nil {
		t.Fatal(err)
	}
	appendTo(t, filepath.Join(dir, "S", "subagents", "agent-1.jsonl"), line("sub", "claude-haiku-5-5", t0, 2, 2, 0, 0, 0)+line("main", "claude-opus-5-5", t0, 1, 1, 0, 0, 0))
	rows, err := NewReader(nil).Refresh([]Target{{SessionID: "S", Transcript: tr}})
	if err != nil || len(rows) != 2 {
		t.Fatalf("%v %v", rows, err)
	}
}

func TestRefreshSurvivesHostileFile(t *testing.T) {
	dir := t.TempDir()
	tr := filepath.Join(dir, "s.jsonl")
	appendTo(t, tr, "garbage\n"+`{"message":{"id":"x y","model":"m","usage":{"input_tokens":1}}}`+"\n"+
		`{"message":{"id":"big","model":"m","usage":{"input_tokens":1}},"p":"`+strings.Repeat("z", claudetranscript.MaxLineBytes)+"\"}\n"+
		`{"message":{"id":"huge","model":"claude-opus-5-5","usage":{"input_tokens":9999999999999}}}`+"\n"+
		line("good", "claude-opus-5-5", t0, 1, 1, 0, 0, 0))
	rows, err := NewReader(nil).Refresh([]Target{{SessionID: "S", Transcript: tr}})
	if err != nil || len(rows) != 2 {
		t.Fatalf("%v %v", rows, err)
	}
	for _, r := range rows {
		if r.CostMicros != nil && float64(*r.CostMicros)/1e6 > MaxCostUSD {
			t.Errorf("cost out of range %+v", r)
		}
	}
	// the 9.99e12-token row is within the token cap; 1e6 dollars bounds its cost
	if k := byKey(rows)["claude:huge"]; k.CostMicros != nil {
		t.Errorf("a cost over the cap must be left out, got %d", *k.CostMicros)
	}
}

func TestMissingTranscriptIsNotAnError(t *testing.T) {
	rows, err := NewReader(nil).Refresh([]Target{{SessionID: "S", Transcript: filepath.Join(t.TempDir(), "none.jsonl")}, {SessionID: "", Transcript: "x"}})
	if err != nil || len(rows) != 0 {
		t.Errorf("%v %v", rows, err)
	}
}

// --- snapshots

func TestSnapshotRowsAreStableAcrossRestart(t *testing.T) {
	r := NewReader(nil)
	var stored []store.Usage
	put := func(rows []store.Usage) {
		idx := map[string]int{}
		for i, s := range stored {
			idx[s.DedupeKey] = i
		}
		for _, row := range rows {
			if i, ok := idx[row.DedupeKey]; ok {
				stored[i] = row
			} else {
				stored = append(stored, row)
			}
		}
	}
	sum := func() (n int64) {
		for _, s := range stored {
			n += *s.InputTokens + *s.OutputTokens
		}
		return
	}
	put(r.Snapshot("S", "grok", "grok-4", snap(1, 10, 0)))
	put(r.Snapshot("S", "grok", "grok-4", snap(2, 30, 0)))
	put(r.Snapshot("S", "grok", "grok-4", snap(2, 30, 0))) // replay
	if sum() != 30 || len(stored) != 2 {
		t.Fatalf("sum %d rows %d", sum(), len(stored))
	}
	// the daemon restarts: a new reader is seeded from the store
	r2 := NewReader(nil)
	r2.Seed(stored)
	put(r2.Snapshot("S", "grok", "grok-4", snap(3, 45, 0)))
	if sum() != 45 {
		t.Errorf("after restart the session total must be 45, got %d", sum())
	}
}
