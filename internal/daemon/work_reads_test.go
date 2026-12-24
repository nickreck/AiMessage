package daemon

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/events"
	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/store/storetest"
	"github.com/nickreck/guild/internal/work"
)

// workReadsFixture is a store mock with three commissions: w1 (open, approved graph version 1 while
// version 2 is the newest, a manager, a builder and a reviewer that both recorded pull request #5,
// an integration pull request, a chat read up to entry 2 and an open question), w2 (closed, run by
// a single worker that opened pull request #9) and w3 (open, its newest graph the approved one, no
// sessions). Every time in it is fixed, so the JSON it gives is the same on every run.
type workReadsFixture struct {
	m       *storetest.Mock
	works   map[string]store.Work
	entries map[string][]store.WorkEntry
}

// workReadsAt is the fixture's clock: base plus h hours.
func workReadsAt(h int) time.Time {
	return time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC).Add(time.Duration(h) * time.Hour)
}

func newWorkReadsFixture(t *testing.T) *workReadsFixture {
	t.Helper()
	t.Setenv("GUILD_HOME", t.TempDir())
	at := workReadsAt
	micros := func(n int64) *int64 { return &n }
	f := &workReadsFixture{m: storetest.New(), works: map[string]store.Work{
		"w1": {ID: "w1", Title: "Speed up the list", Repo: "app", Objective: "Make the list fast", Phase: work.PhaseImplementing, ManagerSession: "m1",
			PlanVersion: 2, ApprovedVersion: 1, CreatedAt: at(0), UpdatedAt: at(5)},
		"w2": {ID: "w2", Title: "Fix the typo", Repo: "app", Phase: work.PhaseDone, ManagerSession: "m2", WorkerSession: "k2", Closed: true, CreatedAt: at(-48), UpdatedAt: at(-40)},
		"w3": {ID: "w3", Title: "Tidy the docs", Repo: "app", Phase: work.PhaseImplementing, PlanVersion: 1, ApprovedVersion: 1, CreatedAt: at(-24), UpdatedAt: at(-20)},
	}}
	ids := map[string]int64{}
	entry := func(e store.WorkEntry) store.WorkEntry {
		ids[e.WorkID]++
		e.ID = ids[e.WorkID]
		e.At = at(int(e.ID))
		return e
	}
	resolved := at(3)
	f.entries = map[string][]store.WorkEntry{"w1": {
		entry(store.WorkEntry{WorkID: "w1", Kind: work.KindDirective, FromRole: work.RoleOwner, ToRole: work.RoleManager, Body: "Please start"}),
		entry(store.WorkEntry{WorkID: "w1", Kind: work.KindPlannerReply, FromRole: work.RoleManager, ToRole: work.RoleOwner, Body: "Starting", ReplyTo: 1}),
		entry(store.WorkEntry{WorkID: "w1", Kind: work.KindProgress, FromRole: work.RoleSystem, ToRole: work.RoleOwner, Title: "Piece started: p1"}),
		entry(store.WorkEntry{WorkID: "w1", Kind: work.KindCheckpoint, FromRole: work.RoleManager, ToRole: work.RoleOwner, Title: "Halfway", Body: "Half done"}),
		entry(store.WorkEntry{WorkID: "w1", Kind: work.KindOwnerQuestion, FromRole: work.RoleManager, ToRole: work.RoleOwner, Title: "Which colour?",
			Data: map[string]any{"questions": []any{map[string]any{"question": "Which colour?"}}}}),
		entry(store.WorkEntry{WorkID: "w1", Kind: work.KindDirective, FromRole: work.RoleOwner, ToRole: work.RoleManager, Title: "Owner message to the worker", Body: "Mirror"}),
		entry(store.WorkEntry{WorkID: "w1", Kind: work.KindDeliverable, FromRole: work.RoleSystem, ToRole: work.RoleOwner, Title: "Pull request opened",
			Data: map[string]any{"kind": "pr", "url": "https://example.test/pr/12", "number": float64(12), "title": "Speed up the list", "state": "OPEN"}}),
		entry(store.WorkEntry{WorkID: "w1", Kind: work.KindDeliverableState, FromRole: work.RoleSystem, ToRole: work.RoleOwner,
			Data: map[string]any{"number": float64(12), "state": "MERGED"}}),
		entry(store.WorkEntry{WorkID: "w1", Kind: work.KindConsult, FromRole: work.RoleWorker, ToRole: work.RoleManager, Body: "Which file?"}),
		entry(store.WorkEntry{WorkID: "w1", Kind: work.KindPlannerReply, FromRole: work.RoleManager, ToRole: work.RoleOwner, Body: "Done soon", ResolvedAt: &resolved}),
	}, "w2": {
		entry(store.WorkEntry{WorkID: "w2", Kind: work.KindPlannerReply, FromRole: work.RoleManager, ToRole: work.RoleOwner, Body: "Fixed"}),
	}}
	recs := map[string]store.Session{
		"m1": {ID: "m1", WorkID: "w1", Role: sessions.RoleManager, Status: "idle", Model: "claude-opus-5-5", Effort: "high", StartedAt: at(0)},
		"b1": {ID: "b1", WorkID: "w1", Role: "worker", Status: "working", Branch: "agent/p1", StartedAt: at(2)},
		"r1": {ID: "r1", WorkID: "w1", Role: "reviewer", Status: "finished", Closed: true, StartedAt: at(3)},
		"m2": {ID: "m2", WorkID: "w2", Role: sessions.RoleManager, Status: "finished", Closed: true, Model: "claude-sonnet-5-5", StartedAt: at(-48)},
		"k2": {ID: "k2", WorkID: "w2", Role: "worker", Status: "finished", Closed: true, StartedAt: at(-47)},
	}
	ofWork := map[string][]string{"w1": {"b1", "m1", "r1"}, "w2": {"k2", "m2"}}
	usageRows := []store.Usage{
		{SessionID: "m1", Tool: "claude", Model: "claude-opus-5-5", CostMicros: micros(12_000), InputTokens: micros(100), OutputTokens: micros(10), DedupeKey: "u1", At: at(1)},
		{SessionID: "b1", Tool: "claude", Model: "claude-opus-5-5", CostMicros: micros(340_000), InputTokens: micros(900), OutputTokens: micros(90), DedupeKey: "u2", At: at(2)},
		{SessionID: "k2", Tool: "claude", Model: "claude-sonnet-5-5", CostMicros: micros(5_600), InputTokens: micros(50), OutputTokens: micros(5), DedupeKey: "u3", At: at(-46)},
	}
	pr5 := store.SessionPR{Number: 5, URL: "https://example.test/pr/5", Title: "Piece p1", State: "OPEN", CI: "passing", UpdatedAt: at(4),
		Checks: []store.Check{{Name: "test", State: "passing"}}, Comments: []store.PRComment{{ID: "c1", Author: "bot", Body: "Looks fine", At: at(4)}}}
	prs := map[string][]store.SessionPR{
		"b1": {pr5},
		"r1": {pr5},
		"k2": {{Number: 9, URL: "https://example.test/pr/9", Title: "Fix the typo", State: "MERGED", UpdatedAt: at(-41), Checks: []store.Check{}, Comments: []store.PRComment{}}},
	}
	graphJSON := func(ids ...string) string {
		var g factory.Graph
		for _, id := range ids {
			g.Pieces = append(g.Pieces, factory.Piece{ID: id, Title: "Piece " + id, Kind: factory.KindBackend})
		}
		b, err := json.Marshal(g)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	graphs := map[string][]store.WorkGraph{
		"w1": {{WorkID: "w1", Version: 1, GraphJSON: graphJSON("p1", "p2"), PlanGrade: 3, CreatedAt: at(1)}, {WorkID: "w1", Version: 2, GraphJSON: graphJSON("p1", "p2", "p3"), PlanGrade: 4, CreatedAt: at(4)}},
		"w3": {{WorkID: "w3", Version: 1, GraphJSON: graphJSON("d1"), CreatedAt: at(-22)}},
	}
	pieces := map[string][]store.WorkPiece{
		"w1/1": {{WorkID: "w1", Version: 1, ID: "p1", Kind: "backend", Status: store.PieceStatusBuilding, SessionID: "b1", Branch: "agent/p1"}, {WorkID: "w1", Version: 1, ID: "p2", Kind: "backend", Status: store.PieceStatusMerged}},
		"w1/2": {{WorkID: "w1", Version: 2, ID: "p1", Kind: "backend", Status: store.PieceStatusPlanned}, {WorkID: "w1", Version: 2, ID: "p2", Kind: "backend", Status: store.PieceStatusPlanned}, {WorkID: "w1", Version: 2, ID: "p3", Kind: "backend", Status: store.PieceStatusPlanned}},
		"w3/1": {{WorkID: "w3", Version: 1, ID: "d1", Kind: "docs", Status: store.PieceStatusReady}},
	}
	m := f.m
	m.LoadConfigFunc = func() (config.Config, error) { return config.Default(), nil }
	m.ListWorkFunc = func(all bool) ([]store.Work, error) {
		var out []store.Work
		for _, id := range []string{"w1", "w3", "w2"} {
			if w := f.works[id]; all || !w.Closed {
				out = append(out, w)
			}
		}
		return out, nil
	}
	m.GetWorkFunc = func(id string) (store.Work, error) {
		if w, ok := f.works[id]; ok {
			return w, nil
		}
		return store.Work{}, store.ErrNoWork
	}
	m.GetSessionFunc = func(id string) (store.Session, error) {
		if r, ok := recs[id]; ok {
			return r, nil
		}
		return store.Session{}, sql.ErrNoRows
	}
	m.SessionsOfWorkFunc = func(workID string) ([]store.Session, error) {
		out := []store.Session{}
		for _, id := range ofWork[workID] {
			out = append(out, recs[id])
		}
		return out, nil
	}
	m.UsageOfSessionsFunc = func(ids []string) ([]store.Usage, error) {
		out := []store.Usage{}
		for _, u := range usageRows {
			if slices.Contains(ids, u.SessionID) {
				out = append(out, u)
			}
		}
		return out, nil
	}
	m.PRsOfSessionsFunc = func(ids []string) (map[string][]store.SessionPR, error) {
		out := map[string][]store.SessionPR{}
		for _, id := range ids {
			for _, pr := range prs[id] {
				pr.Comments = []store.PRComment{}
				out[id] = append(out[id], pr)
			}
		}
		return out, nil
	}
	m.LatestGraphFunc = func(workID string, maxVersion int) (store.WorkGraph, bool, error) {
		list := graphs[workID]
		for i := len(list) - 1; i >= 0; i-- {
			if maxVersion == 0 || list[i].Version <= maxVersion {
				return list[i], true, nil
			}
		}
		return store.WorkGraph{}, false, nil
	}
	m.PiecesFunc = func(workID string, version int) ([]store.WorkPiece, error) {
		return append([]store.WorkPiece{}, pieces[workID+"/"+strconv.Itoa(version)]...), nil
	}
	m.PlanInStateFunc = func(workID, state string) (store.WorkPlan, bool, error) {
		if workID == "w1" && state == store.PlanCurrent {
			return store.WorkPlan{WorkID: "w1", Version: 2, Body: "# Plan\n\nDo it.", State: store.PlanCurrent, CreatedAt: at(1)}, true, nil
		}
		return store.WorkPlan{}, false, nil
	}
	m.KVGetFunc = func(key string) (string, bool, error) {
		if key == "chatread:w1" {
			return "2", true, nil
		}
		return "", false, nil
	}
	m.ListEntriesFunc = func(workID string, after int64, limit int) ([]store.WorkEntry, error) {
		out := []store.WorkEntry{}
		for _, e := range f.entries[workID] {
			if e.ID > after && (limit <= 0 || len(out) < limit) {
				out = append(out, e)
			}
		}
		return out, nil
	}
	m.EntriesOfKindFunc = func(workID, kind string) ([]store.WorkEntry, error) {
		out := []store.WorkEntry{}
		for _, e := range f.entries[workID] {
			if e.Kind == kind {
				out = append(out, e)
			}
		}
		return out, nil
	}
	m.OwnerItemsFunc = func(workID string) ([]store.WorkEntry, error) {
		out := []store.WorkEntry{}
		for _, e := range f.entries[workID] {
			if e.Kind == work.KindOwnerQuestion && e.ResolvedAt == nil {
				out = append(out, e)
			}
		}
		return out, nil
	}
	m.OpenConsultsFunc = func(workID string) ([]store.WorkEntry, error) {
		out := []store.WorkEntry{}
		for _, e := range f.entries[workID] {
			if e.Kind == work.KindConsult {
				out = append(out, e)
			}
		}
		return out, nil
	}
	m.PieceSessionMapFunc = func(workID string) (map[string][]string, error) {
		if workID == "w1" {
			return map[string][]string{"p1": {"b1"}}, nil
		}
		return map[string][]string{}, nil
	}
	m.ReviewSessionMapFunc = func(workID string) (map[string][]string, error) {
		if workID == "w1" {
			return map[string][]string{"p1": {"r1"}}, nil
		}
		return map[string][]string{}, nil
	}
	return f
}

// server is a daemon on the fixture's mock, with no live sessions.
func (f *workReadsFixture) server() *Server {
	return &Server{store: f.m, sess: sessions.New(f.m, events.New(), "guild"), quit: make(chan struct{})}
}

// get answers one request of the work routes and returns the body, indented so a difference is
// easy to read.
func (f *workReadsFixture) get(t *testing.T, s *Server, path string, handler func(http.ResponseWriter, *http.Request), id string) []byte {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if id != "" {
		req.SetPathValue("id", id)
	}
	rec := httptest.NewRecorder()
	handler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d %s", path, rec.Code, rec.Body)
	}
	var out bytes.Buffer
	if err := json.Indent(&out, rec.Body.Bytes(), "", "  "); err != nil {
		t.Fatal(err)
	}
	return append(out.Bytes(), '\n')
}

