//go:build integration

package analytics

import (
	"fmt"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/usage"
)

// deployFixture is qualityFixture (whose bugs have no kind, impact or area) plus three bugs with them:
//
//	D1 deployment, high, hits everyone, "cloud sync": fix merged Dec 12 13:00, deployed Dec 13 13:00.
//	   Triage suggested deployment (kept) and some people (changed).
//	D2 deployment, medium, hits some people, "cloud sync", of commission F2: fix merged Dec 15 noon and
//	   still waiting for a deploy at now (Dec 18 noon). Triage suggested user-facing (changed) and some
//	   people (kept).
//	D3 user-facing, low, hits one person, "Mac app: settings": fixed Dec 16 10:00, a day after it was
//	   found. Triage suggested user-facing (kept) and some people (changed).
func deployFixture(t *testing.T) *bizEnv {
	t.Helper()
	b := qualityFixture(t)
	fileBugs(t, b, []fixtureBug{
		{store.Bug{ID: "D1", Repo: "api", FoundAt: bt(12, 12, 10, 0), Severity: "high",
			Category: store.CategoryDeployment, SuggestedCategory: store.CategoryDeployment,
			Impact: store.ImpactEveryone, SuggestedImpact: store.ImpactSome, Area: "cloud sync"},
			[]ev{{"triaged", "open", bt(12, 12, 10, 0), nil}, {"fix_started", "fixing", bt(12, 12, 11, 0), nil},
				{"merged_awaiting_deploy", "awaiting_deploy", bt(12, 12, 13, 0), nil}, {"deployed", "fixed", bt(12, 13, 13, 0), nil}}},
		{store.Bug{ID: "D2", WorkID: "F2", Repo: "api", FoundAt: bt(12, 14, 10, 0), Severity: "medium",
			Category: store.CategoryDeployment, SuggestedCategory: store.CategoryUserFacing,
			Impact: store.ImpactSome, SuggestedImpact: store.ImpactSome, Area: "cloud sync"},
			[]ev{{"triaged", "open", bt(12, 14, 10, 0), nil}, {"fix_started", "fixing", bt(12, 14, 11, 0), nil},
				{"merged_awaiting_deploy", "awaiting_deploy", bt(12, 15, 12, 0), nil}}},
		{store.Bug{ID: "D3", Repo: "web", FoundAt: bt(12, 15, 10, 0), Severity: "low",
			Category: store.CategoryUserFacing, SuggestedCategory: store.CategoryUserFacing,
			Impact: store.ImpactOne, SuggestedImpact: store.ImpactSome, Area: "Mac app: settings"},
			[]ev{{"triaged", "open", bt(12, 15, 10, 0), nil}, {"fixed", "fixed", bt(12, 16, 10, 0), nil}}},
	})
	return b
}

