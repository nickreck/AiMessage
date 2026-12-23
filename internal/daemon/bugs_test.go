//go:build integration

package daemon

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/github"
	"github.com/nickreck/guild/internal/id"
	"github.com/nickreck/guild/internal/naming"
	"github.com/nickreck/guild/internal/recap"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/work"
)

// bugHarness is the pull request harness (its commission h.work is open in pr_open, with draft pull
// request #7) plus a feature: a closed commission whose pull request #3 of 120 lines was merged. Its
// claude answers `claude -p` from GUILD_HOME: a link prompt (it has the candidates marker) from
// link.reply, any other (triage) from triage.reply, and fails when there is none (after 30 seconds
// while link.slow or triage.slow exists); with link.title it answers the candidate of that title.
// Every prompt is logged to triage.log; every other launch is
// the work agent.
type bugHarness struct {
	*prHarness
	feature string
	// mergedAt is when the feature's pull request was merged.
	mergedAt time.Time
}

const goodTriage = `{"kind": "errand", "severity": "high", "category": "user_facing", "impact": "some", "area": "Search page", "title": "Search fails on empty input", "reason": "One handler misses a check."}`

func newBugHarness(t *testing.T) *bugHarness {
	t.Helper()
	p := newPRHarness(t)
	bin := filepath.Join(p.home, "bin")
	if err := os.Rename(filepath.Join(bin, "claude"), filepath.Join(bin, "claude-agent")); err != nil {
		t.Fatal(err)
	}
	wrapper := "#!/bin/sh\nif [ \"$1\" = \"-p\" ]; then\n" +
		"  printf '%s\\n' \"$2\" >> \"$GUILD_HOME/triage.log\"\n" +
		"  r=triage\n" +
		"  case \"$2\" in *'<<<CANDIDATES'*) r=link;; esac\n" +
		"  if [ -f \"$GUILD_HOME/$r.slow\" ]; then sleep 30; fi\n" +
		"  if [ $r = link ] && [ -f \"$GUILD_HOME/link.title\" ]; then\n" +
		"    ref=$(printf '%s\\n' \"$2\" | awk -v t=\"$(cat \"$GUILD_HOME/link.title\")\" 'substr($0, length($0) - length(t) - 2) == \"): \" t { print $1; exit }')\n" +
		"    printf '{\"match\": \"%s\", \"reason\": \"It changed that part.\"}' \"$ref\"; exit 0\n" +
		"  fi\n" +
		"  if [ -f \"$GUILD_HOME/$r.reply\" ]; then cat \"$GUILD_HOME/$r.reply\"; exit 0; fi\n" +
		"  echo \"no $r today\" >&2; exit 1\nfi\n" +
		"exec \"$(dirname \"$0\")/claude-agent\" \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(wrapper), 0o755); err != nil {
		t.Fatal(err)
	}
	isolateAgents(t)
	h := &bugHarness{prHarness: p, mergedAt: time.Now().Add(-48 * time.Hour).Truncate(time.Millisecond)}
	h.feature = h.saveFeature()
	h.write("issues.json", `[{"number": 12, "title": "Export drops the last row", "body": "Exporting 10 rows gives 9.", "url": "https://github.com/o/r/issues/12", "state": "OPEN", "labels": []}]`)
	return h
}

// saveFeature stores a delivered commission whose pull request #3 was merged, as the work package
// leaves one.
func (h *bugHarness) saveFeature() string {
	h.t.Helper()
	wid := id.New()
	st := h.srv.store
	if err := st.SaveWork(store.Work{ID: wid, Title: "Fast search", Repo: h.repo, Base: "main", Objective: "Make the search endpoint fast.", Phase: work.PhaseMerged, Closed: true}); err != nil {
		h.t.Fatal(err)
	}
	for _, e := range []store.WorkEntry{
		{Kind: work.KindDeliverable, At: h.mergedAt.Add(-time.Hour), Data: map[string]any{"kind": "pr", "number": 3, "url": "https://github.com/o/r/pull/3", "state": "OPEN"}},
		{Kind: work.KindDeliverableState, At: h.mergedAt, Data: map[string]any{"kind": "pr", "number": 3, "url": "https://github.com/o/r/pull/3", "state": "MERGED"}},
		{Kind: kindPRSize, At: h.mergedAt, Data: map[string]any{"number": 3, "additions": 100, "deletions": 20}},
	} {
		e.WorkID = wid
		if _, _, err := st.AppendEntry(e); err != nil {
			h.t.Fatal(err)
		}
	}
	return wid
}

func (h *bugHarness) triageReplies(reply string) {
	h.t.Helper()
	if err := os.WriteFile(filepath.Join(h.home, "triage.reply"), []byte(reply), 0o644); err != nil {
		h.t.Fatal(err)
	}
}

// fileNow files a bug and returns the reply, given before triage is done.
func (h *bugHarness) fileNow(workID string, req BugFileRequest) BugView {
	h.t.Helper()
	var b BugView
	h.want(200, "POST", "/v1/work/"+workID+"/bugs", req, &b)
	return b
}

// file files a bug and waits for its triage, so the events after it come in order.
func (h *bugHarness) file(workID string, req BugFileRequest) BugView {
	h.t.Helper()
	return h.triaged(h.fileNow(workID, req).ID)
}

// triaged waits until the bug's triage is done or failed.
func (h *bugHarness) triaged(id string) BugView {
	h.t.Helper()
	var b BugView
	waitFor(h.t, "bug "+id+" to be triaged", func() bool {
		b = h.bug(id)
		return b.TriageState != store.TriageStatePending
	})
	return b
}

func (h *bugHarness) bug(id string) BugView {
	h.t.Helper()
	var list BugList
	h.want(200, "GET", "/v1/bugs", nil, &list)
	for _, b := range list.Bugs {
		if b.ID == id {
			return b
		}
	}
	h.t.Fatalf("no bug %s", id)
	return BugView{}
}

func eventKinds(b BugView) string {
	var out []string
	for _, e := range b.Events {
		out = append(out, e.Kind)
	}
	return strings.Join(out, ",")
}

// bugEntries are a commission's ledger entries pointing at bugs.
func (h *bugHarness) bugEntries(workID string) []store.WorkEntry {
	es, err := h.srv.store.EntriesOfKind(workID, kindBug)
	if err != nil {
		h.t.Fatal(err)
	}
	return es
}

