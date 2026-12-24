package daemon

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/cloudapi/wire"
	"github.com/nickreck/guild/internal/chat"
	"github.com/nickreck/guild/internal/cloudsync"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/events"
	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/store/storetest"
	"github.com/nickreck/guild/internal/usage"
)

// usageFixture is a store mock with commission w (manager m1, builder b1, reviewer r1 of piece
// p1, whole-change reviewer rw, and a builder "gone" whose session record was deleted but whose
// usage stays), an errand x1, and usage of all of them and of a session of nothing, spread over
// this month and the last. all is every usage row, oldest first, as the whole table read gave it.
type usageFixture struct {
	m   *storetest.Mock
	wk  store.Work
	all []store.Usage
}

func newUsageFixture(t *testing.T) *usageFixture {
	t.Helper()
	t.Setenv("GUILD_HOME", t.TempDir())
	now := time.Now()
	price := func(m int64) *int64 { return &m }
	at := func(h int) time.Time { return time.Unix(now.Add(time.Duration(h)*time.Hour).Unix(), 0) }
	f := &usageFixture{m: storetest.New(), wk: store.Work{ID: "w", Repo: "app", ManagerSession: "m1", Phase: "implementing", CreatedAt: at(-24 * 50)}}
	for i, e := range []struct {
		session string
		hours   int
		cost    *int64
	}{
		{"m1", -24 * 45, price(1_000)}, {"b1", -24 * 40, price(20_000)}, {"x1", -24 * 35, price(300)},
		{"gone", -24 * 33, price(4_000)}, {"m1", -24 * 3, price(50_000)}, {"b1", -30, price(600)},
		{"r1", -20, price(7_000)}, {"rw", -10, price(80)}, {"x1", -5, nil}, {"other", -3, price(9)},
		{"b1", -2, price(10)}, {"", -1, price(1)},
	} {
		f.all = append(f.all, store.Usage{SessionID: e.session, Tool: "claude", Model: "claude-opus-5-5", CostMicros: e.cost,
			InputTokens: price(int64(100 * (i + 1))), OutputTokens: price(10), Classification: "estimated", DedupeKey: string(rune('a' + i)), At: at(e.hours)})
	}
	slices.SortStableFunc(f.all, func(a, b store.Usage) int { return a.At.Compare(b.At) })
	recs := map[string]store.Session{
		"m1": {ID: "m1", WorkID: "w", Role: sessions.RoleManager, Status: "idle", StartedAt: at(-24 * 50)},
		"b1": {ID: "b1", WorkID: "w", Role: "worker", Status: "idle", StartedAt: at(-24 * 41)},
		"r1": {ID: "r1", WorkID: "w", Role: "reviewer", Status: "idle", StartedAt: at(-21)},
		"rw": {ID: "rw", WorkID: "w", Role: "reviewer", Status: "idle", StartedAt: at(-11)},
		"x1": {ID: "x1", Status: "idle", StartedAt: at(-24 * 36)},
	}
	m := f.m
	m.ListUsageFunc = func(session string, since time.Time) ([]store.Usage, error) {
		if session == "" && since.IsZero() {
			t.Fatal("every usage row was read")
		}
		var out []store.Usage
		for _, u := range f.all {
			if (session == "" || u.SessionID == session) && u.At.Unix() >= since.Unix() {
				out = append(out, u)
			}
		}
		return out, nil
	}
	m.UsageOfSessionsFunc = func(ids []string) ([]store.Usage, error) {
		out := []store.Usage{}
		for _, u := range f.all {
			if slices.Contains(ids, u.SessionID) {
				out = append(out, u)
			}
		}
		return out, nil
	}
	m.LastUsageSessionFunc = func() (string, error) {
		if len(f.all) == 0 {
			return "", nil
		}
		return "b1", nil
	}
	m.LoadConfigFunc = func() (config.Config, error) { return config.Default(), nil }
	m.ListWorkFunc = func(bool) ([]store.Work, error) { return []store.Work{f.wk}, nil }
	m.GetWorkFunc = func(string) (store.Work, error) { return f.wk, nil }
	m.GetSessionFunc = func(id string) (store.Session, error) {
		if r, ok := recs[id]; ok {
			return r, nil
		}
		return store.Session{}, sql.ErrNoRows
	}
	m.ListSessionsFunc = func(bool) ([]store.Session, error) {
		return []store.Session{recs["m1"], recs["b1"], recs["r1"], recs["rw"], recs["x1"]}, nil
	}
	m.SessionsOfWorkFunc = func(string) ([]store.Session, error) {
		return []store.Session{recs["rw"], recs["r1"], recs["b1"], recs["m1"]}, nil
	}
	m.PieceSessionMapFunc = func(string) (map[string][]string, error) {
		return map[string][]string{"p1": {"gone", "b1"}}, nil
	}
	m.ReviewSessionMapFunc = func(string) (map[string][]string, error) {
		return map[string][]string{"p1": {"r1"}, "": {"rw"}}, nil
	}
	graph, err := json.Marshal(factory.Graph{Pieces: []factory.Piece{{ID: "p1", Title: "p1", Kind: factory.KindBackend}}})
	if err != nil {
		t.Fatal(err)
	}
	m.LatestGraphFunc = func(string, int) (store.WorkGraph, bool, error) {
		return store.WorkGraph{WorkID: "w", Version: 1, GraphJSON: string(graph)}, true, nil
	}
	m.PiecesFunc = func(string, int) ([]store.WorkPiece, error) {
		return []store.WorkPiece{{ID: "p1", Kind: "backend", Status: store.PieceStatusMerged}}, nil
	}
	return f
}

