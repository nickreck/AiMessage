// Package claudetranscript reads token usage out of Claude Code transcript
// files (JSONL). It decodes only numeric usage, the model, ids and timestamps.
// Prompt text, tool input and tool output are never decoded, stored or logged.
package claudetranscript

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/nickreck/aimessage/internal/pricing"
)

// Limits that keep a hostile or corrupt transcript from costing memory or
// producing absurd figures.
const (
	// MaxLineBytes is the longest line that is parsed; longer ones are skipped.
	MaxLineBytes = 4 << 20
	// MaxTokens is the largest token count accepted for one field.
	MaxTokens = int64(1e13)
	// MaxMessages caps the distinct messages kept from one parse.
	MaxMessages = 200_000
)

// @mitigates transcript-reader against injection and log forging with an id allowlist
var idChars = regexp.MustCompile(`^[A-Za-z0-9_.:\-]{1,128}$`)

// ValidID reports whether an id is made of safe characters only.
func ValidID(id string) bool { return idChars.MatchString(id) }

// Message is one assistant message's real usage.
type Message struct {
	ID        string
	Model     string
	At        time.Time
	Sidechain bool
	Usage     pricing.UsageBreakdown
}

// Stats counts what a parse skipped, never why in terms of content.
type Stats struct {
	Lines    int
	Skipped  int
	TooLong  int
	Messages int
}

// line is the only shape ever decoded. Every other field in the file is
// ignored by the decoder and never copied.
type line struct {
	Timestamp string `json:"timestamp"`
	Sidechain bool   `json:"isSidechain"`
	Message   *struct {
		ID    string `json:"id"`
		Model string `json:"model"`
		Usage *struct {
			Input         *int64 `json:"input_tokens"`
			Output        *int64 `json:"output_tokens"`
			CacheRead     *int64 `json:"cache_read_input_tokens"`
			CacheCreation *int64 `json:"cache_creation_input_tokens"`
			Creation      *struct {
				M5 *int64 `json:"ephemeral_5m_input_tokens"`
				H1 *int64 `json:"ephemeral_1h_input_tokens"`
			} `json:"cache_creation"`
		} `json:"usage"`
	} `json:"message"`
}

// @mitigates prompt-text-disclosure by decoding only numeric usage, model, id and timestamp
// ParseLine decodes one transcript line. ok is false for anything that is not
// an assistant message with usage, or whose figures are out of range.
func ParseLine(b []byte) (Message, bool) {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || b[0] != '{' || len(b) > MaxLineBytes {
		return Message{}, false
	}
	var l line
	if json.Unmarshal(b, &l) != nil || l.Message == nil || l.Message.Usage == nil {
		return Message{}, false
	}
	m, u := l.Message, l.Message.Usage
	if !ValidID(m.ID) {
		return Message{}, false
	}
	var br pricing.UsageBreakdown
	for _, f := range []struct {
		src *int64
		dst *int64
	}{{u.Input, &br.Input}, {u.Output, &br.Output}, {u.CacheRead, &br.CacheReadInput}} {
		if f.src == nil {
			continue
		}
		if *f.src < 0 || *f.src > MaxTokens {
			return Message{}, false
		}
		*f.dst = *f.src
	}
	var total int64
	if u.CacheCreation != nil {
		total = *u.CacheCreation
	}
	if u.Creation != nil {
		for _, p := range []struct {
			src *int64
			dst *int64
		}{{u.Creation.M5, &br.CacheCreation5m}, {u.Creation.H1, &br.CacheCreation1h}} {
			if p.src == nil {
				continue
			}
			if *p.src < 0 || *p.src > MaxTokens {
				return Message{}, false
			}
			*p.dst = *p.src
		}
	}
	if total < 0 || total > MaxTokens {
		return Message{}, false
	}
	// Writes without a stated lifetime are the default 5-minute kind.
	if rest := total - br.CacheWrite(); rest > 0 {
		br.CacheCreation5m += rest
	}
	if br.Empty() {
		return Message{}, false
	}
	if !validModel(m.Model) {
		return Message{}, false
	}
	at, _ := time.Parse(time.RFC3339Nano, l.Timestamp)
	return Message{ID: m.ID, Model: m.Model, At: at, Sidechain: l.Sidechain, Usage: br}, true
}

var modelChars = regexp.MustCompile(`^[A-Za-z0-9_.:\-/\[\] ]{0,128}$`)

func validModel(s string) bool { return modelChars.MatchString(s) }