func TestFilingADescribedBugTriagesIt(t *testing.T) {
	h := newBugHarness(t)
	h.triageReplies(goodTriage)
	filed := h.fileNow(h.feature, BugFileRequest{Description: "  Searching with an empty box shows an error page instead of nothing  "})
	if filed.TriageState != store.TriageStatePending || filed.Title != "Searching with an empty box shows an error" || eventKinds(filed) != "filed" {
		t.Fatalf("the reply comes before triage: %+v", filed.Bug)
	}
	b := h.triaged(filed.ID)
	switch {
	case b.Status != store.BugOpen || b.Source != store.BugSourceOwner || b.WorkID != h.feature || b.Repo != h.repo:
		t.Fatalf("bug = %+v", b.Bug)
	case b.Description != "Searching with an empty box shows an error page instead of nothing":
		t.Fatalf("description = %q", b.Description)
	case b.Title != "Search fails on empty input" || b.TriageKind != store.BugFixErrand || b.TriageReason != "One handler misses a check.":
		t.Fatalf("triage = %+v", b.Bug)
	case b.Severity != store.SeverityHigh || b.SuggestedSeverity != store.SeverityHigh || b.SeveritySource != store.SetByTriage || b.TriageModel != "haiku" || b.TriageFailed || b.TriageState != store.TriageStateDone:
		t.Fatalf("severity = %+v", b.Bug)
	case b.Category != store.CategoryUserFacing || b.SuggestedCategory != store.CategoryUserFacing || b.CategorySource != store.SetByTriage:
		t.Fatalf("category = %+v", b.Bug)
	case b.Impact != store.ImpactSome || b.SuggestedImpact != store.ImpactSome || b.ImpactSource != store.SetByTriage:
		t.Fatalf("impact = %+v", b.Bug)
	case b.Area != "Search page" || b.SuggestedArea != "Search page" || b.AreaSource != store.SetByTriage:
		t.Fatalf("area = %+v", b.Bug)
	case eventKinds(b) != "filed,triaged":
		t.Fatalf("events = %s", eventKinds(b))
	}
	if d := b.Events[1].Data; d["category"] != store.CategoryUserFacing || d["impact"] != store.ImpactSome || d["area"] != "Search page" || d["severity"] != store.SeverityHigh {
		t.Fatalf("the triaged event = %+v", d)
	}
	// The feature as it was: merged at, pull request, size and cost.
	if b.FeatureMergedAt == nil || !b.FeatureMergedAt.Equal(h.mergedAt) || b.FeaturePRNumber != 3 || b.FeaturePRURL != "https://github.com/o/r/pull/3" {
		t.Fatalf("feature = %+v", b.Bug)
	}
	if b.FeatureChangedLines == nil || *b.FeatureChangedLines != 120 {
		t.Fatalf("feature lines = %v", b.FeatureChangedLines)
	}
	brief, _ := os.ReadFile(filepath.Join(h.home, "triage.log"))
	if !strings.Contains(string(brief), "error page instead of nothing") || !strings.Contains(string(brief), "Make the search endpoint fast.") {
		t.Fatalf("triage was not told the bug and the feature:\n%s", brief)
	}
	es := h.bugEntries(h.feature)
	if len(es) != 1 || es[0].Data["bug_id"] != b.ID || es[0].Data["event"] != store.BugEventFiled {
		t.Fatalf("the commission's ledger does not point at the bug: %+v", es)
	}
	var list BugList
	h.want(200, "GET", "/v1/work/"+h.feature+"/bugs", nil, &list)
	if len(list.Bugs) != 1 || list.Bugs[0].ID != b.ID || len(list.Bugs[0].Events) != 2 {
		t.Fatalf("the commission's bugs = %+v", list)
	}
}

func TestATriageFailureStillRecordsTheBug(t *testing.T) {
	for name, reply := range map[string]string{
		"claude fails":       "",
		"an unknown kind":    strings.Replace(goodTriage, `"errand"`, `"task"`, 1),
		"not json":           "It is an errand.",
		"a wrong severity":   strings.Replace(goodTriage, `"high"`, `"urgent"`, 1),
		"a wrong category":   strings.Replace(goodTriage, `"user_facing"`, `"frontend"`, 1),
		"a wrong impact":     strings.Replace(goodTriage, `"some"`, `"many"`, 1),
		"no area":            strings.Replace(goodTriage, `"Search page"`, `"  "`, 1),
		"the old reply form": `{"kind": "errand", "severity": "high", "title": "t", "reason": "r"}`,
	} {
		t.Run(name, func(t *testing.T) {
			h := newBugHarness(t)
			if reply != "" {
				h.triageReplies(reply)
			}
			b := h.file(h.feature, BugFileRequest{Description: "The export button does nothing on Safari when clicked"})
			if !b.TriageFailed || b.TriageState != store.TriageStateFailed || b.TriageKind != "" || b.SuggestedSeverity != "" || b.Severity != "" || b.SeveritySource != "" {
				t.Fatalf("a failed triage left a suggestion: %+v", b.Bug)
			}
			if b.Category != "" || b.SuggestedCategory != "" || b.Impact != "" || b.SuggestedImpact != "" || b.Area != "" || b.SuggestedArea != "" {
				t.Fatalf("a failed triage left a class: %+v", b.Bug)
			}
			if b.Title != "The export button does nothing on Safari when" || b.Status != store.BugOpen {
				t.Fatalf("bug = %+v", b.Bug)
			}
			if eventKinds(b) != "filed,triaged" || b.Events[1].Data["failed"] != true {
				t.Fatalf("events = %+v", b.Events)
			}
		})
	}
}

