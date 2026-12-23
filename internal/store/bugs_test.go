//go:build integration

package store

import (
	"database/sql"
	"errors"
	"fmt"
	"testing"
	"time"
)

// tableExists reports whether the database has a table of that name.
func tableExists(t *testing.T, s *Store, name string) bool {
	t.Helper()
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, name).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n == 1
}

func TestBugTablesOnAFreshDatabase(t *testing.T) {
	s := openTest(t)
	for _, name := range []string{"bugs", "bug_events"} {
		if !tableExists(t, s, name) {
			t.Fatalf("a fresh database has no %s table", name)
		}
	}
}

// A database from before bugs opens, gains both tables, keeps its rows, and opening it again is a no-op.
func TestBugTablesMigrateAnExistingDatabase(t *testing.T) {
	path := seedDB(t, migrations[:migrationIndex(t, "CREATE TABLE bugs")])
	for i := range 2 {
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		if !tableExists(t, s, "bugs") || !tableExists(t, s, "bug_events") {
			t.Fatal("the migration did not create the bug tables")
		}
		if todos, err := s.ListTodos("o/r"); err != nil || len(todos) != 1 {
			t.Fatalf("the old to-do = %+v, %v", todos, err)
		}
		if _, err := s.FileBug(Bug{ID: fmt.Sprint("b", i), WorkID: "w", Repo: "o/r", Title: "t"}); err != nil {
			t.Fatal(err)
		}
		_ = s.Close()
	}
}