// The work list and the work detail answer exactly what they answered before their reads were cut
// down: the files under testdata/work_reads were written by the code before that change.
func TestWorkListAndDetailJSONUnchanged(t *testing.T) {
	f := newWorkReadsFixture(t)
	s := f.server()
	for _, c := range []struct {
		name, path, id string
		handler        func(http.ResponseWriter, *http.Request)
	}{
		{"list.json", "/v1/work?all=1", "", s.listWork},
		{"detail_w1.json", "/v1/work/w1", "w1", s.getWork},
		{"detail_w2.json", "/v1/work/w2", "w2", s.getWork},
		{"detail_w3.json", "/v1/work/w3", "w3", s.getWork},
	} {
		got := f.get(t, s, c.path, c.handler, c.id)
		file := filepath.Join("testdata", "work_reads", c.name)
		want, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("GET %s changed; got:\n%s\nwant (%s):\n%s", c.path, got, file, want)
		}
	}
}

// storeCalls is how many calls of each store method the mock answered, and in all.
func storeCalls(m *storetest.Mock) (map[string]int, int) {
	api := reflect.TypeOf((*store.API)(nil)).Elem()
	by, total := map[string]int{}, 0
	for i := range api.NumMethod() {
		name := api.Method(i).Name
		if n := len(m.Calls(name)); n > 0 {
			by[name], total = n, total+n
		}
	}
	return by, total
}