func TestFilingAGitHubIssue(t *testing.T) {
	h := newBugHarness(t)
	h.triageReplies(`{"kind": "commission", "severity": "medium", "category": "data", "impact": "everyone", "area": "Export", "title": "Rows lost in export", "reason": "Touches the exporter and the API."}`)
	b := h.file(h.feature, BugFileRequest{IssueNumber: 12})
	switch {
	case b.Source != store.BugSourceIssue || b.IssueNumber != 12 || b.IssueURL != "https://github.com/o/r/issues/12":
		t.Fatalf("issue = %+v", b.Bug)
	case b.Title != "Export drops the last row" || b.Description != "Exporting 10 rows gives 9.":
		t.Fatalf("an issue keeps its own title and body: %+v", b.Bug)
	case b.TriageKind != store.BugFixCommission || b.Severity != store.SeverityMedium || b.Category != store.CategoryData || b.Impact != store.ImpactEveryone || b.Area != "Export":
		t.Fatalf("triage = %+v", b.Bug)
	}
	brief, _ := os.ReadFile(filepath.Join(h.home, "triage.log"))
	if !strings.Contains(string(brief), "Export drops the last row") || !strings.Contains(string(brief), "gives 9") {
		t.Fatalf("triage was not told the issue:\n%s", brief)
	}
	if code := h.call("POST", "/v1/work/"+h.feature+"/bugs", BugFileRequest{IssueNumber: 12}, nil); code != 409 || !strings.Contains(h.lastBody, b.ID) {
		t.Fatalf("the same issue again: %d %s", code, h.lastBody)
	}
	if code := h.call("POST", "/v1/work/"+h.feature+"/bugs", BugFileRequest{IssueNumber: 99}, nil); code != 404 {
		t.Fatalf("an issue the repo does not have: %d %s", code, h.lastBody)
	}
	h.write("issues.fail", "HTTP 503")
	if code := h.call("POST", "/v1/work/"+h.feature+"/bugs", BugFileRequest{IssueNumber: 12}, nil); code != 502 || !strings.Contains(h.lastBody, "HTTP 503") {
		t.Fatalf("GitHub down: %d %s", code, h.lastBody)
	}
}

func TestFilingABugIsValidated(t *testing.T) {
	h := newBugHarness(t)
	for name, req := range map[string]BugFileRequest{
		"neither":        {},
		"blank":          {Description: "   "},
		"both":           {Description: "x", IssueNumber: 12},
		"negative issue": {IssueNumber: -1},
		"too long":       {Description: strings.Repeat("a", maxBugText+1)},
	} {
		if code := h.call("POST", "/v1/work/"+h.feature+"/bugs", req, nil); code != 400 {
			t.Fatalf("%s: %d %s", name, code, h.lastBody)
		}
	}
	if code := h.call("POST", "/v1/work/nope/bugs", BugFileRequest{Description: "x"}, nil); code != 404 {
		t.Fatalf("an unknown commission: %d", code)
	}
	if code := h.call("GET", "/v1/work/nope/bugs", nil, nil); code != 404 {
		t.Fatalf("an unknown commission's bugs: %d", code)
	}
	if code := h.call("GET", "/v1/bugs?status=gone", nil, nil); code != 400 || !strings.Contains(h.lastBody, "open, fixing, awaiting_deploy, fixed, wont_fix or duplicate") {
		t.Fatalf("an unknown status: %d %s", code, h.lastBody)
	}
	for _, c := range []string{"gone", "Deployment", "user facing"} {
		if code := h.call("GET", "/v1/bugs?category="+url.QueryEscape(c), nil, nil); code != 400 || !strings.Contains(h.lastBody, "user_facing, deployment, data, security, performance or developer") {
			t.Fatalf("an unknown category %q: %d %s", c, code, h.lastBody)
		}
	}
}

func TestListingBugsFilters(t *testing.T) {
	h := newBugHarness(t)
	a := h.file(h.feature, BugFileRequest{Description: "first problem here"})
	b := h.file(h.work, BugFileRequest{Description: "second problem here"})
	h.want(200, "PATCH", "/v1/bugs/"+a.ID, BugPatchRequest{Status: ptr(store.BugWontFix)}, nil)
	ids := func(query string) string {
		var list BugList
		h.want(200, "GET", "/v1/bugs"+query, nil, &list)
		var out []string
		for _, x := range list.Bugs {
			out = append(out, x.ID)
		}
		return strings.Join(out, ",")
	}
	if got := ids(""); got != b.ID+","+a.ID && got != a.ID+","+b.ID {
		t.Fatalf("all = %s", got)
	}
	if got := ids("?status=open"); got != b.ID {
		t.Fatalf("open = %s", got)
	}
	if got := ids("?repo=" + h.repo + "&status=wont_fix"); got != a.ID {
		t.Fatalf("won't fix in the repo = %s", got)
	}
	if got := ids("?repo=elsewhere"); got != "" {
		t.Fatalf("another repo = %s", got)
	}
}

// The category filter keeps deployment bugs apart from the rest.
func TestListingBugsByCategory(t *testing.T) {
	h := newBugHarness(t)
	h.triageReplies(goodTriage)
	user := h.file(h.feature, BugFileRequest{Description: "The search page shows an error"})
	deploy := h.file(h.feature, BugFileRequest{Description: "The release workflow fails to sign"})
	h.want(200, "PATCH", "/v1/bugs/"+deploy.ID, BugPatchRequest{Category: ptr(store.CategoryDeployment)}, nil)
	ids := func(query string) string {
		var list BugList
		h.want(200, "GET", "/v1/bugs"+query, nil, &list)
		var out []string
		for _, x := range list.Bugs {
			out = append(out, x.ID)
		}
		return strings.Join(out, ",")
	}
	if got := ids("?category=deployment"); got != deploy.ID {
		t.Fatalf("deployment bugs = %s, want %s", got, deploy.ID)
	}
	if got := ids("?category=deployment&repo=" + h.repo + "&status=open"); got != deploy.ID {
		t.Fatalf("open deployment bugs of the repo = %s", got)
	}
	if got := ids("?category=user_facing"); got != user.ID {
		t.Fatalf("user-facing bugs = %s", got)
	}
	if got := ids("?category=security"); got != "" {
		t.Fatalf("security bugs = %s", got)
	}
}

