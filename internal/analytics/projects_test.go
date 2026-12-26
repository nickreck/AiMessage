package analytics

import (
	"testing"
	"time"

	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/store/storetest"
)

var projectsNow = time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

// projectsCfg titles both projects, so a label that names them reads in titles.
func projectsCfg() config.Config {
	return config.Config{Repos: []config.Repo{{Name: "app", Title: "Shop app"}, {Name: "mobile", Title: "Mobile"}}}
}

// projectsStore holds one open commission in app (plus extras) started this month, with spend, an
// unanswered question and a bug found in it.
func projectsStore(extras []store.WorkRepo) *storetest.Mock {
	created := projectsNow.Add(-48 * time.Hour)
	st := storetest.New()
	st.ListWorkFunc = func(bool) ([]store.Work, error) {
		return []store.Work{{ID: "w1", Title: "Search", Repo: "app", ExtraRepos: extras, Phase: "implementing", ManagerSession: "m1",
			CreatedAt: created, UpdatedAt: created}}, nil
	}
	st.AllSessionsFunc = func() ([]store.Session, error) {
		return []store.Session{{ID: "m1", Repo: "app", Role: "manager", WorkID: "w1", Tool: "claude", StartedAt: created}}, nil
	}
	cost := int64(2e6)
	st.ListUsageFunc = func(string, time.Time) ([]store.Usage, error) {
		return []store.Usage{{SessionID: "m1", Tool: "claude", Model: "m", CostMicros: &cost, At: created.Add(time.Hour)}}, nil
	}
	st.ListEntriesFunc = func(string, int64, int) ([]store.WorkEntry, error) {
		return []store.WorkEntry{{ID: 1, WorkID: "w1", Kind: kindOwnerQuestion, At: created.Add(2 * time.Hour)}}, nil
	}
	st.ListBugsFunc = func(store.BugQuery) ([]store.Bug, error) {
		return []store.Bug{{ID: "b1", WorkID: "w1", Repo: "app", Title: "Crash", FoundAt: created.Add(3 * time.Hour)}}, nil
	}
	return st
}

// requestLabels are the labels of the request itself in every report row that names it.
type requestLabels struct{ business, waiting, inFlight, quality string }

func labelsOf(t *testing.T, st store.API) requestLabels {
	t.Helper()
	biz, err := Business(st, projectsCfg(), "month", 0, projectsNow)
	if err != nil {
		t.Fatal(err)
	}
	del, err := Delivery(st, projectsCfg(), "month", 0, projectsNow)
	if err != nil {
		t.Fatal(err)
	}
	q, err := Quality(st, projectsCfg(), "month", 0, projectsNow)
	if err != nil {
		t.Fatal(err)
	}
	if len(biz.Requests) != 1 || len(del.Now.WaitingOnYou.Items) != 1 || len(del.Now.InFlight) != 1 || len(q.TopCommissions) != 1 {
		t.Fatalf("want one row each; got %d requests, %d waiting, %d in flight, %d commissions",
			len(biz.Requests), len(del.Now.WaitingOnYou.Items), len(del.Now.InFlight), len(q.TopCommissions))
	}
	return requestLabels{biz.Requests[0].Project, del.Now.WaitingOnYou.Items[0].Project, del.Now.InFlight[0].Project, q.TopCommissions[0].Project}
}

func TestRequestRowsNameEveryProject(t *testing.T) {
	for _, tc := range []struct {
		name   string
		extras []store.WorkRepo
		want   string
	}{
		{"one project", nil, "Shop app"},
		{"two projects", []store.WorkRepo{{Repo: "mobile"}}, "Shop app + Mobile"},
		{"an untitled extra goes by its name", []store.WorkRepo{{Repo: "mobile"}, {Repo: "cloud"}}, "Shop app + Mobile + cloud"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := requestLabels{tc.want, tc.want, tc.want, tc.want}
			if got := labelsOf(t, projectsStore(tc.extras)); got != want {
				t.Fatalf("labels %+v, want %+v", got, want)
			}
		})
	}
}

// Project groups and the explore dataset's project stay on the main project of a two-project request.
func TestProjectGroupsStayOnTheMainProject(t *testing.T) {
	st := projectsStore([]store.WorkRepo{{Repo: "mobile"}})
	biz, err := Business(st, projectsCfg(), "month", 0, projectsNow)
	if err != nil {
		t.Fatal(err)
	}
	if len(biz.ByProject) != 1 || biz.ByProject[0].Key != "app" || biz.ByProject[0].Label != "Shop app" {
		t.Errorf("ByProject = %+v, want one group app / Shop app", biz.ByProject)
	}
	del, err := Delivery(st, projectsCfg(), "month", 0, projectsNow)
	if err != nil {
		t.Fatal(err)
	}
	if ps := del.Now.Projects; len(ps) != 1 || ps[0].Key != "app" || ps[0].Label != "Shop app" {
		t.Errorf("delivery projects = %+v, want one project app / Shop app", ps)
	}
	rows, _, err := requestRows(st, projectsCfg(), Query{From: projectsNow.AddDate(0, -1, 0), To: projectsNow})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].d["project"] != "Shop app" {
		t.Errorf("explore rows %+v, want one with project Shop app", rows)
	}
}
