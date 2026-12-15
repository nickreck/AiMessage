package claudetranscript

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func msgLine(id, model, ts string, in, out, read, create, c5, c1 int64) string {
	return fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"id":%q,"model":%q,"content":[{"type":"text","text":"SECRET PROMPT TEXT"}],"usage":{"input_tokens":%d,"output_tokens":%d,"cache_read_input_tokens":%d,"cache_creation_input_tokens":%d,"cache_creation":{"ephemeral_5m_input_tokens":%d,"ephemeral_1h_input_tokens":%d}}}}`,
		ts, id, model, in, out, read, create, c5, c1)
}

func TestParseDedupesByMessageIDAndKeepsLargestUsage(t *testing.T) {
	in := strings.Join([]string{
		msgLine("msg_1", "claude-opus-5-5", "2026-12-01T10:00:00Z", 10, 5, 100, 30, 20, 10),
		// the same message again, one line per content block, output grown
		msgLine("msg_1", "claude-opus-5-5", "2026-12-01T10:00:01Z", 10, 50, 100, 30, 20, 10),
		msgLine("msg_2", "claude-haiku-5-5", "2026-12-01T10:01:00Z", 1, 2, 0, 0, 0, 0),
	}, "\n") + "\n"
	got, st, err := Parse(strings.NewReader(in))
	if err != nil || len(got) != 2 || st.Messages != 2 {
		t.Fatalf("%v %+v %v", err, st, got)
	}
	m := got[0]
	if m.ID != "msg_1" || m.Usage.Output != 50 || m.Usage.CacheCreation5m != 20 || m.Usage.CacheCreation1h != 10 || m.Usage.CacheReadInput != 100 {
		t.Errorf("msg_1 %+v", m)
	}
	if !m.At.Equal(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("at %v", m.At)
	}
	if got[1].Model != "claude-haiku-5-5" {
		t.Errorf("second %+v", got[1])
	}
}

func TestUnstatedCacheLifetimeIsFiveMinutes(t *testing.T) {
	l := `{"timestamp":"2026-12-01T10:00:00Z","message":{"id":"m","model":"x","usage":{"input_tokens":1,"cache_creation_input_tokens":40}}}`
	m, ok := ParseLine([]byte(l))
	if !ok || m.Usage.CacheCreation5m != 40 || m.Usage.CacheCreation1h != 0 {
		t.Fatalf("%+v %v", m, ok)
	}
	// a stated split plus an unexplained remainder: remainder is 5 minute
	l = `{"message":{"id":"m","model":"x","usage":{"cache_creation_input_tokens":50,"cache_creation":{"ephemeral_5m_input_tokens":10,"ephemeral_1h_input_tokens":20}}}}`
	m, _ = ParseLine([]byte(l))
	if m.Usage.CacheCreation5m != 30 || m.Usage.CacheCreation1h != 20 {
		t.Errorf("%+v", m.Usage)
	}
}

func TestHostileLinesAreSkipped(t *testing.T) {
	huge := `{"message":{"id":"big","model":"x","usage":{"input_tokens":1}},"pad":"` + strings.Repeat("a", MaxLineBytes) + `"}`
	lines := []string{
		"not json at all",
		`{"message":{"id":"bad id with spaces","model":"x","usage":{"input_tokens":5}}}`,
		`{"message":{"id":"neg","model":"x","usage":{"input_tokens":-5}}}`,
		`{"message":{"id":"huge","model":"x","usage":{"input_tokens":99999999999999}}}`,
		`{"message":{"id":"inj","model":"x\ninjected log line","usage":{"input_tokens":5}}}`,
		`{"message":{"id":"zero","model":"x","usage":{"input_tokens":0}}}`,
		`{"message":{"id":"nousage","model":"x"}}`,
		`{"message":{"id":"str","model":"x","usage":{"input_tokens":"12"}}}`,
		huge,
		msgLine("ok_1", "claude-opus-5-5", "2026-12-01T10:00:00Z", 7, 0, 0, 0, 0, 0),
		`[1,2,3]`,
		"",
	}
	got, st, err := Parse(strings.NewReader(strings.Join(lines, "\n") + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "ok_1" {
		t.Fatalf("got %+v", got)
	}
	if st.TooLong != 1 {
		t.Errorf("too long = %d", st.TooLong)
	}
}

func TestPromptTextNeverEscapesTheParser(t *testing.T) {
	m, ok := ParseLine([]byte(msgLine("m1", "claude-opus-5-5", "2026-12-01T10:00:00Z", 1, 1, 0, 0, 0, 0)))
	if !ok {
		t.Fatal("not parsed")
	}
	if s := fmt.Sprintf("%+v", m); strings.Contains(s, "SECRET") {
		t.Errorf("text leaked: %s", s)
	}
}

func TestScanLinesLeavesUnfinishedLine(t *testing.T) {
	var got []string
	n, _, err := ScanLines(strings.NewReader("one\r\ntwo\nthr"), 100, func(b []byte) { got = append(got, string(b)) })
	if err != nil || n != int64(len("one\r\ntwo\n")) || strings.Join(got, ",") != "one,two" {
		t.Fatalf("%d %v %v", n, got, err)
	}
	// the finished line is read once the rest arrives
	got = nil
	n, _, _ = ScanLines(strings.NewReader("thr"+"ee\n"), 100, func(b []byte) { got = append(got, string(b)) })
	if n != 6 || got[0] != "three" {
		t.Errorf("%d %v", n, got)
	}
}

func TestSidechainAndValidID(t *testing.T) {
	l := `{"isSidechain":true,"message":{"id":"msg_sub","model":"claude-haiku-5-5","usage":{"output_tokens":3}}}`
	m, ok := ParseLine([]byte(l))
	if !ok || !m.Sidechain {
		t.Errorf("%+v %v", m, ok)
	}
	if ValidID("a b") || ValidID("") || ValidID(strings.Repeat("a", 129)) || !ValidID("msg_01-AB.c:d") {
		t.Error("id allowlist")
	}
}
