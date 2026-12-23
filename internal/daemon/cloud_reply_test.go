//go:build integration

package daemon

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/agents"
	"github.com/nickreck/guild/internal/cloud/wire"
	"github.com/nickreck/guild/internal/cloudsync"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/id"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
)

// cloudReply answers a command that asks for a reply through the daemon's own routes, as a
// command reaches this Mac.
func cloudReply(h *harness, kind, target, action, args string) (json.RawMessage, error) {
	h.t.Helper()
	return cloudLocal{s: h.srv}.Reply(cloudsync.Repo{Name: "app", Slug: "acme/app"},
		wire.Command{ID: id.New(), Kind: kind, TargetID: target, Action: action, Args: json.RawMessage(args)})
}

// routeAnswer is the JSON the route answers, as the Mac's own app reads it.
func routeAnswer(t *testing.T, h *harness, method, path string) json.RawMessage {
	t.Helper()
	h.want(http.StatusOK, method, path, nil, nil)
	return json.RawMessage(h.lastBody)
}

func sameAnswer(t *testing.T, a, b json.RawMessage) bool {
	t.Helper()
	var x, y any
	if err := json.Unmarshal(a, &x); err != nil {
		t.Fatalf("%s: %v", a, err)
	}
	if err := json.Unmarshal(b, &y); err != nil {
		t.Fatalf("%s: %v", b, err)
	}
	return reflect.DeepEqual(x, y)
}

// Each Analytics view replies with what the Mac's own tab reads from its route, the Explore question
// encoded as AgentKit's ExploreQuery encodes it.
func TestCloudAnalyticsReplyIsTheRoutesAnswer(t *testing.T) {
	h := newHarness(t)
	addCost(t, h, "s1", 2_500_000)
	saveSession(t, h, store.Session{ID: "s1", Name: "Fix it", Repo: "app", Tool: "claude", Status: "idle"})
	for _, c := range []struct {
		args, macPath string
	}{
		{`{"view":"overview","period":"week","page":1}`, "/v1/analytics?period=week&page=1"},
		{`{"view":"delivery","period":"month"}`, "/v1/analytics/delivery?period=month&page=0"},
		{`{"view":"quality","period":"quarter","page":2}`, "/v1/analytics/quality?period=quarter&page=2"},
		{`{"view":"business","period":"year"}`, "/v1/analytics/business?period=year&page=0"},
		{`{"view":"explore","period":"day"}`, "/v1/analytics/explore?dataset=activity&period=day&page=0"},
		{`{"view":"explore","period":"month","explore":{"dataset":"sessions","by":["repo","work"],"measures":["sessions"],
			"where":[{"dim":"repo","values":["app","site"]},{"dim":"work","values":["(none)"],"not":true}],"sort":"-sessions","limit":5,"facets":["work"]}}`,
			"/v1/analytics/explore?dataset=sessions&period=month&page=0&by=repo%2Cwork&measures=sessions&sort=-sessions&limit=5&facets=work" +
				"&where=repo%3Dapp%2Csite&where=work%21%3D%28none%29"},
		{`{"view":"schema"}`, "/v1/analytics/schema"},
		{`{"view":"questions"}`, "/v1/work/questions?limit=200"},
	} {
		got, err := cloudReply(h, wire.KindMachine, "this-mac", wire.ActionAnalyticsReport, c.args)
		if err != nil {
			t.Errorf("%s: %v", c.args, err)
			continue
		}
		if want := routeAnswer(t, h, http.MethodGet, c.macPath); !sameAnswer(t, got, want) {
			t.Errorf("%s replied\n%s\nwhere the Mac's %s reads\n%s", c.args, got, c.macPath, want)
		}
	}
}