// server is a daemon on the fixture's mock, with no live sessions.
func (f *usageFixture) server() *Server {
	return &Server{store: f.m, sess: sessions.New(f.m, events.New(), "guild"), quit: make(chan struct{})}
}

// spent is the usage grouped by session as the whole table read gave it.
func (f *usageFixture) spent() usageBySession { return groupUsage(f.all) }

// workCostBefore is the commission's cost as it was summed from every usage row.
func (f *usageFixture) workCostBefore() WorkCost {
	var rows []sessions.Row
	for _, id := range []string{"rw", "r1", "b1", "m1"} {
		rows = append(rows, sessions.Row{Session: store.Session{ID: id}})
	}
	return workCostFrom(f.spent(), rows)
}

// get answers a GET from a handler, decoding the reply into out.
func get(t *testing.T, h http.HandlerFunc, target string, out any) {
	t.Helper()
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodGet, target, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s: %d %s", target, rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
		t.Fatal(err)
	}
}

// The commission page costs the commission and each piece as summing every usage row did, and
// reads only its sessions' usage.
func TestWorkDetailCostsWhatTheWholeTableGave(t *testing.T) {
	f := newUsageFixture(t)
	d := f.server().workDetail(f.wk)
	if want := f.workCostBefore(); d.Cost.CostMicros == nil || *d.Cost.CostMicros != *want.CostMicros || d.Cost.Cost != want.Cost {
		t.Errorf("commission cost %+v, want %+v", d.Cost, want)
	}
	if *d.Cost.CostMicros != 1_000+20_000+50_000+600+7_000+80+10 {
		t.Errorf("the fixture's commission cost is %d", *d.Cost.CostMicros)
	}
	whole := pieceCostsFrom(map[string][]string{"p1": {"gone", "b1", "r1"}}, f.spent())
	if d.Graph == nil || len(d.Graph.Pieces) != 1 || d.Graph.Pieces[0].CostMicros != whole["p1"] || whole["p1"] != 4_000+20_000+600+10+7_000 {
		t.Errorf("piece costs %+v, want %v", d.Graph, whole)
	}
	for _, call := range f.m.Calls("UsageOfSessions") {
		ids := call[0].([]string)
		if slices.Contains(ids, "x1") || slices.Contains(ids, "other") {
			t.Errorf("the commission page read the usage of sessions not its own: %v", ids)
		}
	}
}