// The work list reads the same number of times and the same ledger entries however long the read
// part of the ledgers is, reads every listed session's pull requests in one query, and never reads
// again a session its commission's session list already gave.
func TestListWorkReadsDoNotGrowWithTheLedger(t *testing.T) {
	calls := func(extra int) (map[string]int, int, *storetest.Mock) {
		f := newWorkReadsFixture(t)
		read := map[string]string{}
		for _, id := range []string{"w1", "w2"} {
			last := f.entries[id][len(f.entries[id])-1].ID
			for range extra {
				last++
				f.entries[id] = append(f.entries[id], store.WorkEntry{ID: last, WorkID: id, Kind: work.KindPlannerReply, FromRole: work.RoleManager, Body: "more"})
			}
			read["chatread:"+id] = strconv.FormatInt(last, 10)
		}
		f.m.KVGetFunc = func(key string) (string, bool, error) {
			v, ok := read[key]
			return v, ok, nil
		}
		entries, listEntries := 0, f.m.ListEntriesFunc
		f.m.ListEntriesFunc = func(workID string, after int64, limit int) ([]store.WorkEntry, error) {
			es, err := listEntries(workID, after, limit)
			entries += len(es)
			return es, err
		}
		f.get(t, f.server(), "/v1/work?all=1", f.server().listWork, "")
		by, _ := storeCalls(f.m)
		return by, entries, f.m
	}
	short, shortEntries, _ := calls(0)
	long, longEntries, m := calls(500)
	if !reflect.DeepEqual(short, long) {
		t.Errorf("store calls grew with the ledger:\nshort %v\nlong  %v", short, long)
	}
	if shortEntries != longEntries {
		t.Errorf("ledger entries read grew with the ledger: %d, then %d", shortEntries, longEntries)
	}
	if long["PRsOfSessions"] != 1 || long["ListPRs"] != 0 {
		t.Errorf("pull requests read %d times in one query and %d one session at a time, want 1 and 0", long["PRsOfSessions"], long["ListPRs"])
	}
	listed := map[string]bool{}
	for _, c := range m.Calls("SessionsOfWork") {
		recs, _ := m.SessionsOfWorkFunc(c[0].(string))
		for _, r := range recs {
			listed[r.ID] = true
		}
	}
	for _, c := range m.Calls("GetSession") {
		if id := c[0].(string); listed[id] {
			t.Errorf("session %s was read again after SessionsOfWork gave it", id)
		}
	}
	if len(listed) == 0 {
		t.Fatal("the fixture lists no sessions, so the test proves nothing")
	}
}