func fileBug(t *testing.T, s *Store, b Bug) Bug {
	t.Helper()
	got, err := s.FileBug(b)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func bugEvents(t *testing.T, s *Store, id string) []BugEvent {
	t.Helper()
	es, err := s.BugEvents(id)
	if err != nil {
		t.Fatal(err)
	}
	return es
}

func TestBugRoundTripsEveryField(t *testing.T) {
	s := openTest(t)
	found := time.UnixMilli(1_700_000_000_000)
	merged, fixing, fixed := found.Add(-time.Hour), found.Add(time.Hour), found.Add(2*time.Hour)
	lines, cost := 120, int64(4_500_000)
	in := Bug{ID: "b1", WorkID: "w1", Repo: "o/r", Title: "Search crashes", Description: "It crashes on empty input",
		Severity: SeverityHigh, SeveritySource: SetByTriage, SuggestedSeverity: SeverityHigh, Source: BugSourceIssue,
		IssueNumber: 12, IssueURL: "https://github.com/o/r/issues/12", FoundAt: found, FeatureMergedAt: &merged,
		FeaturePRNumber: 7, FeaturePRURL: "https://github.com/o/r/pull/7", FeatureChangedLines: &lines, FeatureCostMicros: &cost,
		TriageKind: BugFixErrand, TriageReason: "one file", TriageModel: "haiku",
		Category: CategoryDeployment, CategorySource: SetByOwner, SuggestedCategory: CategoryUserFacing,
		Impact: ImpactSome, ImpactSource: SetByTriage, SuggestedImpact: ImpactSome,
		Area: "Mac app: settings", AreaSource: SetByOwner, SuggestedArea: "settings"}
	fileBug(t, s, in)
	got, err := s.UpdateBug("b1", func(b *Bug) ([]BugNote, error) {
		b.Status, b.FixKind, b.FixSessionID, b.FixingAt = BugFixing, BugFixErrand, "s1", &fixing
		return []BugNote{{Kind: BugEventFixStarted, Data: map[string]any{"session_id": "s1"}}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateBug("b1", func(b *Bug) ([]BugNote, error) {
		b.Status, b.FixedAt, b.ClosedAt, b.FixPRNumber, b.FixPRURL = BugFixed, &fixed, &fixed, 9, "https://github.com/o/r/pull/9"
		return []BugNote{{Kind: BugEventFixed}}, nil
	}); err != nil {
		t.Fatal(err)
	}
	got, err = s.GetBug("b1")
	if err != nil {
		t.Fatal(err)
	}
	switch {
	case got.Title != in.Title || got.Description != in.Description || got.Severity != SeverityHigh || got.SeveritySource != SetByTriage:
		t.Fatalf("text fields: %+v", got)
	case got.Source != BugSourceIssue || got.IssueNumber != 12 || got.IssueURL != in.IssueURL:
		t.Fatalf("issue: %+v", got)
	case !got.FoundAt.Equal(found) || got.FeatureMergedAt == nil || !got.FeatureMergedAt.Equal(merged):
		t.Fatalf("times: %+v", got)
	case *got.FeatureChangedLines != 120 || *got.FeatureCostMicros != cost || got.FeaturePRNumber != 7:
		t.Fatalf("feature: %+v", got)
	case got.TriageKind != BugFixErrand || got.TriageReason != "one file" || got.TriageModel != "haiku" || got.TriageFailed:
		t.Fatalf("triage: %+v", got)
	case got.Category != CategoryDeployment || got.CategorySource != SetByOwner || got.SuggestedCategory != CategoryUserFacing:
		t.Fatalf("category: %+v", got)
	case got.Impact != ImpactSome || got.ImpactSource != SetByTriage || got.SuggestedImpact != ImpactSome:
		t.Fatalf("impact: %+v", got)
	case got.Area != "Mac app: settings" || got.AreaSource != SetByOwner || got.SuggestedArea != "settings":
		t.Fatalf("area: %+v", got)
	case got.Status != BugFixed || got.FixKind != BugFixErrand || got.FixSessionID != "s1" || got.FixPRNumber != 9:
		t.Fatalf("fix: %+v", got)
	case !got.FixingAt.Equal(fixing) || !got.FixedAt.Equal(fixed) || !got.ClosedAt.Equal(fixed):
		t.Fatalf("fix times: %+v", got)
	}
}

func TestBugUnknownNumbersStayAbsent(t *testing.T) {
	s := openTest(t)
	fileBug(t, s, Bug{ID: "b", WorkID: "w", Repo: "o/r", Title: "t"})
	got, err := s.GetBug("b")
	if err != nil {
		t.Fatal(err)
	}
	if got.FeatureMergedAt != nil || got.FeatureChangedLines != nil || got.FeatureCostMicros != nil || got.FixingAt != nil || got.ClosedAt != nil {
		t.Fatalf("unknown values came back set: %+v", got)
	}
	if got.Status != BugOpen || got.Source != BugSourceOwner {
		t.Fatalf("defaults: %+v", got)
	}
}

func TestFileBugNeedsAnIDAndARepo(t *testing.T) {
	s := openTest(t)
	for _, b := range []Bug{{WorkID: "w", Repo: "r"}, {ID: "b", WorkID: "w"}, {ID: "b"}, {Repo: "r"},
		{ID: "b", Repo: "r", WorkID: "w", SessionID: "s"}} {
		if _, err := s.FileBug(b); err == nil {
			t.Fatalf("filed %+v", b)
		}
	}
	if list, err := s.ListBugs(BugQuery{}); err != nil || len(list) != 0 {
		t.Fatalf("a refused bug was written: %+v, %v", list, err)
	}
}

// A bug filed on its own has no commission and no errand; the link fields round trip.
func TestABugWithoutACommission(t *testing.T) {
	s := openTest(t)
	got := fileBug(t, s, Bug{ID: "b", Repo: "o/r", Title: "t", LinkState: LinkStatePending})
	if got.WorkID != "" || got.SessionID != "" || got.LinkState != LinkStatePending || got.Status != BugOpen {
		t.Fatalf("bug = %+v", got)
	}
	got, err := s.UpdateBug("b", func(b *Bug) ([]BugNote, error) {
		b.SessionID, b.LinkState, b.LinkReason, b.LinkModel = "s1", LinkStateLinked, "The errand changed export", "haiku"
		return []BugNote{{Kind: BugEventLinked, Data: map[string]any{"session_id": "s1"}}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := s.GetBug("b"); again.SessionID != "s1" || again.LinkState != LinkStateLinked || again.LinkReason != "The errand changed export" || again.LinkModel != "haiku" || again != got {
		t.Fatalf("after linking = %+v", again)
	}
	if evs := bugEvents(t, s, "b"); len(evs) != 2 || evs[1].Kind != BugEventLinked || evs[1].ToStatus != BugOpen {
		t.Fatalf("events = %+v", evs)
	}
	fileBug(t, s, Bug{ID: "e", Repo: "o/r", SessionID: "s2"})
	if got, _ := s.GetBug("e"); got.SessionID != "s2" || got.LinkState != "" {
		t.Fatalf("a bug filed in an errand = %+v", got)
	}
}

// A database from before the link columns opens, its bugs read back with them empty, and new values
// round trip.
func TestBugLinkColumnsMigrate(t *testing.T) {
	path := seedDB(t, migrations[:migrationIndex(t, "ADD COLUMN link_state")])
	raw, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO bugs(id, work_id, repo, found_at, created_at, updated_at) VALUES ('old', 'w', 'o/r', 1, 1, 1)`); err != nil {
		t.Fatal(err)
	}
	_ = raw.Close()
	for i := range 2 {
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		if old, err := s.GetBug("old"); err != nil || old.WorkID != "w" || old.SessionID != "" || old.LinkState != "" || old.LinkReason != "" || old.LinkModel != "" {
			t.Fatalf("open %d: the old bug = %+v, %v", i, old, err)
		}
		if i == 0 {
			fileBug(t, s, Bug{ID: "linked", Repo: "o/r", SessionID: "s1", LinkState: LinkStateLinked, LinkReason: "r", LinkModel: "haiku"})
		}
		got, err := s.GetBug("linked")
		if err != nil || got.SessionID != "s1" || got.LinkState != LinkStateLinked || got.LinkReason != "r" || got.LinkModel != "haiku" {
			t.Fatalf("open %d: %+v, %v", i, got, err)
		}
		_ = s.Close()
	}
}

// A database from before the category, impact and area columns opens, its bugs read back with them
// empty, and new values round trip.
func TestBugCategoryColumnsMigrate(t *testing.T) {
	path := seedDB(t, migrations[:migrationIndex(t, "ADD COLUMN category")])
	raw, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO bugs(id, work_id, repo, title, severity, found_at, created_at, updated_at) VALUES ('old', 'w', 'o/r', 'Old bug', 'high', 1, 1, 1)`); err != nil {
		t.Fatal(err)
	}
	_ = raw.Close()
	for i := range 2 {
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		old, err := s.GetBug("old")
		if err != nil || old.Title != "Old bug" || old.Severity != SeverityHigh {
			t.Fatalf("open %d: the old bug = %+v, %v", i, old, err)
		}
		if old.Category != "" || old.CategorySource != "" || old.SuggestedCategory != "" || old.Impact != "" || old.ImpactSource != "" ||
			old.SuggestedImpact != "" || old.Area != "" || old.AreaSource != "" || old.SuggestedArea != "" {
			t.Fatalf("open %d: the old bug came back classified: %+v", i, old)
		}
		if i == 0 {
			fileBug(t, s, Bug{ID: "new", WorkID: "w", Repo: "o/r", Category: CategoryData, CategorySource: SetByTriage, Impact: ImpactOne, Area: "export"})
		}
		if got, err := s.GetBug("new"); err != nil || got.Category != CategoryData || got.CategorySource != SetByTriage || got.Impact != ImpactOne || got.Area != "export" {
			t.Fatalf("open %d: %+v, %v", i, got, err)
		}
		_ = s.Close()
	}
}

// A deployment bug's wait round trips: the merge commit, when it waited and deployed, the last run
// and the failures.
func TestBugDeployFieldsRoundTrip(t *testing.T) {
	s := openTest(t)
	waiting := time.UnixMilli(1_700_000_000_000)
	deployed := waiting.Add(20 * time.Minute)
	fileBug(t, s, Bug{ID: "b1", WorkID: "w1", Repo: "o/r", Category: CategoryDeployment})
	if _, err := s.UpdateBug("b1", func(b *Bug) ([]BugNote, error) {
		b.Status, b.DeploySHA, b.DeployWaitingAt = BugAwaitingDeploy, "abc123", &waiting
		b.DeployedAt, b.DeployRunURL, b.DeployFailures = &deployed, "https://github.com/o/r/actions/runs/5", 2
		return []BugNote{{Kind: BugEventMergedAwaitingDeploy}}, nil
	}); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetBug("b1")
	switch {
	case err != nil:
		t.Fatal(err)
	case got.Status != BugAwaitingDeploy || got.DeploySHA != "abc123" || got.DeployRunURL != "https://github.com/o/r/actions/runs/5" || got.DeployFailures != 2:
		t.Fatalf("deploy fields: %+v", got)
	case got.DeployWaitingAt == nil || !got.DeployWaitingAt.Equal(waiting) || got.DeployedAt == nil || !got.DeployedAt.Equal(deployed):
		t.Fatalf("deploy times: %+v", got)
	}
	if list, err := s.ListBugs(BugQuery{Status: BugAwaitingDeploy}); err != nil || len(list) != 1 {
		t.Fatalf("the bugs awaiting deploy: %+v, %v", list, err)
	}
}

// A database from before the deploy columns opens, its bugs read back with no wait.
func TestBugDeployColumnsMigrate(t *testing.T) {
	path := seedDB(t, migrations[:migrationIndex(t, "ADD COLUMN deploy_sha")])
	raw, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO bugs(id, work_id, repo, title, status, found_at, created_at, updated_at) VALUES ('old', 'w', 'o/r', 'Old bug', 'fixed', 1, 1, 1)`); err != nil {
		t.Fatal(err)
	}
	_ = raw.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	old, err := s.GetBug("old")
	if err != nil || old.Status != BugFixed || old.DeploySHA != "" || old.DeployWaitingAt != nil || old.DeployedAt != nil || old.DeployRunURL != "" || old.DeployFailures != 0 {
		t.Fatalf("the old bug = %+v, %v", old, err)
	}
}

func TestBugClassValidators(t *testing.T) {
	for _, c := range Categories {
		if !ValidCategory(c) {
			t.Fatalf("category %q is refused", c)
		}
	}
	for _, i := range Impacts {
		if !ValidImpact(i) {
			t.Fatalf("impact %q is refused", i)
		}
	}
	for _, bad := range []string{"", "User_facing", "deploy", "one ", "all"} {
		if ValidCategory(bad) || ValidImpact(bad) {
			t.Fatalf("%q is accepted", bad)
		}
	}
}

func TestGetBugMissing(t *testing.T) {
	s := openTest(t)
	if _, err := s.GetBug("nope"); !errors.Is(err, ErrNoBug) {
		t.Fatalf("err = %v", err)
	}
	if _, err := s.UpdateBug("nope", func(*Bug) ([]BugNote, error) { return []BugNote{{Kind: BugEventWontFix}}, nil }); !errors.Is(err, ErrNoBug) {
		t.Fatalf("update err = %v", err)
	}
	if _, err := s.BugByIssue("o/r", 0); !errors.Is(err, ErrNoBug) {
		t.Fatalf("issue 0 err = %v", err)
	}
}

func TestListBugsFilters(t *testing.T) {
	s := openTest(t)
	base := time.UnixMilli(1_700_000_000_000)
	fileBug(t, s, Bug{ID: "a", WorkID: "w1", Repo: "o/r", FoundAt: base, Category: CategoryDeployment})
	fileBug(t, s, Bug{ID: "b", WorkID: "w1", Repo: "o/r", FoundAt: base.Add(time.Minute), Category: CategoryUserFacing})
	fileBug(t, s, Bug{ID: "c", WorkID: "w2", Repo: "o/other", FoundAt: base.Add(2 * time.Minute), Category: CategoryDeployment})
	fileBug(t, s, Bug{ID: "d", SessionID: "e1", Repo: "o/r", FoundAt: base.Add(-time.Minute)})
	if _, err := s.UpdateBug("b", func(b *Bug) ([]BugNote, error) {
		b.Status, b.FixSessionID = BugFixing, "s1"
		return []BugNote{{Kind: BugEventFixStarted}}, nil
	}); err != nil {
		t.Fatal(err)
	}
	ids := func(q BugQuery) string {
		list, err := s.ListBugs(q)
		if err != nil {
			t.Fatal(err)
		}
		out := ""
		for _, b := range list {
			out += b.ID
		}
		return out
	}
	for _, c := range []struct {
		q    BugQuery
		want string
	}{
		{BugQuery{}, "cbad"},
		{BugQuery{WorkID: "w1"}, "ba"},
		{BugQuery{Repo: "o/other"}, "c"},
		{BugQuery{Status: BugOpen}, "cad"},
		{BugQuery{FixSessionID: "s1"}, "b"},
		{BugQuery{SessionID: "e1"}, "d"},
		{BugQuery{SessionID: "e1", Repo: "o/other"}, ""},
		{BugQuery{FixWorkID: "none"}, ""},
		{BugQuery{WorkID: "w1", Status: BugFixing}, "b"},
		{BugQuery{Category: CategoryDeployment}, "ca"},
		{BugQuery{Category: CategoryDeployment, Repo: "o/r"}, "a"},
		{BugQuery{Category: CategorySecurity}, ""},
	} {
		if got := ids(c.q); got != c.want {
			t.Fatalf("%+v: %q, want %q", c.q, got, c.want)
		}
	}
}

func TestAnIssueIsFiledOncePerRepo(t *testing.T) {
	s := openTest(t)
	fileBug(t, s, Bug{ID: "a", WorkID: "w", Repo: "o/r", Source: BugSourceIssue, IssueNumber: 5})
	if _, err := s.FileBug(Bug{ID: "b", WorkID: "w2", Repo: "o/r", Source: BugSourceIssue, IssueNumber: 5}); !errors.Is(err, ErrIssueFiled) {
		t.Fatalf("the same issue twice: %v", err)
	}
	fileBug(t, s, Bug{ID: "c", WorkID: "w", Repo: "o/other", Source: BugSourceIssue, IssueNumber: 5}) // another repo's #5
	fileBug(t, s, Bug{ID: "d", WorkID: "w", Repo: "o/r"})                                             // described bugs have no issue
	fileBug(t, s, Bug{ID: "e", WorkID: "w", Repo: "o/r"})
	got, err := s.BugByIssue("o/r", 5)
	if err != nil || got.ID != "a" {
		t.Fatalf("BugByIssue = %+v, %v", got, err)
	}
	if evs := bugEvents(t, s, "b"); len(evs) != 0 {
		t.Fatalf("a refused bug left events: %+v", evs)
	}
}

func TestEveryStatusChangeWritesAnEvent(t *testing.T) {
	s := openTest(t)
	fileBug(t, s, Bug{ID: "b", WorkID: "w", Repo: "o/r", Source: BugSourceIssue, IssueNumber: 3})
	steps := []struct {
		kind, to string
	}{
		{BugEventFixStarted, BugFixing},
		{BugEventFixAbandoned, BugOpen},
		{BugEventFixStarted, BugFixing},
		{BugEventFixed, BugFixed},
		{BugEventReopened, BugOpen},
		{BugEventWontFix, BugWontFix},
		{BugEventReopened, BugOpen},
		{BugEventDuplicate, BugDuplicate},
	}
	for _, st := range steps {
		if _, err := s.UpdateBug("b", func(b *Bug) ([]BugNote, error) {
			b.Status = st.to
			return []BugNote{{Kind: st.kind, Data: map[string]any{"step": st.kind}}}, nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	evs := bugEvents(t, s, "b")
	if len(evs) != len(steps)+1 {
		t.Fatalf("%d events, want %d: %+v", len(evs), len(steps)+1, evs)
	}
	if evs[0].Kind != BugEventFiled || evs[0].FromStatus != "" || evs[0].ToStatus != BugOpen || evs[0].Data["issue_number"] != float64(3) {
		t.Fatalf("filed event = %+v", evs[0])
	}
	from := BugOpen
	for i, st := range steps {
		e := evs[i+1]
		if e.Kind != st.kind || e.FromStatus != from || e.ToStatus != st.to || e.Data["step"] != st.kind || e.BugID != "b" {
			t.Fatalf("event %d = %+v, want %s %s→%s", i+1, e, st.kind, from, st.to)
		}
		from = st.to
	}
}

func TestAStatusChangeWithoutAnEventIsRefused(t *testing.T) {
	s := openTest(t)
	fileBug(t, s, Bug{ID: "b", WorkID: "w", Repo: "o/r"})
	if _, err := s.UpdateBug("b", func(b *Bug) ([]BugNote, error) { b.Status = BugWontFix; return nil, nil }); err == nil {
		t.Fatal("a status change without an event was written")
	}
	// A change that keeps the status needs none, and writes none.
	if _, err := s.UpdateBug("b", func(b *Bug) ([]BugNote, error) { b.Title = "Renamed"; return nil, nil }); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetBug("b")
	if got.Status != BugOpen || got.Title != "Renamed" {
		t.Fatalf("bug = %+v", got)
	}
	if evs := bugEvents(t, s, "b"); len(evs) != 1 {
		t.Fatalf("events = %+v, want only filed", evs)
	}
}

func TestUpdateBugRefusesBadChanges(t *testing.T) {
	s := openTest(t)
	fileBug(t, s, Bug{ID: "b", WorkID: "w", Repo: "o/r", Title: "kept"})
	wontFix := []BugNote{{Kind: BugEventWontFix}}
	for name, fn := range map[string]func(*Bug) ([]BugNote, error){
		"fn error":       func(b *Bug) ([]BugNote, error) { b.Title = "lost"; return wontFix, errors.New("no") },
		"unknown status": func(b *Bug) ([]BugNote, error) { b.Status = "gone"; return wontFix, nil },
		"new id":         func(b *Bug) ([]BugNote, error) { b.ID = "other"; return wontFix, nil },
	} {
		if _, err := s.UpdateBug("b", fn); err == nil {
			t.Fatalf("%s: accepted", name)
		}
	}
	got, _ := s.GetBug("b")
	if got.Title != "kept" || got.Status != BugOpen {
		t.Fatalf("a refused change was written: %+v", got)
	}
	if evs := bugEvents(t, s, "b"); len(evs) != 1 {
		t.Fatalf("a refused change wrote events: %+v", evs)
	}
}

func TestBugEventsOfSeveralBugs(t *testing.T) {
	s := openTest(t)
	fileBug(t, s, Bug{ID: "a", WorkID: "w", Repo: "o/r"})
	fileBug(t, s, Bug{ID: "b", WorkID: "w", Repo: "o/r"})
	fileBug(t, s, Bug{ID: "c", WorkID: "w", Repo: "o/r"})
	if evs, err := s.BugEvents(); err != nil || len(evs) != 3 {
		t.Fatalf("all events = %+v, %v", evs, err)
	}
	if evs, err := s.BugEvents("a", "c"); err != nil || len(evs) != 2 || evs[0].BugID != "a" || evs[1].BugID != "c" {
		t.Fatalf("events of a and c = %+v, %v", evs, err)
	}
}

func TestOneChangeWritesSeveralEventsInOrder(t *testing.T) {
	s := openTest(t)
	fileBug(t, s, Bug{ID: "b", WorkID: "w", Repo: "o/r", Severity: SeverityHigh})
	got, err := s.UpdateBug("b", func(b *Bug) ([]BugNote, error) {
		b.Severity, b.Status = SeverityLow, BugWontFix
		return []BugNote{{Kind: BugEventSeverityChanged, Data: map[string]any{"to": "low"}}, {Kind: BugEventWontFix}}, nil
	})
	if err != nil || got.Status != BugWontFix || got.Severity != SeverityLow {
		t.Fatalf("bug = %+v, %v", got, err)
	}
	evs := bugEvents(t, s, "b")
	if len(evs) != 3 {
		t.Fatalf("events = %+v", evs)
	}
	sev, end := evs[1], evs[2]
	if sev.Kind != BugEventSeverityChanged || sev.FromStatus != BugOpen || sev.ToStatus != BugOpen || sev.Data["to"] != "low" {
		t.Fatalf("the first event keeps the status: %+v", sev)
	}
	if end.Kind != BugEventWontFix || end.FromStatus != BugOpen || end.ToStatus != BugWontFix {
		t.Fatalf("the last event carries the status change: %+v", end)
	}
	// A note without a kind refuses the whole change.
	if _, err := s.UpdateBug("b", func(b *Bug) ([]BugNote, error) {
		b.Status = BugOpen
		return []BugNote{{Kind: BugEventReopened}, {}}, nil
	}); err == nil {
		t.Fatal("a note without a kind was written")
	}
	if after, _ := s.GetBug("b"); after.Status != BugWontFix || len(bugEvents(t, s, "b")) != 3 {
		t.Fatalf("a refused change was written: %+v", after)
	}
}

func TestTheTriageStateFollowsTheTriageFields(t *testing.T) {
	s := openTest(t)
	fileBug(t, s, Bug{ID: "b", WorkID: "w", Repo: "o/r"})
	state := func() string {
		b, err := s.GetBug("b")
		if err != nil {
			t.Fatal(err)
		}
		return b.TriageState
	}
	if got := state(); got != TriageStatePending {
		t.Fatalf("a new bug is %s", got)
	}
	set := func(failed bool) {
		if _, err := s.UpdateBug("b", func(b *Bug) ([]BugNote, error) {
			b.TriageModel, b.TriageFailed = "haiku", failed
			return []BugNote{{Kind: BugEventTriaged}}, nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	set(true)
	if got := state(); got != TriageStateFailed {
		t.Fatalf("a failed triage is %s", got)
	}
	set(false)
	if got := state(); got != TriageStateDone {
		t.Fatalf("a triage with a suggestion is %s", got)
	}
}