// The commission list costs each commission as summing every usage row did, in one usage read.
func TestListWorkCostsWhatTheWholeTableGave(t *testing.T) {
	f := newUsageFixture(t)
	var list WorkList
	get(t, f.server().listWork, "/v1/work?all=1", &list)
	want := f.workCostBefore()
	if len(list.Work) != 1 || list.Work[0].CostMicros != *want.CostMicros || list.Work[0].CostUSD != float64(*want.CostMicros)/1e6 {
		t.Errorf("listed %+v, want cost %d", list.Work, *want.CostMicros)
	}
	if n := len(f.m.Calls("UsageOfSessions")); n != 1 {
		t.Errorf("%d usage reads for the list, want 1", n)
	}
}

// The session list's costs and tokens are what every usage row gave each session.
func TestSessionListStatsCostWhatTheWholeTableGave(t *testing.T) {
	f := newUsageFixture(t)
	var got SessionListStats
	get(t, f.server().sessionListStats, "/v1/sessions/stats", &got)
	if len(got.Sessions) != 5 {
		t.Fatalf("stats of %d sessions: %+v", len(got.Sessions), got)
	}
	for id, st := range got.Sessions {
		c := usage.Session(id, f.all)
		if !reflect.DeepEqual(st.CostMicros, c.CostMicros) || st.Tokens != c.Tokens.Total || st.Tokens == 0 {
			t.Errorf("session %s: %+v, from every row cost %v tokens %d", id, st, c.CostMicros, c.Tokens.Total)
		}
	}
}

// The month's budget is what summing every usage row gave, though it reads only this month's
// (and the last week's).
func TestBudgetIsWhatTheWholeTableGave(t *testing.T) {
	f := newUsageFixture(t)
	var got usage.MonthReport
	get(t, f.server().budget, "/v1/budget", &got)
	before := usage.Summarize(f.all, config.Default(), time.Now())
	var want usage.MonthReport
	raw, err := json.Marshal(before)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("budget %+v\nwant %+v", got, want)
	}
	calls := f.m.Calls("ListUsage")
	if len(calls) != 1 || calls[0][0] != "" || calls[0][1].(time.Time).IsZero() {
		t.Errorf("usage reads %v, want one from a time", calls)
	}
}

// A session's cost, named or the latest, is what every usage row gave it.
func TestCostIsWhatTheWholeTableGave(t *testing.T) {
	f := newUsageFixture(t)
	s := f.server()
	for target, id := range map[string]string{
		"/v1/usage/cost?session=b1": "b1",
		"/v1/usage/cost":            "b1",
		"/v1/usage/cost?session=zz": "zz",
	} {
		var got usage.SessionCost
		get(t, s.cost, target, &got)
		var want usage.SessionCost
		raw, err := json.Marshal(usage.Session(id, f.all))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &want); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v\nwant %+v", target, got, want)
		}
	}
}

// With no usage at all, the latest session's cost is the empty one.
func TestCostWithoutUsageIsEmpty(t *testing.T) {
	f := newUsageFixture(t)
	f.all = nil
	var got usage.SessionCost
	get(t, f.server().cost, "/v1/usage/cost", &got)
	if got.SessionID != "" || got.Events != 0 {
		t.Errorf("%+v", got)
	}
}

// publishedCost is what a published commission record says it and its pieces cost.
type publishedCost struct {
	SpendUSD float64 `json:"spend_usd"`
	Pieces   []struct {
		ID      string  `json:"id"`
		CostUSD float64 `json:"cost_usd"`
	} `json:"pieces"`
}