func deployReport(t *testing.T) QualityReport {
	t.Helper()
	b := deployFixture(t)
	rep, err := Quality(b.st, b.cfg, "month", 0, bnow)
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

// A bug waiting for its fix to deploy is counted apart, and not as fixed.
func TestQualityCountsABugWaitingForADeployAsNotFixed(t *testing.T) {
	c := deployReport(t).Counts
	if c.Found != 7 || c.AwaitingDeploy != 1 || c.Fixed != 3 || c.Fixing != 1 || c.Open != 0 || !same(c.FixRatePct, f(42.9)) {
		t.Fatalf("counts = %+v (fix rate %s)", c, show(c.FixRatePct))
	}
}

func TestQualityTimesWaitingForADeploy(t *testing.T) {
	tm := deployReport(t).Times
	wantSpread(t, "merge to deployed", tm.MergeToDeployed, 1, hours(24), hours(24))
	if tm.InStatus[2].Status != store.BugAwaitingDeploy || tm.InStatus[2].Label != "Waiting for a deploy" {
		t.Fatalf("in status = %+v", tm.InStatus)
	}
	// D1 waited 24h for its deploy, D2 has waited 72h so far.
	wantSpread(t, "time waiting for a deploy", tm.InStatus[2].Spread, 2, hours(48), hours(72))
	// B1 24h, D1 27h (found to deployed), D3 24h.
	wantSpread(t, "found to fixed", tm.FoundToFixed, 3, hours(24), hours(27))
}

func TestQualityTriageAgreementOnKindAndImpact(t *testing.T) {
	tr := deployReport(t).Triage
	if tr.CategoryCompared != 3 || tr.CategoryAgreed != 2 || !same(tr.CategoryAgreementPct, f(66.7)) ||
		tr.ImpactCompared != 3 || tr.ImpactAgreed != 1 || !same(tr.ImpactAgreementPct, f(33.3)) {
		t.Fatalf("triage = %+v (kind of bug %s, impact %s)", tr, show(tr.CategoryAgreementPct), show(tr.ImpactAgreementPct))
	}
}

func TestQualityBreaksBugsDownByKindImpactAndArea(t *testing.T) {
	want := map[string]string{
		"category": "Not set 4/1 $6; Deployment 2/1 $0; User-facing 1/1 $0",
		"impact":   "Not set 4/1 $6; Everyone 1/1 $0; One person 1/1 $0; Some people 1/0 $0",
		"area":     "Not set 4/1 $6; cloud sync 2/1 $0; Mac app: settings 1/1 $0",
	}
	labels := map[string]string{"category": "Kind of bug", "impact": "Who it hits", "area": "Area"}
	seen := 0
	for _, bd := range deployReport(t).Breakdowns {
		if w, ok := want[bd.Key]; ok {
			seen++
			if got := groups(bd); got != w || bd.Label != labels[bd.Key] {
				t.Fatalf("%s (%q):\n got %s\nwant %s", bd.Key, bd.Label, got, w)
			}
		}
	}
	if seen != len(want) {
		t.Fatalf("%d of the %d new breakdowns", seen, len(want))
	}
}

// categoryRow renders a by-category row as "category label found/fixed/open median [severities]".
func categoryRow(c QualityCategory) string {
	return fmt.Sprintf("%s %q %d/%d/%d %s [%s]", c.Category, c.Label, c.Found, c.Fixed, c.Open, show(c.FoundToFixed.MedianSec), groups(QualityBreakdown{Groups: c.Severities}))
}

// Deployment bugs sit apart from user-facing ones, in the store's order, with the bugs of no kind last.
func TestQualityByCategorySetsTheKindsSideBySide(t *testing.T) {
	rep := deployReport(t)
	var got []string
	for _, c := range rep.ByCategory {
		got = append(got, categoryRow(c))
	}
	want := []string{
		`user_facing "User-facing" 1/1/0 86400 [Low 1/1 $0]`,
		`deployment "Deployment" 2/1/1 97200 [High 1/1 $0; Medium 1/0 $0]`,
		` "Not set" 4/1/1 86400 [High 1/1 $2; Low 1/0 $4; Medium 1/0 $0; Not set 1/0 $0]`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("by category:\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if !strings.Contains(strings.Join(rep.Notes, " "), "Deployment bugs count as fixed when their fix deployed") {
		t.Fatalf("notes = %v", rep.Notes)
	}
}

// A commission's bug waiting for a deploy is still open on the list of commissions with the most bugs.
func TestTopCommissionsCountABugWaitingForADeployAsOpen(t *testing.T) {
	top := deployReport(t).TopCommissions
	if len(top) != 3 || top[1].WorkID != "F2" || top[1].Bugs != 1 || top[1].Open != 1 {
		t.Fatalf("top commissions = %+v", top)
	}
}

func TestTheBugsDatasetHasKindImpactAreaAndDeployWait(t *testing.T) {
	b := deployFixture(t)
	from, to, _ := BusinessRange("month", 0, bnow)
	res, err := Explore(b.st, b.cfg, usage.Table{}, Query{Dataset: "bugs", By: []string{"category"}, Measures: []string{"bugs", "fixed", "open", "deploy_wait_sec"},
		Facets: []string{"impact", "area"}, From: from, To: to})
	if err != nil {
		t.Fatal(err)
	}
	// Open: B2 being fixed and D2 waiting for a deploy.
	if tot := res.Totals; tot["bugs"] != 7 || tot["fixed"] != 3 || tot["open"] != 2 || tot["deploy_wait_sec"] != 86400 {
		t.Fatalf("totals = %v", tot)
	}
	var deployment *Group
	for i, g := range res.Groups {
		if g.Keys["category"] == "Deployment" {
			deployment = &res.Groups[i]
		}
	}
	if deployment == nil || deployment.Values["bugs"] != 2 || deployment.Values["open"] != 1 || deployment.Values["deploy_wait_sec"] != 86400 {
		t.Fatalf("deployment = %+v (all %+v)", deployment, res.Groups)
	}
	if len(res.Facets["impact"]) != 4 || len(res.Facets["area"]) != 3 {
		t.Fatalf("facets = %+v", res.Facets)
	}
}

// Every kind of bug and impact the store knows has a label, so none reads blank.
func TestEveryCategoryAndImpactHasALabel(t *testing.T) {
	for _, c := range store.Categories {
		if categoryLabels[c] == "" {
			t.Fatalf("category %q has no label", c)
		}
	}
	for _, i := range store.Impacts {
		if impactLabels[i] == "" {
			t.Fatalf("impact %q has no label", i)
		}
	}
	if len(categoryLabels) != len(store.Categories) || len(impactLabels) != len(store.Impacts) {
		t.Fatal("a label for a value the store does not have")
	}
}
