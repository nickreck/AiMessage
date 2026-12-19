package cli

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeJobAPI serves two pages of events and one summary, and records the paths asked.
func fakeJobAPI(t *testing.T) (getFunc, *[]string) {
	t.Helper()
	var asked []string
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/work/events", func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.RequestURI())
		if r.URL.Query().Get("cursor") == "" {
			_, _ = w.Write([]byte(`{"events":[{"schema_version":1,"id":"a","kind":"phase","attrs":{"to":"x"}},{"schema_version":1,"id":"b","kind":"note","attrs":null}],"next_cursor":"5:b"}`))
			return
		}
		_, _ = w.Write([]byte(`{"events":[{"schema_version":1,"id":"c","kind":"note","attrs":null}],"next_cursor":""}`))
	})
	mux.HandleFunc("/v1/work/job1/events", func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.RequestURI())
		_, _ = w.Write([]byte(`{"events":[{"schema_version":1,"id":"j","kind":"note"}],"next_cursor":""}`))
	})
	mux.HandleFunc("/v1/work/summaries", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"summaries":[{"work_id":"job1","title":"A, \"quoted\" title","lead_time_sec":12.5,"models":["m1","m2"]}]}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return func(path string, out any) error {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		return json.NewDecoder(resp.Body).Decode(out)
	}, &asked
}

func TestWorkEventsOfOneJobPrintsJSONLines(t *testing.T) {
	get, _ := fakeJobAPI(t)
	var out bytes.Buffer
	if err := runWorkEvents(get, &out, exportFlags{work: "job1", format: "jsonl"}); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 1 || !json.Valid([]byte(lines[0])) {
		t.Fatalf("%q", out.String())
	}
}

func TestWorkEventsFollowsTheCursor(t *testing.T) {
	get, asked := fakeJobAPI(t)
	var out bytes.Buffer
	if err := runWorkEvents(get, &out, exportFlags{since: "30d", format: "jsonl"}); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, l := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var e struct{ ID string }
		if err := json.Unmarshal([]byte(l), &e); err != nil {
			t.Fatalf("%q: %v", l, err)
		}
		ids = append(ids, e.ID)
	}
	if strings.Join(ids, "") != "abc" || len(*asked) != 2 || !strings.Contains((*asked)[1], "cursor=5%3Ab") || !strings.Contains((*asked)[0], "since=30d") {
		t.Fatalf("ids %v asked %v", ids, *asked)
	}
}

func TestWorkEventsCSVKeepsAttrsInOneColumn(t *testing.T) {
	get, _ := fakeJobAPI(t)
	var out bytes.Buffer
	if err := runWorkEvents(get, &out, exportFlags{format: "csv"}); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(&out).ReadAll()
	if err != nil || len(rows) != 4 || rows[0][len(rows[0])-1] != "attrs" || rows[1][len(rows[1])-1] != `{"to":"x"}` {
		t.Fatalf("%v %v", rows, err)
	}
}

func TestWorkSummariesCSVPrintsHeaderAndARow(t *testing.T) {
	get, _ := fakeJobAPI(t)
	var out bytes.Buffer
	if err := runWorkSummaries(get, &out, exportFlags{format: "csv"}); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(&out).ReadAll()
	if err != nil || len(rows) != 2 || len(rows[0]) != len(rows[1]) {
		t.Fatalf("%v %v", rows, err)
	}
	col := map[string]string{}
	for i, h := range rows[0] {
		col[h] = rows[1][i]
	}
	if col["work_id"] != "job1" || col["title"] != `A, "quoted" title` || col["lead_time_sec"] != "12.5" {
		t.Fatalf("%v", col)
	}
}

func TestWorkEventsFlags(t *testing.T) {
	for _, bad := range [][]string{{"--format", "xml"}, {"--since"}, {"--nope"}} {
		if _, err := parseExportFlags(bad, "u", "jsonl", true); err == nil {
			t.Errorf("%v: want a usage error", bad)
		}
	}
	if _, err := parseExportFlags([]string{"--work", "x"}, "u", "csv", false); err == nil {
		t.Error("summaries takes no --work")
	}
}