// The work detail loads a stored graph that is both the newest and the executed one once, reads
// the settings once on its own side, and reads no session its session list already gave.
func TestWorkDetailReadsOnce(t *testing.T) {
	for _, c := range []struct {
		id                       string
		latestGraph, pieces, cfg int
	}{
		// w3's newest graph is the one it executes; its forecast reads the settings twice more
		// in the work service.
		{id: "w3", latestGraph: 1, pieces: 1, cfg: 3},
		// w2 has no graph, so only the detail itself reads the settings.
		{id: "w2", latestGraph: 1, pieces: 0, cfg: 1},
	} {
		t.Run(c.id, func(t *testing.T) {
			f := newWorkReadsFixture(t)
			f.get(t, f.server(), "/v1/work/"+c.id, f.server().getWork, c.id)
			by, _ := storeCalls(f.m)
			if by["LatestGraph"] != c.latestGraph || by["Pieces"] != c.pieces {
				t.Errorf("graph read %d times and pieces %d times, want %d and %d", by["LatestGraph"], by["Pieces"], c.latestGraph, c.pieces)
			}
			if by["LoadConfig"] != c.cfg {
				t.Errorf("settings read %d times, want %d", by["LoadConfig"], c.cfg)
			}
			if by["GetSession"] != 0 || by["ListPRs"] != 0 || by["GetWork"] != 1 {
				t.Errorf("sessions read again %d times, pull requests one session at a time %d times, the commission %d times; want 0, 0, 1",
					by["GetSession"], by["ListPRs"], by["GetWork"])
			}
		})
	}
}