// Only the Mac's Analytics routes are asked, with only the parameters a view takes.
func TestCloudAnalyticsAsksOnlyItsRoutes(t *testing.T) {
	for _, c := range []struct {
		args wire.AnalyticsReportArgs
		path string
	}{
		{wire.AnalyticsReportArgs{View: wire.ViewOverview, Period: wire.PeriodWeek, Page: 3}, "/v1/analytics?page=3&period=week"},
		{wire.AnalyticsReportArgs{View: wire.ViewSchema, Period: wire.PeriodWeek}, "/v1/analytics/schema"},
		{wire.AnalyticsReportArgs{View: wire.ViewQuestions, Period: wire.PeriodWeek}, "/v1/work/questions?limit=200"},
		{wire.AnalyticsReportArgs{View: wire.ViewExplore, Period: wire.PeriodDay}, "/v1/analytics/explore?page=0&period=day"},
	} {
		call, err := analyticsCall(c.args)
		if err != nil || call.method != http.MethodGet || call.path != c.path {
			t.Errorf("%+v: %+v %v, want GET %s", c.args, call, err, c.path)
		}
	}
	explore, err := analyticsCall(wire.AnalyticsReportArgs{View: wire.ViewExplore, Period: wire.PeriodDay, Explore: &wire.ExploreArgs{
		Where: []wire.ExploreClause{{Dim: "repo", Values: []string{"a&b=c"}}, {Dim: "tool", Values: []string{"x"}, Not: true}}}})
	if err != nil {
		t.Fatal(err)
	}
	q, err := url.ParseQuery(strings.TrimPrefix(explore.path, "/v1/analytics/explore?"))
	if err != nil || !reflect.DeepEqual(q["where"], []string{"repo=a&b=c", "tool!=x"}) || len(q) != 3 {
		t.Errorf("the explore query %v (%v) of %s", q, err, explore.path)
	}
	if _, err := analyticsCall(wire.AnalyticsReportArgs{View: "csv", Period: wire.PeriodDay}); err == nil {
		t.Error("an unknown view has a route")
	}
	if _, err := replyRoute(wire.Command{Action: wire.ActionWorkPause}); err == nil {
		t.Error("a command that asks for no reply has a reply route")
	}
	if _, err := replyRoute(wire.Command{Action: wire.ActionAnalyticsReport, Args: json.RawMessage(`{"view":1}`)}); err == nil {
		t.Error("arguments that do not decode have a reply route")
	}
}

// A route that fails is the reply's failure, with the route's reason; a refusal stays a refusal.
func TestCloudReplyOfAFailingRoute(t *testing.T) {
	h := newHarness(t)
	_, err := cloudReply(h, wire.KindMachine, "this-mac", wire.ActionAnalyticsReport, `{"view":"explore","period":"day","explore":{"dataset":"nothing"}}`)
	if err == nil || cloudsync.IsRejected(err) || !strings.Contains(err.Error(), "nothing") {
		t.Errorf("explore of an unknown dataset: %v", err)
	}
	if _, err := cloudReply(h, wire.KindSession, "ghost", wire.ActionSessionShipText, `{}`); err == nil || !strings.Contains(err.Error(), "session not found") {
		t.Errorf("ship_text of a session that is not here: %v", err)
	}
}