func TestChangingABug(t *testing.T) {
	h := newBugHarness(t)
	h.triageReplies(goodTriage)
	b := h.file(h.feature, BugFileRequest{Description: "Search breaks on empty input"})
	other := h.file(h.feature, BugFileRequest{Description: "Search breaks again"})

	var got BugView
	h.want(200, "PATCH", "/v1/bugs/"+b.ID, BugPatchRequest{Severity: ptr(store.SeverityLow), Title: ptr("  Empty search errors  ")}, &got)
	if got.Severity != store.SeverityLow || got.SeveritySource != store.SetByOwner || got.SuggestedSeverity != store.SeverityHigh || got.Title != "Empty search errors" {
		t.Fatalf("after the owner's severity and title: %+v", got.Bug)
	}
	last := got.Events[len(got.Events)-1]
	if eventKinds(got) != "filed,triaged,severity_changed" || last.Data["from"] != "high" || last.Data["to"] != "low" {
		t.Fatalf("events = %+v", got.Events)
	}

	for name, req := range map[string]BugPatchRequest{
		"nothing":                 {},
		"empty title":             {Title: ptr(" ")},
		"title too long":          {Title: ptr(strings.Repeat("t", maxBugTitle+1))},
		"unknown severity":        {Severity: ptr("urgent")},
		"unknown status":          {Status: ptr("closed")},
		"fixed by hand":           {Status: ptr(store.BugFixed)},
		"duplicate of nothing":    {Status: ptr(store.BugDuplicate)},
		"duplicate of a stranger": {Status: ptr(store.BugDuplicate), DuplicateOf: ptr("nope")},
		"duplicate of itself":     {Status: ptr(store.BugDuplicate), DuplicateOf: ptr(b.ID)},
		"duplicate_of alone":      {DuplicateOf: ptr(other.ID)},
		"won't fix of a bug":      {Status: ptr(store.BugWontFix), DuplicateOf: ptr(other.ID)},
	} {
		if code := h.call("PATCH", "/v1/bugs/"+b.ID, req, nil); code != 400 {
			t.Fatalf("%s: %d %s", name, code, h.lastBody)
		}
	}
	if code := h.call("PATCH", "/v1/bugs/nope", BugPatchRequest{Title: ptr("x")}, nil); code != 404 {
		t.Fatalf("an unknown bug: %d", code)
	}
	if after := h.bug(b.ID); after.Status != store.BugOpen || len(after.Events) != 3 {
		t.Fatalf("a refused patch changed the bug: %+v", after)
	}

	h.want(200, "PATCH", "/v1/bugs/"+b.ID, BugPatchRequest{Status: ptr(store.BugDuplicate), DuplicateOf: ptr(other.ID)}, &got)
	if got.Status != store.BugDuplicate || got.DuplicateOf != other.ID || got.ClosedAt == nil || got.Events[len(got.Events)-1].Data["duplicate_of"] != other.ID {
		t.Fatalf("as a duplicate: %+v", got)
	}
	before := h.bug(b.ID)
	if code := h.call("PATCH", "/v1/bugs/"+b.ID, BugPatchRequest{Status: ptr(store.BugWontFix), Severity: ptr(store.SeverityCritical), Title: ptr("Lost")}, nil); code != 409 {
		t.Fatalf("ending an ended bug: %d %s", code, h.lastBody)
	}
	if after := h.bug(b.ID); after.Severity != store.SeverityLow || after.Title != "Empty search errors" || after.Status != store.BugDuplicate || len(after.Events) != len(before.Events) {
		t.Fatalf("a refused patch changed the bug: %+v", after)
	}
	h.want(200, "PATCH", "/v1/bugs/"+other.ID, BugPatchRequest{Status: ptr(store.BugWontFix)}, &got)
	if got.Status != store.BugWontFix || got.ClosedAt == nil {
		t.Fatalf("won't fix: %+v", got.Bug)
	}
}

func TestChangingABugsCategoryImpactAndArea(t *testing.T) {
	h := newBugHarness(t)
	h.triageReplies(goodTriage)
	b := h.file(h.feature, BugFileRequest{Description: "The release workflow fails to sign"})

	var got BugView
	h.want(200, "PATCH", "/v1/bugs/"+b.ID, BugPatchRequest{Category: ptr(store.CategoryDeployment), Impact: ptr(store.ImpactEveryone), Area: ptr("  Release \t  workflow ")}, &got)
	switch {
	case got.Category != store.CategoryDeployment || got.CategorySource != store.SetByOwner || got.SuggestedCategory != store.CategoryUserFacing:
		t.Fatalf("category = %+v", got.Bug)
	case got.Impact != store.ImpactEveryone || got.ImpactSource != store.SetByOwner || got.SuggestedImpact != store.ImpactSome:
		t.Fatalf("impact = %+v", got.Bug)
	case got.Area != "Release workflow" || got.AreaSource != store.SetByOwner || got.SuggestedArea != "Search page":
		t.Fatalf("area = %+v", got.Bug)
	case got.Severity != store.SeverityHigh || got.SeveritySource != store.SetByTriage:
		t.Fatalf("an unpatched severity changed: %+v", got.Bug)
	case eventKinds(got) != "filed,triaged,category_changed,impact_changed,area_changed":
		t.Fatalf("events = %s", eventKinds(got))
	}
	for i, want := range [][2]string{{"user_facing", "deployment"}, {"some", "everyone"}, {"Search page", "Release workflow"}} {
		e := got.Events[2+i]
		if e.Data["from"] != want[0] || e.Data["to"] != want[1] || e.FromStatus != store.BugOpen || e.ToStatus != store.BugOpen {
			t.Fatalf("event %s = %+v, want %s → %s", e.Kind, e, want[0], want[1])
		}
	}

	sixty := strings.Repeat("é", store.MaxBugArea)
	h.want(200, "PATCH", "/v1/bugs/"+b.ID, BugPatchRequest{Area: ptr(" " + sixty + " ")}, &got)
	if got.Area != sixty || eventKinds(got) != "filed,triaged,category_changed,impact_changed,area_changed,area_changed" {
		t.Fatalf("a %d-character area: %q, %s", store.MaxBugArea, got.Area, eventKinds(got))
	}

	for name, req := range map[string]BugPatchRequest{
		"unknown category":     {Category: ptr("frontend")},
		"capitalised category": {Category: ptr("Deployment")},
		"empty category":       {Category: ptr("")},
		"unknown impact":       {Impact: ptr("all")},
		"empty impact":         {Impact: ptr("")},
		"empty area":           {Area: ptr(" \t ")},
		"area too long":        {Area: ptr(sixty + "x")},
		"one bad of several":   {Category: ptr(store.CategoryData), Impact: ptr("many"), Title: ptr("Renamed")},
	} {
		if code := h.call("PATCH", "/v1/bugs/"+b.ID, req, nil); code != 400 {
			t.Fatalf("%s: %d %s", name, code, h.lastBody)
		}
	}
	for field, want := range map[string]string{
		"category": "category must be user_facing, deployment, data, security, performance or developer",
		"impact":   "impact must be one, some or everyone",
		"area":     "area is longer than 60 characters",
	} {
		req := map[string]any{field: "x" + sixty}
		if code := h.call("PATCH", "/v1/bugs/"+b.ID, req, nil); code != 400 || !strings.Contains(h.lastBody, want) {
			t.Fatalf("a bad %s: %d %s", field, code, h.lastBody)
		}
	}
	if code := h.call("PATCH", "/v1/bugs/"+b.ID, BugPatchRequest{}, nil); code != 400 || !strings.Contains(h.lastBody, "category, impact, area") {
		t.Fatalf("an empty patch: %d %s", code, h.lastBody)
	}
	if after := h.bug(b.ID); after.Category != store.CategoryDeployment || after.Impact != store.ImpactEveryone || after.Area != sixty || after.Title != got.Title || len(after.Events) != len(got.Events) {
		t.Fatalf("a refused patch changed the bug: %+v", after)
	}
}

