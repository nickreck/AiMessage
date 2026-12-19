package cli

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/nickreck/aimessage/internal/client"
	"github.com/nickreck/aimessage/internal/daemon"
)

const (
	workEventsUsage    = "work events [--work ID] [--since 30d|RFC3339] [--text] [--format jsonl|csv]"
	workSummariesUsage = "work summaries [--since 30d|RFC3339] [--format csv|jsonl]"
)

// getFunc fetches a daemon path and decodes the JSON answer into out.
type getFunc func(path string, out any) error

func daemonGet(path string, out any) error { return client.Do(http.MethodGet, path, nil, out) }

type exportFlags struct {
	work, since, format string
	text                bool
}

func parseExportFlags(args []string, usage, defFormat string, allowWork bool) (exportFlags, error) {
	f := exportFlags{format: defFormat}
	for i := 0; i < len(args); i++ {
		next := func() (string, bool) {
			if i+1 < len(args) {
				i++
				return args[i], true
			}
			return "", false
		}
		var ok bool
		switch {
		case args[i] == "--work" && allowWork:
			f.work, ok = next()
		case args[i] == "--since":
			f.since, ok = next()
		case args[i] == "--format":
			f.format, ok = next()
		case args[i] == "--text" && allowWork:
			f.text, ok = true, true
		}
		if !ok {
			return f, usageErr(usage)
		}
	}
	if f.format != "jsonl" && f.format != "csv" {
		return f, usageErr(usage)
	}
	return f, nil
}

// workEventsCmd is `work events`: the job event stream as JSON lines or CSV. Without --work it
// follows next_cursor until the daemon has no more.
func workEventsCmd(args []string) error {
	f, err := parseExportFlags(args, workEventsUsage, "jsonl", true)
	if err != nil {
		return err
	}
	if f.work != "" {
		w, err := workRef(f.work)
		if err != nil {
			return err
		}
		f.work = w.ID
	}
	return runWorkEvents(daemonGet, os.Stdout, f)
}

func runWorkEvents(get getFunc, out io.Writer, f exportFlags) error {
	w := newEventWriter(out, f.format)
	text := ""
	if f.text {
		text = "1"
	}
	if f.work != "" {
		var r daemon.JobEventsReply
		if err := get("/v1/work/"+f.work+"/events?text="+text, &r); err != nil {
			return err
		}
		for _, e := range r.Events {
			if err := w.write(e); err != nil {
				return err
			}
		}
		return w.flush()
	}
	cursor := ""
	for {
		q := url.Values{"limit": {"5000"}}
		if f.since != "" {
			q.Set("since", f.since)
		}
		if f.text {
			q.Set("text", "1")
		}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var r daemon.JobEventsReply
		if err := get("/v1/work/events?"+q.Encode(), &r); err != nil {
			return err
		}
		for _, e := range r.Events {
			if err := w.write(e); err != nil {
				return err
			}
		}
		if r.NextCursor == "" || r.NextCursor == cursor {
			return w.flush()
		}
		cursor = r.NextCursor
	}
}

// workSummariesCmd is `work summaries`: one row per job as CSV or JSON lines.
func workSummariesCmd(args []string) error {
	f, err := parseExportFlags(args, workSummariesUsage, "csv", false)
	if err != nil {
		return err
	}
	return runWorkSummaries(daemonGet, os.Stdout, f)
}

func runWorkSummaries(get getFunc, out io.Writer, f exportFlags) error {
	path := "/v1/work/summaries"
	if f.since != "" {
		path += "?since=" + url.QueryEscape(f.since)
	}
	var r daemon.JobSummariesReply
	if err := get(path, &r); err != nil {
		return err
	}
	w := newEventWriter(out, f.format)
	for _, s := range r.Summaries {
		if err := w.write(s); err != nil {
			return err
		}
	}
	return w.flush()
}

// eventWriter writes values as JSON lines, or as CSV: one column per top-level JSON field, in
// the struct's order, with objects and arrays as one JSON string. The header comes from the first
// row (an empty export prints nothing).
type eventWriter struct {
	out    io.Writer
	csv    *csv.Writer
	header []string
}

func newEventWriter(out io.Writer, format string) *eventWriter {
	w := &eventWriter{out: out}
	if format == "csv" {
		w.csv = csv.NewWriter(out)
	}
	return w
}

func (w *eventWriter) write(v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if w.csv == nil {
		_, err = fmt.Fprintf(w.out, "%s\n", raw)
		return err
	}
	cols, err := orderedFields(raw)
	if err != nil {
		return err
	}
	if w.header == nil {
		for _, c := range cols {
			w.header = append(w.header, c.name)
		}
		if err := w.csv.Write(w.header); err != nil {
			return err
		}
	}
	byName := map[string]string{}
	for _, c := range cols {
		byName[c.name] = c.value
	}
	row := make([]string, len(w.header))
	for i, h := range w.header {
		row[i] = byName[h]
	}
	return w.csv.Write(row)
}

func (w *eventWriter) flush() error {
	if w.csv == nil {
		return nil
	}
	w.csv.Flush()
	return w.csv.Error()
}

type field struct{ name, value string }

// orderedFields reads a JSON object's fields in document order as CSV cells.
func orderedFields(raw []byte) ([]field, error) {
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	var out []field
	for dec.More() {
		k, err := dec.Token()
		if err != nil {
			return nil, err
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		out = append(out, field{k.(string), cell(v)})
	}
	return out, nil
}

func cell(v json.RawMessage) string {
	s := string(v)
	switch {
	case s == "null":
		return ""
	case strings.HasPrefix(s, `"`):
		var str string
		if json.Unmarshal(v, &str) == nil {
			return str
		}
	case strings.HasPrefix(s, "{"), strings.HasPrefix(s, "["):
		return s
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return s
}
