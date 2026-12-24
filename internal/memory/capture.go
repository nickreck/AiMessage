package memory

import (
	"bufio"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
)

const (
	captureTailBytes = 40 << 10
	captureMinChars  = 600
	// Capture jobs use their own status so the record writer ignores them.
	captureQueued  = "capture"
	captureRunning = "capturing"
)

// TranscriptTail returns the last ~max bytes of a Claude JSONL transcript as
// "User:/Assistant:" text. Tool calls and results are left out.
func TranscriptTail(path string, max int) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	skipFirst := false
	if st, err := f.Stat(); err == nil && st.Size() > int64(max) {
		if _, err := f.Seek(st.Size()-int64(max), io.SeekStart); err != nil {
			return ""
		}
		skipFirst = true
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	var out strings.Builder
	for sc.Scan() {
		if skipFirst {
			skipFirst = false
			continue
		}
		var line struct {
			Type    string `json:"type"`
			IsMeta  bool   `json:"isMeta"`
			Message struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(sc.Bytes(), &line) != nil || line.IsMeta || (line.Type != "user" && line.Type != "assistant") {
			continue
		}
		text := contentText(line.Message.Content)
		if text == "" {
			continue
		}
		who := "User"
		if line.Type == "assistant" {
			who = "Assistant"
		}
		fmt.Fprintf(&out, "%s: %s\n\n", who, text)
	}
	return out.String()
}

func contentText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	var parts []string
	for _, b := range blocks {
		if b.Type == "text" && strings.TrimSpace(b.Text) != "" {
			parts = append(parts, strings.TrimSpace(b.Text))
		}
	}
	return strings.Join(parts, "\n")
}

// enqueueCapture stores the transcript tail for the daemon's capture worker.
// It skips short transcripts and returns 0 when nothing was queued.
func (s *Service) enqueueCapture(payload map[string]any, cwd string) (int64, error) {
	path, _ := payload["transcript_path"].(string)
	if path == "" || (cwd != "" && ResolveProject(cwd).Ignored) {
		return 0, nil
	}
	text := TranscriptTail(path, captureTailBytes)
	if len(strings.TrimSpace(text)) < captureMinChars {
		return 0, nil
	}
	raw, _ := json.Marshal(map[string]any{"text": Redact(text), "cwd": cwd})
	res, err := s.db.Exec(`INSERT INTO jobs(kind, payload, status, created_at) VALUES('capture',?,?,strftime('%s','now'))`, string(raw), captureQueued)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// CapturePrompt asks an agent to turn a transcript into durable records.
func CapturePrompt(text string) string {
	return `Read this coding-session transcript excerpt and extract only durable knowledge worth remembering in future sessions: decisions and why, lessons learned, problems with their solutions, user preferences, and stable facts about the project. Skip chatter, progress narration, and anything temporary.

Reply with ONLY a JSON array (no prose, no code fence) of at most 8 objects. Each object has "kind" (one of record_decision, record_lesson, record_problem_solution, record_preference, record_fact), plus "name" (short title) and "summary" (one or two sentences); record_problem_solution uses "problem" and "solution" instead of "name". Reply [] if nothing qualifies.

Transcript:
` + text
}

// ParseCapture extracts record items from a model reply.
func ParseCapture(reply, cwd string) []any {
	start, end := strings.Index(reply, "["), strings.LastIndex(reply, "]")
	if start < 0 || end < start {
		return nil
	}
	var items []map[string]any
	if json.Unmarshal([]byte(reply[start:end+1]), &items) != nil {
		return nil
	}
	allowed := map[string]bool{"record_decision": true, "record_lesson": true, "record_problem_solution": true, "record_preference": true, "record_fact": true}
	var out []any
	for _, it := range items {
		if len(out) == 8 {
			break
		}
		if !allowed[str(it, "kind")] {
			continue
		}
		it["cwd"] = cwd
		out = append(out, it)
	}
	return out
}

// RunCapture processes queued capture jobs with summarize (an agent call).
// It reports how many jobs were handled. Jobs that fail are marked "error".
func (s *Service) RunCapture(summarize func(prompt string) (string, error)) int {
	// A job left "capturing" by a crashed daemon would never run again. The
	// worker runs jobs one at a time, so on its first pass nothing is in flight.
	s.captureReset.Do(func() {
		_, _ = s.db.Exec(`UPDATE jobs SET status=? WHERE status=?`, captureQueued, captureRunning)
	})
	type job struct {
		id  int64
		raw string
	}
	jobs, err := queryKept(&s.db, "capture jobs", func(rows *sql.Rows) (j job, err error) {
		err = rows.Scan(&j.id, &j.raw)
		return j, err
	}, `SELECT id, payload FROM jobs WHERE status=? ORDER BY id LIMIT 3`, captureQueued)
	if err != nil {
		slog.Warn("memory: capture skips this pass", "err", err)
		return 0
	}
	for _, j := range jobs {
		res, err := s.db.Exec(`UPDATE jobs SET status=? WHERE id=? AND status=?`, captureRunning, j.id, captureQueued)
		if n, _ := res.RowsAffected(); err != nil || n == 0 {
			continue
		}
		status := "done"
		var p struct{ Text, Cwd string }
		_ = json.Unmarshal([]byte(j.raw), &p)
		reply, err := summarize(CapturePrompt(p.Text))
		if err != nil {
			status = "error"
		} else if items := ParseCapture(reply, p.Cwd); len(items) > 0 {
			if _, err := s.Record("record_batch", map[string]any{"items": items}); err != nil {
				status = "error"
			}
		}
		_, _ = s.db.Exec(`UPDATE jobs SET status=? WHERE id=?`, status, j.id)
	}
	return len(jobs)
}
