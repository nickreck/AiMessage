//go:build integration

package store

import (
	"database/sql"
	"reflect"
	"testing"
	"time"
)

// A work item's extra projects round trip through SaveWork, GetWork, ListWork and UpdateWork, their
// rubrics included, and saving none clears them.
func TestWorkExtraReposRoundTrip(t *testing.T) {
	s := openTest(t)
	extras := []WorkRepo{{Repo: "guild-mobile", Base: "main", RubricsJSON: `{"m":1}`, RubricsHash: "hm"}, {Repo: "guild-cloud", Base: "master"}}
	if err := s.SaveWork(Work{ID: "multi", Title: "t", Repo: "guild", Base: "master", Phase: "planning", ExtraRepos: extras}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveWork(Work{ID: "single", Title: "t", Repo: "guild", Phase: "planning"}); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetWork("multi")
	if err != nil || !reflect.DeepEqual(got.ExtraRepos, extras) {
		t.Fatalf("GetWork: %+v %v; want extras %+v", got.ExtraRepos, err, extras)
	}
	list, err := s.ListWork(true)
	if err != nil || len(list) != 2 {
		t.Fatalf("ListWork: %+v %v", list, err)
	}
	for _, w := range list {
		if w.ID == "single" && w.ExtraRepos != nil {
			t.Errorf("a single-project item lists extras: %+v", w.ExtraRepos)
		}
		if w.ID == "multi" && !reflect.DeepEqual(w.ExtraRepos, extras) {
			t.Errorf("listed extras %+v, want %+v", w.ExtraRepos, extras)
		}
	}
	if _, err := s.UpdateWork("multi", func(w *Work) error { w.ExtraRepos = extras[:1]; return nil }); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetWork("multi"); !reflect.DeepEqual(got.ExtraRepos, extras[:1]) {
		t.Fatalf("UpdateWork kept %+v, want %+v", got.ExtraRepos, extras[:1])
	}
	got.ExtraRepos = nil
	if err := s.SaveWork(got); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetWork("multi"); got.ExtraRepos != nil {
		t.Fatalf("clearing the extras did not stick: %+v", got.ExtraRepos)
	}
}

// A session's extra worktrees round trip through GetSession, ListSessions and SessionsOfWork, and
// saving none clears them.
func TestSessionExtraWorktreesRoundTrip(t *testing.T) {
	s := openTest(t)
	at := time.Unix(1000, 0)
	trees := []SessionWorktree{
		{Repo: "guild-mobile", RepoPath: "/src/guild-mobile", Branch: "agent/x-1", BaseBranch: "main", Worktree: "/wt/guild-mobile/agent-x-1"},
		{Repo: "guild-cloud", RepoPath: "/src/guild-cloud", Branch: "agent/x-1", BaseBranch: "master", Worktree: "/wt/guild-cloud/agent-x-1"},
	}
	if err := s.SaveSession(Session{ID: "m", Name: "m", Repo: "guild", Status: "working", StartedAt: at, StateAt: at, WorkID: "w", ExtraWorktrees: trees}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveSession(Session{ID: "one", Name: "one", Repo: "guild", Status: "working", StartedAt: at, StateAt: at}); err != nil {
		t.Fatal(err)
	}
	if got, err := s.GetSession("m"); err != nil || !reflect.DeepEqual(got.ExtraWorktrees, trees) {
		t.Fatalf("GetSession: %+v %v", got.ExtraWorktrees, err)
	}
	if got, err := s.GetSession("one"); err != nil || got.ExtraWorktrees != nil {
		t.Fatalf("a single-project session has extras: %+v %v", got.ExtraWorktrees, err)
	}
	open, err := s.ListSessions(false)
	if err != nil || len(open) != 2 {
		t.Fatalf("ListSessions: %+v %v", open, err)
	}
	of, err := s.SessionsOfWork("w")
	if err != nil || len(of) != 1 || !reflect.DeepEqual(of[0].ExtraWorktrees, trees) {
		t.Fatalf("SessionsOfWork: %+v %v", of, err)
	}
	m, _ := s.GetSession("m")
	m.ExtraWorktrees = nil
	if err := s.SaveSession(m); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetSession("m"); got.ExtraWorktrees != nil {
		t.Fatalf("clearing the extras did not stick: %+v", got.ExtraWorktrees)
	}
}

// A piece's repo is saved with its graph, read back, kept by lifecycle writes and carried to a
// new version that drops the piece; a piece without one stays on the primary project ("").
func TestPieceRepoRoundTrip(t *testing.T) {
	s := openTest(t)
	g := WorkGraph{WorkID: "w", Version: 1, GraphJSON: "{}"}
	if err := s.SaveGraph(g, []WorkPiece{{ID: "mac", Status: PieceStatusReady}, {ID: "phone", Status: PieceStatusReady, Repo: "guild-mobile"}}); err != nil {
		t.Fatal(err)
	}
	ps, err := s.Pieces("w", 1)
	if err != nil || len(ps) != 2 || ps[0].Repo != "" || ps[1].Repo != "guild-mobile" {
		t.Fatalf("Pieces: %+v %v", ps, err)
	}
	if _, _, err := s.ChangePiece("w", 1, "phone", nil, func(p *WorkPiece) bool {
		p.Status, p.SessionID = PieceStatusBuilding, "b"
		return true
	}); err != nil {
		t.Fatal(err)
	}
	if p, ok, err := s.GetPiece("w", 1, "phone"); err != nil || !ok || p.Repo != "guild-mobile" || p.Status != PieceStatusBuilding {
		t.Fatalf("GetPiece after a change: %+v %v %v", p, ok, err)
	}
	if err := s.SaveGraph(WorkGraph{WorkID: "w", Version: 2, GraphJSON: "{}"}, []WorkPiece{{ID: "mac", Status: PieceStatusPlanned}}); err != nil {
		t.Fatal(err)
	}
	carried, err := s.CarryPieces("w", 2)
	if err != nil || len(carried) != 1 || carried[0].Repo != "guild-mobile" {
		t.Fatalf("CarryPieces: %+v %v", carried, err)
	}
	if p, ok, err := s.GetPiece("w", 2, "phone"); err != nil || !ok || p.Repo != "guild-mobile" {
		t.Fatalf("carried piece: %+v %v %v", p, ok, err)
	}
}

// Two pull requests with the same number in different repositories are both kept for one
// session, each with its own comments, and saving one leaves the other alone.
func TestSavePRKeepsTheSameNumberInTwoRepos(t *testing.T) {
	s := openTest(t)
	at := time.Unix(1_800_000_000, 0)
	mac := SessionPR{Number: 5, URL: "https://github.com/o/Guild/pull/5", Title: "mac", State: "OPEN"}
	phone := SessionPR{Number: 5, URL: "https://github.com/o/guild-mobile/pull/5", Title: "phone", State: "OPEN"}
	if err := s.SavePR("s", mac, []PRComment{{ID: "c1", Body: "on mac", At: at}}); err != nil {
		t.Fatal(err)
	}
	if err := s.SavePR("s", phone, []PRComment{{ID: "c1", Body: "on phone", At: at}}); err != nil {
		t.Fatal(err)
	}
	phone.State = "MERGED"
	if err := s.SavePR("s", phone, nil); err != nil {
		t.Fatal(err)
	}
	prs, err := s.ListPRs("s")
	if err != nil || len(prs) != 2 {
		t.Fatalf("ListPRs: %+v %v", prs, err)
	}
	byRepo := map[string]SessionPR{}
	for _, pr := range prs {
		byRepo[pr.Repo] = pr
	}
	if got := byRepo["o/guild"]; got.Title != "mac" || got.State != "OPEN" || len(got.Comments) != 1 || got.Comments[0].Body != "on mac" {
		t.Errorf("o/guild: %+v", got)
	}
	if got := byRepo["o/guild-mobile"]; got.Title != "phone" || got.State != "MERGED" || len(got.Comments) != 1 || got.Comments[0].Body != "on phone" {
		t.Errorf("o/guild-mobile: %+v", got)
	}
	of, err := s.PRsOfSessions([]string{"s"})
	if err != nil || len(of["s"]) != 2 {
		t.Fatalf("PRsOfSessions: %+v %v", of, err)
	}
}

// A Repo the caller sets is kept, not replaced by the URL's.
func TestSavePRKeepsAGivenRepo(t *testing.T) {
	s := openTest(t)
	if err := s.SavePR("s", SessionPR{Repo: "o/given", Number: 1, URL: "https://github.com/o/other/pull/1"}, nil); err != nil {
		t.Fatal(err)
	}
	if prs, err := s.ListPRs("s"); err != nil || len(prs) != 1 || prs[0].Repo != "o/given" {
		t.Fatalf("%+v %v", prs, err)
	}
}

// A database from before pull requests were keyed by repository opens: each old pull request gets
// the repository of its URL, as PRRepo reads it, and keeps its comments; one whose URL has none
// keeps ” and still loads by number. A later save of the same pull request updates its row
// instead of adding a second one.
func TestSessionPRsMigrateToRepoKey(t *testing.T) {
	path := seedDB(t, migrations[:migrationIndex(t, "CREATE TABLE session_prs_by_repo")])
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	urls := map[int]string{
		1: "https://github.com/NickReck/Guild/pull/1",
		2: "https://github.com/o/guild-mobile/pull/2/files",
		3: "github.com/o/r/pull/3",
		4: "https://github.com/o/r/issues/4",
		5: "https://github.com/pull/5",
		6: "u6",
		7: "",
	}
	for n, url := range urls {
		if _, err := db.Exec(`INSERT INTO session_prs(session_id, number, url, title, state) VALUES ('old', ?, ?, 'old', 'OPEN')`, n, url); err != nil {
			t.Fatal(err)
		}
	}
	for _, n := range []int{1, 7} {
		if _, err := db.Exec(`INSERT INTO pr_comments(session_id, pr_number, id, body, at) VALUES ('old', ?, 'c', 'kept', 1)`, n); err != nil {
			t.Fatal(err)
		}
	}
	_ = db.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	prs, err := s.ListPRs("old")
	if err != nil || len(prs) != len(urls) {
		t.Fatalf("ListPRs: %+v %v", prs, err)
	}
	byNumber := map[int]SessionPR{}
	for _, pr := range prs {
		byNumber[pr.Number] = pr
		if want := PRRepo(urls[pr.Number]); pr.Repo != want {
			t.Errorf("#%d (%q) migrated to repo %q, PRRepo reads %q", pr.Number, urls[pr.Number], pr.Repo, want)
		}
	}
	if byNumber[1].Repo != "nickreck/guild" || byNumber[7].Repo != "" {
		t.Fatalf("migrated repos: #1 %q, #7 %q", byNumber[1].Repo, byNumber[7].Repo)
	}
	for _, n := range []int{1, 7} {
		if c := byNumber[n].Comments; len(c) != 1 || c[0].Body != "kept" {
			t.Errorf("#%d lost its comments: %+v", n, c)
		}
	}
	for _, n := range []int{1, 7} {
		if err := s.SavePR("old", SessionPR{Number: n, URL: urls[n], Title: "new", State: "MERGED"}, nil); err != nil {
			t.Fatal(err)
		}
	}
	prs, err = s.ListPRs("old")
	if err != nil || len(prs) != len(urls) {
		t.Fatalf("saving again added rows: %+v %v", prs, err)
	}
	for _, pr := range prs {
		if (pr.Number == 1 || pr.Number == 7) && (pr.Title != "new" || pr.State != "MERGED" || len(pr.Comments) != 1) {
			t.Errorf("#%d was not updated in place: %+v", pr.Number, pr)
		}
	}
}

// A database from before extra projects opens with every work item, session and piece in one
// project: no extras and an empty piece repo.
func TestExtraProjectColumnsMigrate(t *testing.T) {
	path := seedDB(t, migrations[:migrationIndex(t, "ADD COLUMN extra_repos")])
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO work(id, title, repo, phase, created_at, updated_at) VALUES ('w', 't', 'guild', 'planning', 1, 1)`,
		`INSERT INTO sessions(id, name, repo, status, started_at, state_at) VALUES ('s', 's', 'guild', 'idle', 1, 1)`,
		`INSERT INTO work_pieces(work_id, id, version) VALUES ('w', 'p', 1)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	_ = db.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	w, err := s.GetWork("w")
	if err != nil || w.ExtraRepos != nil || !reflect.DeepEqual(w.Repos(), []WorkRepo{{Repo: "guild"}}) {
		t.Fatalf("work: %+v %v", w, err)
	}
	if sess, err := s.GetSession("s"); err != nil || sess.ExtraWorktrees != nil || sess.Repo != "guild" {
		t.Fatalf("session: %+v %v", sess, err)
	}
	if p, ok, err := s.GetPiece("w", 1, "p"); err != nil || !ok || p.Repo != "" {
		t.Fatalf("piece: %+v %v %v", p, ok, err)
	}
}

// A damaged extra_worktrees column is an error from GetSession and ListSessions, not a session
// silently read as being in one project.
func TestSessionDamagedExtraWorktreesIsAnError(t *testing.T) {
	s := openTest(t)
	at := time.Unix(1000, 0)
	if err := s.SaveSession(Session{ID: "s", Name: "s", Repo: "guild", Status: "working", StartedAt: at, StateAt: at}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`UPDATE sessions SET extra_worktrees = 'not json' WHERE id = 's'`); err != nil {
		t.Fatal(err)
	}
	if got, err := s.GetSession("s"); err == nil {
		t.Fatalf("GetSession read a damaged column without an error: %+v", got)
	}
	if got, err := s.ListSessions(false); err == nil {
		t.Fatalf("ListSessions read a damaged column without an error: %+v", got)
	}
}
