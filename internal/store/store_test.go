//go:build integration

package store

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/config"
)

func TestConfigRoundTrip(t *testing.T) {
	s := openTest(t)
	c := config.Default()
	c.Model = "opus"
	c.Tools = []string{"claude"}
	if err := s.SaveConfig(c); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if got.Model != "opus" || len(got.Tools) != 1 {
		t.Fatalf("%+v", got)
	}
}

func TestSessionAndUsage(t *testing.T) {
	s := openTest(t)
	now := time.Now().Truncate(time.Second)
	code := 0
	sess := Session{ID: "abc", Name: "impl", Status: "working", StartedAt: now, StateAt: now, ExitCode: &code}
	if err := s.SaveSession(sess); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetSession("abc")
	if err != nil || got.Name != "impl" || got.ExitCode == nil || *got.ExitCode != 0 {
		t.Fatalf("%+v %v", got, err)
	}
	in := int64(10)
	if err := s.AddUsage(Usage{SessionID: "abc", Tool: "claude", Model: "opus", InputTokens: &in, Classification: "unavailable", DedupeKey: "k", Source: "jsonl"}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddUsage(Usage{SessionID: "abc", Classification: "unavailable", DedupeKey: "k"}); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListUsage("abc", time.Time{})
	if err != nil || len(list) != 1 || list[0].InputTokens == nil || *list[0].InputTokens != 10 {
		t.Fatalf("%+v %v", list, err)
	}
	if list[0].CostMicros != nil {
		t.Fatal("missing cost must stay null")
	}
}

func openTest(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestLoadConfigMergesNewBuiltinSchemes(t *testing.T) {
	s := openTest(t)
	c := config.Default()
	b := config.BuiltinSchemes()
	c.Schemes = []config.Scheme{b[0], b[1], {Name: "custom", Background: "#101010", Foreground: "#FFFFFF"}}
	if err := s.SaveConfig(c); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Schemes) != len(b)+1 || got.Schemes[len(b)].Name != "custom" {
		t.Fatalf("%+v", got.Schemes)
	}
	for i, want := range b {
		if got.Schemes[i].Name != want.Name || !got.Schemes[i].Builtin {
			t.Fatalf("slot %d: %+v", i, got.Schemes[i])
		}
	}
}

func TestTodoOrderAndFields(t *testing.T) {
	s := openTest(t)
	now := time.Now().Truncate(time.Second)
	save := func(td Todo) {
		t.Helper()
		if err := s.SaveTodo(td); err != nil {
			t.Fatal(err)
		}
	}
	save(Todo{ID: "old", Title: "old", CreatedAt: now.Add(-3 * time.Hour)})
	save(Todo{ID: "urgent", Title: "urgent", Priority: 3, Prompt: "fix it", SessionID: "s1", CreatedAt: now})
	save(Todo{ID: "fin1", Title: "fin1", Done: true, DoneAt: now.Add(-2 * time.Hour), CreatedAt: now.Add(-5 * time.Hour)})
	save(Todo{ID: "fin2", Title: "fin2", Done: true, DoneAt: now.Add(-time.Hour), CreatedAt: now.Add(-6 * time.Hour)})
	save(Todo{ID: "mid", Title: "mid", Priority: 1, CreatedAt: now.Add(-time.Hour)})
	got, err := s.ListTodos("")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, td := range got {
		ids = append(ids, td.ID)
	}
	want := []string{"urgent", "mid", "old", "fin2", "fin1"}
	for i := range want {
		if ids[i] != want[i] {
			t.Fatalf("order %v, want %v", ids, want)
		}
	}
	if got[0].Prompt != "fix it" || got[0].SessionID != "s1" || got[0].Priority != 3 {
		t.Fatalf("fields lost: %+v", got[0])
	}
	if got[3].DoneAt.IsZero() || !got[2].DoneAt.IsZero() {
		t.Fatalf("done_at wrong: %+v %+v", got[3], got[2])
	}
}

func TestSessionPinnedAndPromptTime(t *testing.T) {
	s := openTest(t)
	at := time.Now().Add(-time.Hour).Truncate(time.Second)
	prompted := at.Add(30 * time.Minute)
	if err := s.SaveSession(Session{ID: "a", StartedAt: at, Pinned: true, LastPromptAt: prompted}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveSession(Session{ID: "b", StartedAt: at}); err != nil {
		t.Fatal(err)
	}
	a, _ := s.GetSession("a")
	b, _ := s.GetSession("b")
	if !a.Pinned || !a.LastPromptAt.Equal(prompted) {
		t.Fatalf("%+v", a)
	}
	if b.Pinned || !b.LastPromptAt.Equal(at) {
		t.Fatalf("an unprompted session falls back to its start: %+v", b)
	}
}

func TestTodoTags(t *testing.T) {
	s := openTest(t)
	now := time.Now()
	for i, tags := range [][]string{{"Bug", " ui "}, {"bug", "BUG", "api"}, nil} {
		if err := s.SaveTodo(Todo{ID: string(rune('a' + i)), Title: "t", Tags: tags, CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := s.ListTodos("")
	if len(got[0].Tags) != 2 || got[0].Tags[1] != "ui" || len(got[1].Tags) != 2 || got[2].Tags != nil {
		t.Fatalf("%+v", got)
	}
	counts, err := s.TodoTags()
	if err != nil {
		t.Fatal(err)
	}
	if len(counts) != 3 || counts[0].Name != "Bug" || counts[0].Count != 2 || counts[1].Name != "api" {
		t.Fatalf("%+v", counts)
	}
}

func TestPutUsageReplacesAndKeepsCacheKinds(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "guild.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	n := func(v int64) *int64 { return &v }
	u := Usage{SessionID: "s", Tool: "claude", Model: "m", OutputTokens: n(5), Cache5mTokens: n(7), Cache1hTokens: n(9), CacheReadTokens: n(3),
		Scope: "message", Method: "claude-transcript-v1", Classification: "unavailable", DedupeKey: "k", At: time.Unix(1000, 0)}
	if err := s.PutUsage(u); err != nil {
		t.Fatal(err)
	}
	u.OutputTokens = n(50)
	if err := s.PutUsage(u); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListUsage("s", time.Time{})
	if err != nil || len(got) != 1 {
		t.Fatalf("%v %v", got, err)
	}
	g := got[0]
	if *g.OutputTokens != 50 || *g.Cache5mTokens != 7 || *g.Cache1hTokens != 9 || *g.CacheReadTokens != 3 || g.Scope != "message" || g.Method != "claude-transcript-v1" {
		t.Errorf("%+v", g)
	}
	if err := s.DeleteUsageSource("s", ""); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ListUsage("s", time.Time{}); len(got) != 0 {
		t.Errorf("not deleted: %v", got)
	}
}

func TestDeleteUsageSourceSince(t *testing.T) {
	st := openTest(t)
	now := time.Now()
	one := int64(1)
	put := func(key, source string, at time.Time) {
		t.Helper()
		if err := st.PutUsage(Usage{SessionID: "s", Tool: "claude", InputTokens: &one, Classification: "estimated", Source: source, DedupeKey: key, At: at}); err != nil {
			t.Fatal(err)
		}
	}
	put("old-new", "claude-jsonl", now)
	put("old-old", "claude-jsonl", now.Add(-72*time.Hour))
	put("cap-new", "capture", now)
	n, err := st.DeleteUsageSourceSince("claude-jsonl", now.Add(-time.Hour))
	if err != nil || n != 1 {
		t.Fatalf("deleted %d, err %v; want 1", n, err)
	}
	rows, _ := st.ListUsage("", now.Add(-96*time.Hour))
	if len(rows) != 2 {
		t.Fatalf("want the older legacy row and the capture row kept, got %d", len(rows))
	}
}

// A config saved before version 2 holds the old 1 to 5 autonomy; loading converts it once.
func TestLoadConfigConvertsTheOldAutonomyScale(t *testing.T) {
	s := openTest(t)
	if _, err := s.DB.Exec(`INSERT INTO settings(key, value) VALUES('config', ?)`, `{"version":1,"work_autonomy":4}`); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadConfig()
	if err != nil || got.WorkAutonomy != 7 || got.Version != config.ConfigVersion {
		t.Fatalf("%+v %v", got, err)
	}
	if err := s.SaveConfig(got); err != nil {
		t.Fatal(err)
	}
	again, err := s.LoadConfig()
	if err != nil || again.WorkAutonomy != 7 {
		t.Fatalf("a saved, converted config is not converted again: %+v %v", again, err)
	}
}

func TestSessionsOfWork(t *testing.T) {
	s := openTest(t)
	base := time.Now().Truncate(time.Second)
	for i, sess := range []Session{
		{ID: "old-open", WorkID: "w1"}, {ID: "new-open", WorkID: "w1"}, {ID: "old-closed", WorkID: "w1", Closed: true},
		{ID: "new-closed", WorkID: "w1", Closed: true}, {ID: "other", WorkID: "w2"}, {ID: "errand"},
	} {
		sess.StartedAt = base.Add(time.Duration(i%2) * time.Minute)
		sess.StateAt = sess.StartedAt
		if err := s.SaveSession(sess); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.SessionsOfWork("w1")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, sess := range got {
		ids = append(ids, sess.ID)
	}
	if want := []string{"new-open", "old-open", "new-closed", "old-closed"}; !slices.Equal(ids, want) {
		t.Errorf("sessions of w1: %v, want %v", ids, want)
	}
	if none, err := s.SessionsOfWork("nope"); err != nil || none == nil || len(none) != 0 {
		t.Errorf("sessions of a work item with none: %v %v", none, err)
	}
}

// SessionsOfWork's query reads the sessions_work_id index, in its order, and sorts nothing.
func TestSessionsOfWorkUsesItsIndex(t *testing.T) {
	s := openTest(t)
	rows, err := s.DB.Query(`EXPLAIN QUERY PLAN SELECT `+sessionCols+` FROM sessions WHERE work_id = ? ORDER BY closed, started_at DESC`, "w1")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(plan) != 1 || !strings.Contains(plan[0], "USING INDEX sessions_work_id (work_id=?)") {
		t.Errorf("the plan %q does not search sessions_work_id alone", plan)
	}
}
