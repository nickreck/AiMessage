//go:build integration

package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/work"
)

// modelChanges are the commission's model_changed ledger entries, oldest first.
func (w *workHarness) modelChanges(id string) []store.WorkEntry {
	var out []store.WorkEntry
	for _, e := range w.entriesOf(id) {
		if e.Kind == work.KindModelChanged {
			out = append(out, e)
		}
	}
	return out
}

// waitLaunch waits until a launch of a read-only agent was started with all of the given words.
func (w *workHarness) waitLaunch(what string, words ...string) {
	w.t.Helper()
	waitFor(w.t, what, func() bool {
		for _, l := range w.roLaunches() {
			all := true
			for _, word := range words {
				all = all && strings.Contains(l, word)
			}
			if all {
				return true
			}
		}
		return false
	})
}

func TestPlannerSwitchesModelOnItsOwnConversation(t *testing.T) {
	w := newWorkHarness(t)
	id, mgr := w.handOff(1)
	before, err := w.srv.sess.Get(mgr)
	if err != nil || before.ProviderSession == "" || before.Model == "sonnet" {
		t.Fatalf("a planner on another model with a conversation: %+v %v", before.Session, err)
	}

	// Claude has saved the planner's own transcript by now; without one a relaunch starts over.
	transcripts := filepath.Join(w.home, ".claude", "projects", "x")
	if err := os.MkdirAll(transcripts, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(transcripts, before.ProviderSession+".jsonl"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var out sessions.Row
	w.want(200, "POST", "/v1/sessions/"+mgr+"/model", ChangeModelRequest{Model: "sonnet"}, &out)
	if out.Model != "sonnet" || out.Tool != "claude" || out.ProviderSession != before.ProviderSession || out.Role != sessions.RoleManager {
		t.Fatalf("the planner keeps its conversation on the new model: %+v", out.Session)
	}
	w.waitLaunch("the planner relaunched on sonnet and resumed", "--model sonnet", "--resume "+before.ProviderSession)

	changes := w.modelChanges(id)
	if len(changes) != 1 {
		t.Fatalf("one model_changed entry: %+v", changes)
	}
	e := changes[0]
	if e.FromRole != work.RoleSystem || e.ToRole != work.RoleOwner || e.Title != "The planner now runs on sonnet (was "+before.Model+")" ||
		e.Data["session"] != mgr || e.Data["role"] != work.RoleManager || e.Data["from"] != before.Model || e.Data["to"] != "sonnet" {
		t.Fatalf("%+v", e)
	}

	// A second switch is its own entry, and the first one stays.
	w.want(200, "POST", "/v1/sessions/"+mgr+"/model", ChangeModelRequest{Model: "haiku"}, &out)
	if out.Model != "haiku" || out.ProviderSession != before.ProviderSession {
		t.Fatalf("%+v", out.Session)
	}
	changes = w.modelChanges(id)
	if len(changes) != 2 || changes[1].Data["from"] != "sonnet" || changes[1].Data["to"] != "haiku" || changes[0].Data["to"] != "sonnet" {
		t.Fatalf("two entries, in order: %+v", changes)
	}
	// Analytics keeps reading the model the planner started on.
	started := 0
	for _, e := range w.entriesOf(id) {
		if e.Kind == work.KindSessionStarted && e.Data["role"] == work.RoleManager && e.Data["model"] == before.Model {
			started++
		}
	}
	if started != 1 {
		t.Fatalf("session_started is left as it was: %d", started)
	}
}

func TestPlannerCannotSwitchToAnotherTool(t *testing.T) {
	w := newWorkHarness(t)
	id, mgr := w.handOff(1)
	before, _ := w.srv.sess.Get(mgr)
	chat := w.srv.sess.Liveness(mgr).ChatID
	if chat == "" {
		t.Fatal("the planner has a running conversation")
	}
	for _, req := range []ChangeModelRequest{
		{Model: "grok-4"},
		{Model: "grok-4", Tool: "grok"},
		{Model: "grok-4", Tool: "grok", Confirm: true, Summary: "carry on"},
	} {
		w.want(409, "POST", "/v1/sessions/"+mgr+"/model", req, nil)
	}
	after, _ := w.srv.sess.Get(mgr)
	if after.Model != before.Model || after.Tool != before.Tool || after.ProviderSession != before.ProviderSession {
		t.Fatalf("the planner is unchanged: %+v", after.Session)
	}
	if got := w.modelChanges(id); len(got) != 0 {
		t.Fatalf("no ledger entry for a refused switch: %+v", got)
	}
	if got := w.srv.sess.Liveness(mgr).ChatID; got != chat {
		t.Fatalf("no relaunch: the conversation %q is now %q", chat, got)
	}
}

func TestPlannerOfAClosedCommissionCannotSwitchModel(t *testing.T) {
	w := newWorkHarness(t)
	id, mgr := w.handOff(1)
	w.want(200, "POST", "/v1/work/"+id+"/cancel", nil, nil)
	chat := w.srv.sess.Liveness(mgr).ChatID
	var e struct {
		Error string `json:"error"`
	}
	w.want(409, "POST", "/v1/sessions/"+mgr+"/model", ChangeModelRequest{Model: "sonnet"}, &e)
	if !strings.Contains(e.Error, "commission is closed") {
		t.Fatalf("the reason is plain: %q", e.Error)
	}
	if got := w.modelChanges(id); len(got) != 0 {
		t.Fatalf("no ledger entry: %+v", got)
	}
	if got := w.srv.sess.Liveness(mgr).ChatID; got != chat {
		t.Fatalf("no relaunch: the conversation %q is now %q", chat, got)
	}
}

func TestPlannerClosedByHandCannotSwitchModel(t *testing.T) {
	w := newWorkHarness(t)
	id, mgr := w.handOff(1)
	w.want(200, "POST", "/v1/sessions/"+mgr+"/close", nil, nil)
	chat := w.srv.sess.Liveness(mgr).ChatID
	var e struct {
		Error string `json:"error"`
	}
	w.want(409, "POST", "/v1/sessions/"+mgr+"/model", ChangeModelRequest{Model: "sonnet"}, &e)
	if !strings.Contains(e.Error, "planner was closed") {
		t.Fatalf("the reason is plain: %q", e.Error)
	}
	if got := w.modelChanges(id); len(got) != 0 {
		t.Fatalf("no ledger entry: %+v", got)
	}
	if got := w.srv.sess.Liveness(mgr).ChatID; got != chat {
		t.Fatalf("no relaunch: the conversation %q is now %q", chat, got)
	}
}

func TestSwitchingTheModelOfAnUnknownSessionIsStillABadRequest(t *testing.T) {
	w := newWorkHarness(t)
	w.want(400, "POST", "/v1/sessions/nope/model", ChangeModelRequest{Model: "sonnet"}, nil)
}

func TestReviewerCannotSwitchModel(t *testing.T) {
	w := newBuildersHarness(t)
	id, _ := w.buildersGraph()
	a := w.waitPiece(id, "a", "building")
	w.commitBuilder(t, a, "pkg/a/a.txt", "a\n")
	w.mustTool(a.Session, "report_done", map[string]any{"summary": "built a"}, "")
	rev := w.waitReviewer(id, "a")
	before, _ := w.srv.sess.Get(rev.ReviewerSession)
	w.want(409, "POST", "/v1/sessions/"+rev.ReviewerSession+"/model", ChangeModelRequest{Model: "haiku"}, nil)
	w.want(409, "POST", "/v1/sessions/"+a.Session+"/model", ChangeModelRequest{Model: "haiku"}, nil)
	after, _ := w.srv.sess.Get(rev.ReviewerSession)
	if after.Model != before.Model || after.ProviderSession != before.ProviderSession {
		t.Fatalf("the reviewer is unchanged: %+v", after.Session)
	}
	if got := w.modelChanges(id); len(got) != 0 {
		t.Fatalf("no ledger entry: %+v", got)
	}
}

// A session that cannot be read because the store fails is the daemon's error (500), not a bad
// request: only a session that does not exist is the caller's.
func TestChangingModelWhenTheStoreFailsIsAServerError(t *testing.T) {
	h := newHarness(t)
	if err := h.srv.store.Close(); err != nil { // closed again by the harness's cleanup, which tolerates it
		t.Fatal(err)
	}
	var e struct {
		Error string `json:"error"`
	}
	h.want(500, "POST", "/v1/sessions/some-session/model", ChangeModelRequest{Model: "sonnet"}, &e)
	if e.Error == "" {
		t.Fatal("the reply says why")
	}
}