// Triage records its suggestions but keeps what the owner set before it finished; what the owner left
// alone takes triage's value.
func TestTriageKeepsWhatTheOwnerSet(t *testing.T) {
	h := newBugHarness(t)
	h.triageReplies(goodTriage)
	desc := "The release workflow fails to sign"
	if _, err := h.srv.store.FileBug(store.Bug{ID: "owned", WorkID: h.feature, Repo: h.repo, Description: desc, Title: bugPlaceholder(desc),
		Severity: store.SeverityCritical, SeveritySource: store.SetByOwner, Category: store.CategoryDeployment, CategorySource: store.SetByOwner,
		Area: "Release workflow", AreaSource: store.SetByOwner}); err != nil {
		t.Fatal(err)
	}
	h.srv.retriagePending()
	got := h.triaged("owned")
	switch {
	case got.TriageState != store.TriageStateDone:
		t.Fatalf("triage = %+v", got.Bug)
	case got.Severity != store.SeverityCritical || got.SeveritySource != store.SetByOwner || got.SuggestedSeverity != store.SeverityHigh:
		t.Fatalf("severity = %+v", got.Bug)
	case got.Category != store.CategoryDeployment || got.CategorySource != store.SetByOwner || got.SuggestedCategory != store.CategoryUserFacing:
		t.Fatalf("category = %+v", got.Bug)
	case got.Area != "Release workflow" || got.AreaSource != store.SetByOwner || got.SuggestedArea != "Search page":
		t.Fatalf("area = %+v", got.Bug)
	case got.Impact != store.ImpactSome || got.ImpactSource != store.SetByTriage || got.SuggestedImpact != store.ImpactSome:
		t.Fatalf("the impact the owner left alone = %+v", got.Bug)
	}
}

// Triage's reply must spell the store's values, so what it suggests can be stored and patched.
func TestTriageListsMatchTheStore(t *testing.T) {
	for name, pair := range map[string][2][]string{
		"kinds":      {naming.TriageKinds, {store.BugFixErrand, store.BugFixCommission}},
		"severities": {naming.TriageSeverities, store.Severities},
		"categories": {naming.TriageCategories, store.Categories},
		"impacts":    {naming.TriageImpacts, store.Impacts},
	} {
		if !slices.Equal(pair[0], pair[1]) {
			t.Fatalf("triage's %s %v are not the store's %v", name, pair[0], pair[1])
		}
	}
	if naming.MaxRunes > store.MaxBugArea {
		t.Fatalf("triage's area can be %d characters, more than the %d a bug keeps", naming.MaxRunes, store.MaxBugArea)
	}
}

func TestReopeningCountsEachTime(t *testing.T) {
	h := newBugHarness(t)
	b := h.file(h.feature, BugFileRequest{Description: "Totals are off by one"})
	if code := h.call("POST", "/v1/bugs/"+b.ID+"/reopen", nil, nil); code != 409 {
		t.Fatalf("reopening an open bug: %d", code)
	}
	if code := h.call("POST", "/v1/bugs/nope/reopen", nil, nil); code != 404 {
		t.Fatalf("reopening an unknown bug: %d", code)
	}
	var got BugView
	for n := 1; n <= 2; n++ {
		h.want(200, "PATCH", "/v1/bugs/"+b.ID, BugPatchRequest{Status: ptr(store.BugWontFix)}, nil)
		h.want(200, "POST", "/v1/bugs/"+b.ID+"/reopen", nil, &got)
		if got.Status != store.BugOpen || got.ReopenCount != n || got.ClosedAt != nil {
			t.Fatalf("after reopen %d: %+v", n, got.Bug)
		}
	}
	if eventKinds(got) != "filed,triaged,wont_fix,reopened,wont_fix,reopened" {
		t.Fatalf("events = %s", eventKinds(got))
	}
	if es := h.bugEntries(h.feature); len(es) != 3 || es[2].Data["reopen_count"] != float64(2) {
		t.Fatalf("the commission's ledger = %+v", es)
	}
}

// startErrand starts a bug's fix as an errand and returns the bug and the fix session.
func (h *bugHarness) startErrand(bugID string) (BugView, sessions.Row) {
	h.t.Helper()
	var b BugView
	h.want(200, "POST", "/v1/bugs/"+bugID+"/start", BugStartRequest{As: store.BugFixErrand, Model: "sonnet"}, &b)
	row, err := h.srv.sess.Get(b.FixSessionID)
	if err != nil {
		h.t.Fatalf("the fix session: %v", err)
	}
	return b, row
}