// Merge folds a repeat of the same message into the kept one. Claude Code
// writes each content block of a message as its own line, each repeating the
// message's usage, and streaming can grow output_tokens between them, so the
// kept figure per kind is the largest seen. Counting twice never happens.
func (m *Message) Merge(o Message) {
	u, v := &m.Usage, o.Usage
	u.Input = max(u.Input, v.Input)
	u.Output = max(u.Output, v.Output)
	u.CacheReadInput = max(u.CacheReadInput, v.CacheReadInput)
	u.CacheCreation5m = max(u.CacheCreation5m, v.CacheCreation5m)
	u.CacheCreation1h = max(u.CacheCreation1h, v.CacheCreation1h)
	if m.At.IsZero() || (!o.At.IsZero() && o.At.Before(m.At)) {
		m.At = o.At
	}
	if m.Model == "" {
		m.Model = o.Model
	}
}

// @mitigates memory-exhaustion from oversized transcript lines by skipping any line over max without buffering it
// ScanLines calls fn for each complete (newline-terminated) line of r and
// returns how many bytes those lines took, newlines included. A last line with
// no newline yet is neither passed nor counted, so a caller can resume from the
// returned offset once it is finished. Lines longer than max are skipped,
// counted in tooLong, and never held in memory.
func ScanLines(r io.Reader, max int, fn func([]byte)) (consumed int64, tooLong int, err error) {
	br := bufio.NewReaderSize(r, 64<<10)
	var buf []byte
	var pending int64 // bytes of the line being assembled
	over := false
	for {
		chunk, rerr := br.ReadSlice('\n')
		pending += int64(len(chunk))
		if !over {
			if len(buf)+len(chunk) > max+1 {
				over = true
				buf = buf[:0]
			} else {
				buf = append(buf, chunk...)
			}
		}
		switch rerr {
		case nil:
			if over {
				tooLong++
			} else {
				fn(bytes.TrimRight(buf, "\r\n"))
			}
			consumed += pending
			buf, pending, over = buf[:0], 0, false
		case bufio.ErrBufferFull:
			// the line continues in the next read
		case io.EOF:
			return consumed, tooLong, nil
		default:
			return consumed, tooLong, rerr
		}
	}
}

// Parse reads a whole transcript and returns one entry per message id,
// ordered by time. Bad lines are skipped one by one; they never fail the parse.
func Parse(r io.Reader) ([]Message, Stats, error) {
	byID := map[string]*Message{}
	var st Stats
	_, tooLong, err := ScanLines(r, MaxLineBytes, func(b []byte) {
		st.Lines++
		m, ok := ParseLine(b)
		if !ok {
			st.Skipped++
			return
		}
		if cur, seen := byID[m.ID]; seen {
			cur.Merge(m)
			return
		}
		if len(byID) >= MaxMessages {
			st.Skipped++
			return
		}
		byID[m.ID] = &m
	})
	st.TooLong = tooLong
	out := make([]Message, 0, len(byID))
	for _, m := range byID {
		out = append(out, *m)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].At.Equal(out[j].At) {
			return out[i].At.Before(out[j].At)
		}
		return out[i].ID < out[j].ID
	})
	st.Messages = len(out)
	return out, st, err
}

// SubagentFiles lists the sub-agent transcripts that belong to a session's
// transcript: <transcript without .jsonl>/subagents/*.jsonl.
func SubagentFiles(transcript string) []string {
	dir := strings.TrimSuffix(transcript, ".jsonl")
	files, _ := filepath.Glob(filepath.Join(dir, "subagents", "*.jsonl"))
	sort.Strings(files)
	return files
}

// ParseFiles parses several transcripts as one: a message id seen in more than
// one file counts once.
func ParseFiles(paths []string) ([]Message, Stats, error) {
	byID := map[string]*Message{}
	var st Stats
	var firstErr error
	for _, p := range paths {
		f, err := os.Open(p)
		if err != nil {
			if firstErr == nil && !os.IsNotExist(err) {
				firstErr = err
			}
			continue
		}
		msgs, s, err := Parse(f)
		_ = f.Close()
		if err != nil && firstErr == nil {
			firstErr = err
		}
		st.Lines += s.Lines
		st.Skipped += s.Skipped
		st.TooLong += s.TooLong
		for _, m := range msgs {
			if cur, ok := byID[m.ID]; ok {
				cur.Merge(m)
				continue
			}
			m := m
			byID[m.ID] = &m
		}
	}
	out := make([]Message, 0, len(byID))
	for _, m := range byID {
		out = append(out, *m)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].At.Equal(out[j].At) {
			return out[i].At.Before(out[j].At)
		}
		return out[i].ID < out[j].ID
	})
	st.Messages = len(out)
	return out, st, firstErr
}