// A cloud pass reads the usage of every published commission in one query, then the published
// sessions' in another, and publishes each commission at its own cost, as summing every usage row
// gave it.
func TestCloudSnapshotsReadTheCommissionsUsageOnce(t *testing.T) {
	f := newUsageFixture(t)
	w2 := f.wk
	w2.ID = "w2"
	f.m.ListWorkFunc = func(bool) ([]store.Work, error) { return []store.Work{f.wk, w2}, nil }
	sessionsOf, piecesOf := f.m.SessionsOfWorkFunc, f.m.PieceSessionMapFunc
	f.m.SessionsOfWorkFunc = func(id string) ([]store.Session, error) {
		if id == w2.ID {
			return []store.Session{{ID: "x1", WorkID: w2.ID, Status: "idle"}}, nil
		}
		return sessionsOf(id)
	}
	f.m.PieceSessionMapFunc = func(id string) (map[string][]string, error) {
		if id == w2.ID {
			return map[string][]string{}, nil
		}
		return piecesOf(id)
	}
	l := cloudLocal{s: f.server(), conversation: func(string) chat.Snapshot { return chat.Snapshot{} }}
	snaps, err := l.Snapshots(cloudsync.Repo{Name: "app", Slug: "acme/app"})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]publishedCost{}
	for _, s := range snaps {
		if s.Kind != wire.KindWork {
			continue
		}
		raw, err := json.Marshal(s.Body)
		if err != nil {
			t.Fatal(err)
		}
		var c publishedCost
		if err := json.Unmarshal(raw, &c); err != nil {
			t.Fatal(err)
		}
		got[s.ID] = c
	}
	calls := f.m.Calls("UsageOfSessions")
	if len(got) != 2 || len(calls) != 2 {
		t.Fatalf("%d commissions published with %d usage reads, want 2 with 2 (commissions, then sessions)", len(got), len(calls))
	}
	w2Cost := workCostFrom(f.spent(), []sessions.Row{{Session: store.Session{ID: "x1"}}})
	p1 := pieceCostsFrom(map[string][]string{"p1": {"gone", "b1", "r1"}}, f.spent())["p1"]
	want := map[string]publishedCost{f.wk.ID: {SpendUSD: float64(*f.workCostBefore().CostMicros) / 1e6}, w2.ID: {SpendUSD: float64(*w2Cost.CostMicros) / 1e6}}
	if want[f.wk.ID].SpendUSD == want[w2.ID].SpendUSD {
		t.Fatalf("the two commissions cost the same, %v: the test cannot tell them apart", want)
	}
	for id, w := range want {
		if got[id].SpendUSD != w.SpendUSD {
			t.Errorf("commission %s published at $%v, want $%v", id, got[id].SpendUSD, w.SpendUSD)
		}
	}
	for id, pieceCost := range map[string]float64{f.wk.ID: float64(p1) / 1e6, w2.ID: 0} {
		if pcs := got[id].Pieces; len(pcs) != 1 || pcs[0].CostUSD != pieceCost {
			t.Errorf("commission %s published pieces %+v, want p1 at $%v", id, pcs, pieceCost)
		}
	}
	if ids := calls[0][0].([]string); !slices.Contains(ids, "m1") || !slices.Contains(ids, "gone") || !slices.Contains(ids, "r1") {
		t.Errorf("the commissions' usage read %v leaves out their sessions or their pieces'", ids)
	}
}

// A cloud pass whose commissions' usage cannot be read fails, so no commission is published
// without its cost.
func TestCloudSnapshotsFailWhenUsageCannotBeRead(t *testing.T) {
	f := newUsageFixture(t)
	f.m.UsageOfSessionsFunc = func([]string) ([]store.Usage, error) { return nil, errors.New("disk gone") }
	l := cloudLocal{s: f.server(), conversation: func(string) chat.Snapshot { return chat.Snapshot{} }}
	if snaps, err := l.Snapshots(cloudsync.Repo{Name: "app", Slug: "acme/app"}); err == nil || !strings.Contains(err.Error(), "disk gone") {
		t.Fatalf("snapshots %v, err %v; want the read error", snaps, err)
	}
	if n := len(f.m.Calls("UsageOfSessions")); n != 1 {
		t.Errorf("%d usage reads, want the pass to stop at the first", n)
	}
}