func TestStartingAFixAsAnErrand(t *testing.T) {
	for name, open := range map[string]bool{"on a closed commission": false, "on an open commission": true} {
		t.Run(name, func(t *testing.T) {
			h := newBugHarness(t)
			feature := h.feature
			if open {
				feature = h.work
			}
			h.triageReplies(goodTriage)
			filed := h.file(feature, BugFileRequest{IssueNumber: 12})
			b, row := h.startErrand(filed.ID)
			switch {
			case b.Status != store.BugFixing || b.FixKind != store.BugFixErrand || b.FixWorkID != "" || b.FixingAt == nil:
				t.Fatalf("bug = %+v", b.Bug)
			case row.Role != sessions.RoleQuick || row.WorkID != feature || row.Model != "sonnet" || row.Name != "Fix: Export drops the last row":
				t.Fatalf("fix session = %+v", row)
			case eventKinds(b) != "filed,triaged,fix_started" || b.Events[2].Data["session_id"] != row.ID:
				t.Fatalf("events = %+v", b.Events)
			}
			for _, want := range []string{"Export drops the last row", "Exporting 10 rows gives 9.", "had this objective", "Fixes #12",
				"Severity: high.", "Category: user_facing.", "Impact (how far it reaches): some.", "Area: Search page."} {
				if !strings.Contains(row.Prompt, want) {
					t.Fatalf("the errand's prompt lacks %q:\n%s", want, row.Prompt)
				}
			}
			es := h.bugEntries(feature)
			if last := es[len(es)-1]; last.Data["event"] != store.BugEventFixStarted || last.Data["fix_session_id"] != row.ID {
				t.Fatalf("the commission's ledger = %+v", es)
			}
			if code := h.call("POST", "/v1/bugs/"+b.ID+"/start", BugStartRequest{As: store.BugFixErrand}, nil); code != 409 {
				t.Fatalf("starting a fixing bug's fix again: %d", code)
			}
		})
	}
}

func TestStartingAFixIsValidated(t *testing.T) {
	h := newBugHarness(t)
	b := h.file(h.feature, BugFileRequest{Description: "Totals are off by one"})
	for _, as := range []string{"", "job", "Errand"} {
		if code := h.call("POST", "/v1/bugs/"+b.ID+"/start", BugStartRequest{As: as}, nil); code != 400 {
			t.Fatalf("as %q: %d", as, code)
		}
	}
	if code := h.call("POST", "/v1/bugs/nope/start", BugStartRequest{As: store.BugFixErrand}, nil); code != 404 {
		t.Fatalf("an unknown bug: %d", code)
	}
	if got := h.bug(b.ID); got.Status != store.BugOpen || len(got.Events) != 2 {
		t.Fatalf("a refused start changed the bug: %+v", got)
	}
}

func TestStartingAFixAsACommission(t *testing.T) {
	for name, open := range map[string]bool{"on a closed commission": false, "on an open commission": true} {
		t.Run(name, func(t *testing.T) {
			h := newBugHarness(t)
			feature := h.feature
			if open {
				feature = h.work
			}
			filed := h.file(feature, BugFileRequest{Description: "Orders vanish after checkout on slow networks"})
			var b BugView
			h.want(200, "POST", "/v1/bugs/"+filed.ID+"/start", BugStartRequest{As: store.BugFixCommission}, &b)
			if b.Status != store.BugFixing || b.FixKind != store.BugFixCommission || b.FixWorkID == "" || b.FixSessionID != "" {
				t.Fatalf("bug = %+v", b.Bug)
			}
			fix := h.detail(b.FixWorkID)
			want := []string{"Orders vanish after checkout", "had this objective", "pull request: #"}
			if open {
				want = append(want, "#7 https://github.com/o/r/pull/7 (branch "+h.head+")")
			} else {
				want = append(want, "#3 https://github.com/o/r/pull/3")
			}
			for _, w := range want {
				if !strings.Contains(fix.Work.Objective, w) {
					t.Fatalf("the fix's objective lacks %q:\n%s", w, fix.Work.Objective)
				}
			}
			if fix.Work.Repo != h.repo || fix.Work.Closed || !strings.HasPrefix(fix.Work.Title, "Fix: ") {
				t.Fatalf("fix commission = %+v", fix.Work)
			}
			fromFeature := h.bugEntries(feature)
			if last := fromFeature[len(fromFeature)-1]; last.Data["fix_work_id"] != b.FixWorkID {
				t.Fatalf("the feature's ledger does not name the fix: %+v", fromFeature)
			}
			fromFix := h.bugEntries(b.FixWorkID)
			if len(fromFix) != 1 || fromFix[0].Data["bug_id"] != b.ID || fromFix[0].Data["fixes_work_id"] != feature {
				t.Fatalf("the fix's ledger does not name the bug: %+v", fromFix)
			}
		})
	}
}

// endErrandPR has the fix session's pull request #9 end in state (MERGED or CLOSED), as the session
// pull request poll sees it.
func (h *bugHarness) endErrandPR(row sessions.Row, state string) {
	h.t.Helper()
	sess, err := h.srv.store.GetSession(row.ID)
	if err != nil {
		h.t.Fatal(err)
	}
	pr := store.SessionPR{Number: 9, URL: "https://github.com/o/r/pull/9", State: state}
	if err := recap.RecordPR(h.srv.store, row.ID, github.PR{Number: 9, URL: pr.URL, State: state}); err != nil {
		h.t.Fatal(err)
	}
	h.srv.closeIfDone(sess, recap.Activity{PRs: []store.SessionPR{pr}, NewlyClosed: []int{9}})
}

func TestAnErrandsMergedPullRequestFixesTheBug(t *testing.T) {
	h := newBugHarness(t)
	b, row := h.startErrand(h.file(h.feature, BugFileRequest{Description: "Totals are off by one"}).ID)
	h.endErrandPR(row, "MERGED")
	got := h.bug(b.ID)
	switch {
	case got.Status != store.BugFixed || got.FixedAt == nil || got.ClosedAt == nil:
		t.Fatalf("bug = %+v", got.Bug)
	case got.FixPRNumber != 9 || got.FixPRURL != "https://github.com/o/r/pull/9" || got.FixSessionID != row.ID:
		t.Fatalf("fix pull request = %+v", got.Bug)
	case eventKinds(got) != "filed,triaged,fix_started,fixed" || got.Events[3].Data["pr_number"] != float64(9):
		t.Fatalf("events = %+v", got.Events)
	}
	if l := h.srv.sess.Liveness(row.ID); !l.Closed {
		t.Fatal("the fix session stayed open after its pull request merged")
	}
	es := h.bugEntries(h.feature)
	if last := es[len(es)-1]; last.Data["event"] != store.BugEventFixed {
		t.Fatalf("the commission's ledger = %+v", es)
	}
}