// ship_text replies with the Ship sheet's draft of the session's changes.
func TestCloudShipTextReplyIsTheDraft(t *testing.T) {
	h, _ := shortHarness(t)
	h.want(http.StatusOK, "POST", "/v1/repos", RepoAddRequest{Path: gitRepo(t)}, nil)
	var row sessions.Row
	h.want(http.StatusOK, "POST", "/v1/sessions", sessions.CreateRequest{Repo: "proj", Tool: "claude", Model: "opus", Prompt: "go", Name: "s"}, &row)
	if err := os.WriteFile(filepath.Join(row.Worktree, "new.txt"), []byte("n\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := cloudReply(h, wire.KindSession, row.ID, wire.ActionSessionShipText, `{}`)
	if err != nil {
		t.Fatalf("ship_text: %v", err)
	}
	if want := routeAnswer(t, h, http.MethodPost, "/v1/sessions/"+row.ID+"/ship/text"); !sameAnswer(t, got, want) {
		t.Errorf("ship_text replied %s, the Ship sheet reads %s", got, want)
	}
	var text struct {
		Title string `json:"title"`
	}
	if err := json.Unmarshal(got, &text); err != nil || text.Title == "" {
		t.Errorf("the draft %s: %v", got, err)
	}
}

// An analytics.report sent to the person's own Mac through the cloud is answered there, and the
// reply the cloud keeps for them is the route's answer.
func TestCloudAnalyticsReportThroughTheCloud(t *testing.T) {
	w := newCloudWorld(t)
	a := w.newCloudDaemon("alice")
	var machine string
	waitFor(t, "alice's Mac is bound", func() bool { machine = a.status().MachineID; return machine != "" })
	cmd := a.command(CloudCommandRequest{Repo: "acme/app", CommandPost: wire.CommandPost{Kind: wire.KindMachine, ID: machine,
		Action: wire.ActionAnalyticsReport, Args: json.RawMessage(`{"view":"schema"}`)}})
	if cmd.Status != wire.StatusDone {
		t.Fatalf("analytics.report: %+v", cmd)
	}
	var got wire.StoredReply
	w.cloud.Get("tok-alice", "/v1/me/records/reply/"+cmd.ID, &got)
	if got.Status != wire.ReplyOK || got.Kind != wire.ReplyAnalytics || got.MachineID != machine ||
		!sameAnswer(t, got.Body, routeAnswer(t, a.harness, http.MethodGet, "/v1/analytics/schema")) {
		t.Errorf("the reply %+v", got)
	}
}

// optionsHarness is a harness whose repo app has the branches main and feature.
func optionsHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	repo := gitRepo(t)
	git(t, repo, "branch", "feature")
	cfg, _ := h.srv.store.LoadConfig()
	cfg.Repos = []config.Repo{{Name: "app", Path: repo}}
	if err := h.srv.store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	return h
}

func machineOptionsOf(t *testing.T, raw json.RawMessage) CloudMachineOptions {
	t.Helper()
	var got CloudMachineOptions
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	return got
}

// machine.options replies with the choices of the Mac's new-errand wizard: the tools of its
// models, the models as GET /v1/models lists them, each tool's efforts and the repo's branches.
func TestCloudMachineOptionsReply(t *testing.T) {
	h := optionsHarness(t)
	raw, err := cloudReply(h, wire.KindMachine, "this-mac", wire.ActionMachineOptions, `{"repo":"Acme/App"}`)
	if err != nil {
		t.Fatalf("machine.options: %v", err)
	}
	got := machineOptionsOf(t, raw)
	var models ModelList
	if err := json.Unmarshal(routeAnswer(t, h, http.MethodGet, "/v1/models"), &models); err != nil {
		t.Fatal(err)
	}
	wantEfforts := map[string][]string{agents.Claude: agents.Efforts[agents.Claude], agents.Grok: agents.Efforts[agents.Grok]}
	if !slices.Equal(got.Tools, []string{agents.Claude, agents.Grok}) || !reflect.DeepEqual(got.Models, models.Models) ||
		!reflect.DeepEqual(got.Efforts, wantEfforts) {
		t.Errorf("the options %+v, models %+v", got, models.Models)
	}
	if !slices.Contains(got.Branches, "main") || !slices.Contains(got.Branches, "feature") {
		t.Errorf("the branches %v", got.Branches)
	}
	policy, err := json.Marshal(got.Policy)
	if err != nil {
		t.Fatal(err)
	}
	if route := routeAnswer(t, h, http.MethodGet, "/v1/work/policy"); !sameAnswer(t, policy, route) || len(got.Policy.Presets) == 0 ||
		len(got.Policy.Dials) == 0 {
		t.Errorf("the options' policy %s, GET /v1/work/policy %s", policy, route)
	}

	raw, err = cloudReply(h, wire.KindMachine, "this-mac", wire.ActionMachineOptions, `{}`)
	if got := machineOptionsOf(t, raw); err != nil || got.Branches != nil || len(got.Models) != len(models.Models) {
		t.Errorf("the options with no repo: %s %v", raw, err)
	}
}

// machine.options answers the branches of the command's own repo only, and of a repo this Mac has.
func TestCloudMachineOptionsRefusals(t *testing.T) {
	h := optionsHarness(t)
	if _, err := cloudReply(h, wire.KindMachine, "this-mac", wire.ActionMachineOptions, `{"repo":"acme/site"}`); err == nil {
		t.Error("the branches of another repo were answered")
	}
	if _, err := cloudReply(h, wire.KindMachine, "this-mac", wire.ActionMachineOptions, `{"repo":3}`); err == nil {
		t.Error("arguments that do not decode were answered")
	}
	cfg, _ := h.srv.store.LoadConfig()
	cfg.Repos = nil
	if err := h.srv.store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := cloudReply(h, wire.KindMachine, "this-mac", wire.ActionMachineOptions, `{"repo":"acme/app"}`); err == nil ||
		!strings.Contains(err.Error(), "repo not found") {
		t.Errorf("the branches of a repo this Mac does not have: %v", err)
	}
}

// A machine.options sent through the cloud gets its reply in the sender's personal space, with
// this Mac's folders scrubbed.
func TestCloudMachineOptionsThroughTheCloud(t *testing.T) {
	w := newCloudWorld(t)
	a := w.newCloudDaemon("alice")
	var machine string
	waitFor(t, "alice's Mac is bound", func() bool { machine = a.status().MachineID; return machine != "" })
	cmd := a.command(CloudCommandRequest{Repo: "acme/app", CommandPost: wire.CommandPost{Kind: wire.KindMachine, ID: machine,
		Action: wire.ActionMachineOptions, Args: json.RawMessage(`{"repo":"acme/app"}`)}})
	if cmd.Status != wire.StatusDone {
		t.Fatalf("machine.options: %+v", cmd)
	}
	var got wire.StoredReply
	w.cloud.Get("tok-alice", "/v1/me/records/reply/"+cmd.ID, &got)
	if got.Status != wire.ReplyOK || got.Kind != wire.ReplyMachineOptions || got.MachineID != machine {
		t.Fatalf("the reply %+v", got)
	}
	if opts := machineOptionsOf(t, got.Body); !slices.Contains(opts.Branches, "main") || len(opts.Tools) == 0 {
		t.Errorf("the options %+v", opts)
	}
	if strings.Contains(string(got.Body), a.home) {
		t.Errorf("the reply names this Mac's folders: %s", got.Body)
	}
}
