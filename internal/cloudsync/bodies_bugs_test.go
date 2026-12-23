package cloudsync

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/store"
)

// sampleBugs are two bugs of a commission, newest first, with what the phone must not see.
func sampleBugs() []store.Bug {
	deployed := at.Add(2 * time.Hour)
	return []store.Bug{
		{ID: "b2", WorkID: "w1", Repo: "app", Title: "Totals are off", Description: "By one, every month.", Status: store.BugAwaitingDeploy,
			Severity: store.SeverityHigh, Impact: store.ImpactEveryone, TriageKind: store.BugFixErrand, TriageReason: "small", CreatedAt: at.Add(time.Hour),
			DeployedAt: &deployed, FixSessionID: "s7", LinkReason: "named the totals", DeploySHA: "abc123"},
		{ID: "b1", WorkID: "w1", Title: "Login loops", Status: store.BugOpen, CreatedAt: at},
	}
}

func TestWorkBodyCarriesItsBugs(t *testing.T) {
	in := sampleWork()
	in.Bugs = sampleBugs()
	b := NewWorkBody("acme/app", in)
	deployed := at.Add(2 * time.Hour)
	want := []BugBody{
		{ID: "b2", Title: "Totals are off", Description: "By one, every month.", State: "awaiting_deploy", Severity: "high", Impact: "everyone",
			FixKindSuggested: "errand", CreatedAt: at.Add(time.Hour), DeployedAt: &deployed},
		{ID: "b1", Title: "Login loops", State: "open", CreatedAt: at},
	}
	if len(b.Bugs) != len(want) {
		t.Fatalf("bugs %+v", b.Bugs)
	}
	for i := range want {
		got, w := b.Bugs[i], want[i]
		if (got.DeployedAt == nil) != (w.DeployedAt == nil) || got.DeployedAt != nil && !got.DeployedAt.Equal(*w.DeployedAt) {
			t.Errorf("bug %d deployed at %v, want %v", i, got.DeployedAt, w.DeployedAt)
		}
		got.DeployedAt, w.DeployedAt = nil, nil
		if got != w {
			t.Errorf("bug %d = %+v, want %+v", i, got, w)
		}
	}
	wantKeys(t, "bug", keysOf(t, b.Bugs[0]), "id", "title", "description", "state", "severity", "impact", "fix_kind_suggested",
		"created_at", "deployed_at")
	raw, _ := json.Marshal(b.Bugs)
	for _, bad := range []string{"s7", "named the totals", "abc123", "small"} {
		if strings.Contains(string(raw), bad) {
			t.Errorf("the bugs carry %s: %s", bad, raw)
		}
	}
	if !strings.Contains(string(raw), `"deployed_at":null`) || !strings.Contains(string(raw), `"severity":""`) {
		t.Errorf("a bug not yet triaged or deployed: %s", raw)
	}
}

// A bug's title and description are cleaned, then cut: the title as a name.
func TestWorkBodyBugTextsAreCleanedThenCut(t *testing.T) {
	dirty := "in /Users/a/src/app/x with " + awsKey
	in := sampleWork()
	in.Bugs = []store.Bug{{ID: "b1", Title: dirty, Description: dirty}}
	b := cleaned[WorkBody](t, NewWorkBody("acme/app", in))
	if want := "in [repo]/x with " + awsRedacted; b.Bugs[0].Title != want || b.Bugs[0].Description != want {
		t.Errorf("bug %+v", b.Bugs[0])
	}

	in.Bugs = []store.Bug{{ID: "b1", Title: keyAtTheCut("", nameCut.bytes), Description: keyAtTheCut("", bugCut.bytes)}}
	b = cleaned[WorkBody](t, NewWorkBody("acme/app", in))
	wantKeyRedactedAtTheCut(t, "bug title", b.Bugs[0].Title)
	wantKeyRedactedAtTheCut(t, "bug description", b.Bugs[0].Description)

	in.Bugs = []store.Bug{{ID: "b1", Title: "two\nlines", Description: "two\nlines"}}
	b = cleaned[WorkBody](t, NewWorkBody("acme/app", in))
	if b.Bugs[0].Title != "two lines" || b.Bugs[0].Description != "two\nlines" {
		t.Errorf("a title reads as one line, a description keeps its lines: %+v", b.Bugs[0])
	}
}

// The newest MaxListed bugs are listed, in the order given.
func TestWorkBodyListsTheNewestBugs(t *testing.T) {
	in := WorkWith{Work: store.Work{ID: "w1"}}
	for i := range MaxListed + 5 {
		in.Bugs = append(in.Bugs, store.Bug{ID: "b" + string(rune('A'+i))})
	}
	b := NewWorkBody("acme/app", in)
	var ids []string
	for _, bug := range b.Bugs {
		ids = append(ids, bug.ID)
	}
	var want []string
	for _, bug := range in.Bugs[:MaxListed] {
		want = append(want, bug.ID)
	}
	if !slices.Equal(ids, want) {
		t.Errorf("listed %v, want the first %d: %v", ids, MaxListed, want)
	}
}