func TestAnErrandClosedWithoutMergingReopensTheBug(t *testing.T) {
	h := newBugHarness(t)
	b, row := h.startErrand(h.file(h.feature, BugFileRequest{Description: "Totals are off by one"}).ID)
	h.endErrandPR(row, "CLOSED")
	got := h.bug(b.ID)
	if got.Status != store.BugOpen || got.FixSessionID != "" || got.FixedAt != nil || got.FixPRNumber != 0 {
		t.Fatalf("bug = %+v", got.Bug)
	}
	last := got.Events[len(got.Events)-1]
	if last.Kind != store.BugEventFixAbandoned || last.Data["session_id"] != row.ID || last.ToStatus != store.BugOpen {
		t.Fatalf("events = %+v", got.Events)
	}
	// A new fix can start.
	if again, _ := h.startErrand(b.ID); again.Status != store.BugFixing || again.FixingAt == nil || !again.FixingAt.Equal(*b.FixingAt) {
		t.Fatalf("the second fix: %+v (first fix started %v)", again.Bug, b.FixingAt)
	}
}

func TestAnErrandClosedByHandAbandonsItsFix(t *testing.T) {
	h := newBugHarness(t)
	b, row := h.startErrand(h.file(h.feature, BugFileRequest{Description: "Totals are off by one"}).ID)
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/close", nil, nil)
	if got := h.bug(b.ID); got.Status != store.BugOpen || got.Events[len(got.Events)-1].Kind != store.BugEventFixAbandoned {
		t.Fatalf("bug = %+v", got)
	}
}

// A Mend run shares the commission's work id with a fix errand: its end settles nothing.
func TestAnotherSessionOfTheCommissionSettlesNothing(t *testing.T) {
	h := newBugHarness(t)
	b, _ := h.startErrand(h.file(h.work, BugFileRequest{Description: "Totals are off by one"}).ID)
	other := h.newSession("unrelated")
	h.want(200, "POST", "/v1/sessions/"+other.ID+"/close", nil, nil)
	if got := h.bug(b.ID); got.Status != store.BugFixing {
		t.Fatalf("another session's end settled the bug: %+v", got.Bug)
	}
}

// linkFix makes the harness's commission (pull request #7, pr_open) the fix of a bug of the feature.
func (h *bugHarness) linkFix() BugView {
	h.t.Helper()
	b := h.file(h.feature, BugFileRequest{Description: "Search is slow again"})
	if _, err := h.srv.store.UpdateBug(b.ID, func(x *store.Bug) ([]store.BugNote, error) {
		x.Status, x.FixKind, x.FixWorkID = store.BugFixing, store.BugFixCommission, h.work
		return []store.BugNote{{Kind: store.BugEventFixStarted, Data: map[string]any{"as": store.BugFixCommission, "work_id": h.work}}}, nil
	}); err != nil {
		h.t.Fatal(err)
	}
	return b
}

func TestAFixCommissionMergedFixesTheBug(t *testing.T) {
	h := newBugHarness(t)
	b := h.linkFix()
	h.setPR(fakePR{State: "OPEN", Draft: true, SHA: "aaa111", CI: "passing"})
	h.poll()
	if got := h.bug(b.ID); got.Status != store.BugFixing {
		t.Fatalf("an open pull request settled the bug: %+v", got.Bug)
	}
	h.setPR(fakePR{State: "MERGED", SHA: "aaa111", CI: "passing", Additions: 30, Deletions: 12})
	h.poll()
	got := h.bug(b.ID)
	if got.Status != store.BugFixed || got.FixPRNumber != 7 || got.FixPRURL != "https://github.com/o/r/pull/7" || got.FixedAt == nil || got.FixWorkID != h.work {
		t.Fatalf("bug = %+v", got.Bug)
	}
	if lines, err := h.srv.prLines(h.detail(h.work).Work, 7); err != nil || lines == nil || *lines != 42 {
		t.Fatalf("the merged pull request's size = %v (%v), want 42", lines, err)
	}
}

func TestAFixCommissionClosedWithoutMergingReopensTheBug(t *testing.T) {
	h := newBugHarness(t)
	b := h.linkFix()
	h.setPR(fakePR{State: "CLOSED", Draft: true, SHA: "aaa111", CI: "passing"})
	h.poll()
	got := h.bug(b.ID)
	if got.Status != store.BugOpen || got.FixWorkID != "" || got.Events[len(got.Events)-1].Kind != store.BugEventFixAbandoned {
		t.Fatalf("bug = %+v", got)
	}
	if es, _ := h.srv.store.EntriesOfKind(h.work, kindPRSize); len(es) != 0 {
		t.Fatalf("a pull request closed without merging got a size: %+v", es)
	}
}

func TestACancelledFixCommissionReopensTheBug(t *testing.T) {
	h := newBugHarness(t)
	filed := h.file(h.feature, BugFileRequest{Description: "Orders vanish after checkout"})
	var b BugView
	h.want(200, "POST", "/v1/bugs/"+filed.ID+"/start", BugStartRequest{As: store.BugFixCommission}, &b)
	h.want(200, "POST", "/v1/work/"+b.FixWorkID+"/cancel", nil, nil)
	got := h.bug(b.ID)
	last := got.Events[len(got.Events)-1]
	if got.Status != store.BugOpen || last.Kind != store.BugEventFixAbandoned || last.Data["work_id"] != b.FixWorkID {
		t.Fatalf("bug = %+v", got)
	}
}

func TestTheQualityReportEndpoint(t *testing.T) {
	h := newBugHarness(t)
	h.triageReplies(goodTriage)
	h.file(h.feature, BugFileRequest{Description: "Totals are off by one"})
	var rep struct {
		Counts struct {
			Found         int      `json:"found"`
			EscapeRatePct *float64 `json:"escape_rate_pct"`
		} `json:"counts"`
		Breakdowns []map[string]any `json:"breakdowns"`
	}
	h.want(200, "GET", "/v1/analytics/quality?period=week", nil, &rep)
	if rep.Counts.Found != 1 || len(rep.Breakdowns) == 0 {
		t.Fatalf("report = %+v", rep)
	}
	for _, q := range []string{"?period=decade", "?page=-1", "?page=x"} {
		if code := h.call("GET", "/v1/analytics/quality"+q, nil, nil); code != 400 {
			t.Fatalf("%s: %d", q, code)
		}
	}
}

func TestOnePatchChangesSeverityAndStatusTogether(t *testing.T) {
	h := newBugHarness(t)
	h.triageReplies(goodTriage)
	b := h.file(h.feature, BugFileRequest{Description: "Search breaks on empty input"})
	var got BugView
	h.want(200, "PATCH", "/v1/bugs/"+b.ID, BugPatchRequest{Severity: ptr(store.SeverityLow), Status: ptr(store.BugWontFix), Title: ptr("Not worth it")}, &got)
	if got.Severity != store.SeverityLow || got.SeveritySource != store.SetByOwner || got.Status != store.BugWontFix || got.Title != "Not worth it" {
		t.Fatalf("bug = %+v", got.Bug)
	}
	if eventKinds(got) != "filed,triaged,severity_changed,wont_fix" {
		t.Fatalf("events = %s", eventKinds(got))
	}
	sev, end := got.Events[2], got.Events[3]
	if sev.FromStatus != store.BugOpen || sev.ToStatus != store.BugOpen || sev.Data["from"] != "high" || sev.Data["to"] != "low" {
		t.Fatalf("severity event = %+v", sev)
	}
	if end.FromStatus != store.BugOpen || end.ToStatus != store.BugWontFix || !end.At.Equal(sev.At) {
		t.Fatalf("status event = %+v (written apart from %+v)", end, sev)
	}
}

func TestADuplicateCannotPointAtADuplicate(t *testing.T) {
	h := newBugHarness(t)
	a := h.file(h.feature, BugFileRequest{Description: "first report of it"})
	b := h.file(h.feature, BugFileRequest{Description: "second report of it"})
	c := h.file(h.feature, BugFileRequest{Description: "third report of it"})
	h.want(200, "PATCH", "/v1/bugs/"+a.ID, BugPatchRequest{Status: ptr(store.BugDuplicate), DuplicateOf: ptr(b.ID)}, nil)
	for _, from := range []BugView{b, c} { // B→A would close a cycle; C→A would start a chain
		code := h.call("PATCH", "/v1/bugs/"+from.ID, BugPatchRequest{Status: ptr(store.BugDuplicate), DuplicateOf: ptr(a.ID)}, nil)
		if code != 400 || !strings.Contains(h.lastBody, "a duplicate of "+b.ID) {
			t.Fatalf("%s as a duplicate of the duplicate %s: %d %s", from.ID, a.ID, code, h.lastBody)
		}
		if got := h.bug(from.ID); got.Status != store.BugOpen {
			t.Fatalf("a refused duplicate changed %s: %+v", from.ID, got.Bug)
		}
	}
	h.want(200, "PATCH", "/v1/bugs/"+c.ID, BugPatchRequest{Status: ptr(store.BugDuplicate), DuplicateOf: ptr(b.ID)}, nil)
}

// A ledger that cannot be read fails the filing before anything is written.
func TestFilingFailsWhenTheLedgerCannotBeRead(t *testing.T) {
	h := newHarness(t)
	if err := h.srv.store.SaveWork(store.Work{ID: "w", Title: "t", Repo: "o/r", Phase: work.PhaseMerged, Closed: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.srv.store.(*store.Store).DB.Exec(`ALTER TABLE work_entries RENAME TO work_entries_away`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = h.srv.store.(*store.Store).DB.Exec(`ALTER TABLE work_entries_away RENAME TO work_entries`)
	})
	if code := h.call("POST", "/v1/work/w/bugs", BugFileRequest{Description: "it breaks"}, nil); code != 500 || !strings.Contains(h.lastBody, "ledger") {
		t.Fatalf("filing with an unreadable ledger: %d %s", code, h.lastBody)
	}
	if bugs, err := h.srv.store.ListBugs(store.BugQuery{}); err != nil || len(bugs) != 0 {
		t.Fatalf("bugs = %+v, %v; want none written", bugs, err)
	}
}

// Quitting cuts a running triage short without writing anything: the bug stays pending, and starting
// its fix is allowed meanwhile.
func TestQuitLeavesATriageInProgressPending(t *testing.T) {
	h := newBugHarness(t)
	if err := os.WriteFile(filepath.Join(h.home, "triage.slow"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	b := h.fileNow(h.feature, BugFileRequest{Description: "Totals are off by one"})
	waitFor(t, "triage to ask the model", func() bool {
		raw, _ := os.ReadFile(filepath.Join(h.home, "triage.log"))
		return strings.Contains(string(raw), "Totals are off by one")
	})
	started, _ := h.startErrand(b.ID)
	if started.Status != store.BugFixing || started.TriageState != store.TriageStatePending {
		t.Fatalf("a fix while triage is pending: %+v", started.Bug)
	}
	stopped := make(chan struct{})
	go func() {
		h.srv.triages.stop()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(15 * time.Second):
		t.Fatal("stopping did not end the running triage")
	}
	got, err := h.srv.store.GetBug(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.TriageState != store.TriageStatePending || got.TriageFailed || got.TriageModel != "" {
		t.Fatalf("a triage cut short wrote a result: %+v", got)
	}
	if h.srv.triages.run(func(context.Context) { t.Error("a task ran after stop") }) {
		t.Fatal("a task started after stop")
	}
}

// When the daemon starts, a bug left pending is triaged once.
func TestStartingTheDaemonTriagesPendingBugs(t *testing.T) {
	h := newBugHarness(t)
	h.triageReplies(goodTriage)
	pending, err := h.srv.store.FileBug(store.Bug{ID: "left", WorkID: h.feature, Repo: h.repo, Description: "Totals are off by one", Title: bugPlaceholder("Totals are off by one")})
	if err != nil {
		t.Fatal(err)
	}
	done := h.file(h.feature, BugFileRequest{Description: "Already triaged"})
	h.srv.startBugTasks()
	got := h.triaged(pending.ID)
	if got.TriageState != store.TriageStateDone || got.Title != "Search fails on empty input" || eventKinds(got) != "filed,triaged" {
		t.Fatalf("the pending bug after start: %+v", got)
	}
	h.srv.triages.stop() // wait for the run to finish
	if again := h.bug(done.ID); len(again.Events) != len(done.Events) {
		t.Fatalf("a triaged bug was triaged again: %+v", again.Events)
	}
	raw, _ := os.ReadFile(filepath.Join(h.home, "triage.log"))
	if n := strings.Count(string(raw), "Totals are off by one"); n != 1 {
		t.Fatalf("the pending bug was triaged %d times", n)
	}
}
