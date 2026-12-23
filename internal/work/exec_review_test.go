//go:build integration

package work

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/pricing"
	"github.com/nickreck/guild/internal/store"
)

// missingAvail is an Availability where the models in missing are not installed.
type missingAvail struct{ missing map[string]bool }

func (missingAvail) Tool(string) string        { return "claude" }
func (a missingAvail) Installed(m string) bool { return !a.missing[m] }
func (missingAvail) RateLimited(string) bool   { return false }
func envMissing(models ...string) RoutingEnv {
	env := newTestEnv(factory.Budget{})
	a := missingAvail{missing: map[string]bool{}}
	for _, m := range models {
		a.missing[m] = true
	}
	env.Avail = a
	return env
}

// editPiece changes piece id of the stored graph of version 1.
func (f *orchFixture) editPiece(t *testing.T, id string, edit func(p *factory.Piece)) {
	t.Helper()
	g, ok, err := f.st.GetGraph("w1", 1)
	if err != nil || !ok {
		t.Fatalf("graph: %v %v", ok, err)
	}
	var graph factory.Graph
	if err := json.Unmarshal([]byte(g.GraphJSON), &graph); err != nil {
		t.Fatal(err)
	}
	for i := range graph.Pieces {
		if graph.Pieces[i].ID == id {
			edit(&graph.Pieces[i])
		}
	}
	raw, _ := json.Marshal(graph)
	if err := f.st.SetGraphJSON("w1", 1, string(raw)); err != nil {
		t.Fatal(err)
	}
}

// startReviewerOf builds piece id, reports it done and reconciles until its reviewer starts; it
// returns the reviewer's spec and its review_started entry.
func (f *orchFixture) startReviewerOf(t *testing.T, id string) (ReviewerSpec, store.WorkEntry) {
	t.Helper()
	f.orch.Reconcile("w1")
	f.builder(t, id, "report_done", map[string]any{"summary": "built " + id, "verification": "go test ./..."})
	f.orch.Reconcile("w1")
	specs := f.agents.reviewerSpecs()
	started := f.entriesOfKind(KindReviewStarted)
	if len(specs) != 1 || len(started) != 1 {
		t.Fatalf("one reviewer: %+v %+v", specs, started)
	}
	return specs[0], started[0]
}

func TestPieceReviewerModel(t *testing.T) {
	cases := []struct {
		name     string
		edit     func(p *factory.Piece)
		env      RoutingEnv
		model    string
		by       string
		reason   string
		bodyPart string
	}{
		{"the setting", func(*factory.Piece) {}, newTestEnv(factory.Budget{}), "sonnet", factory.ReviewerBySetting, "the built-in reviewer",
			"A reviewer (sonnet) started on piece a: the built-in reviewer."},
		{"the master", func(p *factory.Piece) { p.ReviewerModel = "opus" }, newTestEnv(factory.Budget{}), "opus", factory.ReviewerByMaster, "the master chose it",
			"A reviewer (opus) started on piece a: the master chose it."},
		{"a routing script beats the master", func(p *factory.Piece) {
			p.ReviewerModel = "opus"
			p.ScriptRoute.Reviewer, p.ScriptRoute.ReviewerScript = "haiku", "pick-models"
		}, newTestEnv(factory.Budget{}), "haiku", factory.ReviewerByScript, "your routing script pick-models chose it",
			"A reviewer (haiku) started on piece a: your routing script pick-models chose it."},
		{"not installed falls back to the setting", func(p *factory.Piece) { p.ReviewerModel = "opus" }, envMissing("opus"), "sonnet", factory.ReviewerByFallback,
			"opus was not available, so the built-in reviewer was used", "A reviewer (sonnet) started on piece a: opus was not available, so the built-in reviewer was used."},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newOrch(t)
			f.graphWork(t, pieceSpec{"a", 2, nil})
			f.editPiece(t, "a", c.edit)
			f.setEnv(c.env)
			spec, started := f.startReviewerOf(t, "a")
			if spec.Model != c.model || spec.Effort != "medium" {
				t.Fatalf("the reviewer runs on %s/%s, want %s/medium", spec.Model, spec.Effort, c.model)
			}
			if started.Data["model"] != c.model || started.Data["effort"] != "medium" || started.Data["model_by"] != c.by || started.Data["model_reason"] != c.reason ||
				started.Data["piece"] != "a" || started.Data["session"] != spec.SessionID || started.Body != c.bodyPart {
				t.Fatalf("the reviewer entry: %+v %q", started.Data, started.Body)
			}
			gv, err := f.svc.Graph("w1")
			if err != nil || gv == nil {
				t.Fatal(err)
			}
			if r := gv.Pieces[0].Reviewer; r == nil || r.Model != c.model || r.By != c.by || r.Reason != c.reason {
				t.Fatalf("the graph view shows the reviewer: %+v", gv.Pieces[0].Reviewer)
			}
		})
	}
}

// A model with no price is not used for a reviewer either.
func TestPieceReviewerModelWithoutAPriceFallsBack(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 3, nil})
	f.editPiece(t, "a", func(p *factory.Piece) { p.ReviewerModel = "opus" })
	env := newTestEnv(factory.Budget{})
	env.Prices = onlyPriced{"sonnet": true}
	f.setEnv(env)
	spec, started := f.startReviewerOf(t, "a")
	if spec.Model != "sonnet" || started.Data["model_by"] != factory.ReviewerByFallback || !strings.Contains(started.Body, "no price is known for opus, so the built-in reviewer was used") {
		t.Fatalf("%+v %+v %q", spec, started.Data, started.Body)
	}
}

// onlyPriced prices the listed models as the catalog does and no others.
type onlyPriced map[string]bool

func (p onlyPriced) Cost(model string, u pricing.UsageBreakdown, n int64) (int64, bool) {
	if !p[model] {
		return 0, false
	}
	return factory.CatalogPrices{}.Cost(model, u, n)
}

// The reviewer of the whole change runs on the setting whatever the pieces chose.
func TestWholeChangeReviewerUsesTheSetting(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 2, nil}, pieceSpec{"b", 2, []string{"a"}})
	f.editPiece(t, "a", func(p *factory.Piece) {
		p.ReviewerModel = "opus"
		p.ScriptRoute = &factory.ScriptRoute{Reviewer: "haiku", ReviewerScript: "pick"}
	})
	w, _ := f.st.GetWork("w1")
	gx, _ := f.svc.ExecGraph(w)
	choice, effort := f.orch.reviewerChoice(w, gx, reviewTarget{integration: true})
	if choice != factory.ReviewerSetting("sonnet") || effort != "medium" {
		t.Fatalf("%+v %s", choice, effort)
	}
	if piece, _ := f.orch.reviewerChoice(w, gx, reviewTarget{piece: "a"}); piece.Model != "haiku" {
		t.Fatalf("the piece's own reviewer is the script's: %+v", piece)
	}
}

// SessionModel is the model the fake created a reviewer session with; "" for any other session.
func (f *fakeAgents) SessionModel(id string) string {
	for _, s := range f.reviewerSpecs() {
		if s.SessionID == id {
			return s.Model
		}
	}
	return ""
}

// When what is installed and priced cannot be read, a chosen reviewer model cannot be checked: the
// reviewer runs on the setting and the entry says why. With nothing chosen it is just the setting.
func TestPieceReviewerModelThatCannotBeChecked(t *testing.T) {
	for name, chosen := range map[string]string{"opus chosen": "opus", "nothing chosen": ""} {
		t.Run(name, func(t *testing.T) {
			f := newOrch(t)
			f.graphWork(t, pieceSpec{"a", 2, nil})
			f.editPiece(t, "a", func(p *factory.Piece) { p.ReviewerModel = chosen })
			f.orch.Reconcile("w1")
			f.builder(t, "a", "report_done", map[string]any{"summary": "built a", "verification": "go test ./..."})
			f.svc.Routing = nil // routing is not available: nothing can be checked
			f.orch.Reconcile("w1")
			started := f.entriesOfKind(KindReviewStarted)
			if len(started) != 1 {
				t.Fatalf("one reviewer: %+v", started)
			}
			want := factory.ReviewerSetting("sonnet")
			if chosen != "" {
				want = factory.ReviewerUnchecked("sonnet")
			}
			if d := started[0].Data; d["model"] != "sonnet" || d["model_by"] != want.By || d["model_reason"] != want.Reason {
				t.Fatalf("%+v, want %+v", d, want)
			}
		})
	}
}

// A reviewer whose piece is not in the graph that runs (or with no graph) gets the setting, as a
// fallback that says so.
func TestReviewerOfAPieceMissingFromTheGraph(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 2, nil})
	w, _ := f.st.GetWork("w1")
	gx, _ := f.svc.ExecGraph(w)
	for name, g := range map[string]*ExecGraph{"missing piece": gx, "no graph": nil} {
		if c, effort := f.orch.reviewerChoice(w, g, reviewTarget{piece: "ghost"}); c != factory.ReviewerUnchecked("sonnet") || effort != "medium" {
			t.Errorf("%s: %+v %s", name, c, effort)
		}
	}
}

// A reviewer that was created but not recorded before the daemon stopped is recorded with the model
// its session runs on. The reason of the choice is kept when it still names that model; when what is
// available changed in between, the entry says it was recorded after a restart.
func TestReviewerRecordedAfterARestart(t *testing.T) {
	cases := []struct {
		name string
		env  RoutingEnv
		want factory.ReviewerChoice
	}{
		{"availability unchanged", newTestEnv(factory.Budget{}), factory.ReviewerChoice{Model: "opus", By: factory.ReviewerByMaster, Reason: "the master chose it"}},
		{"opus gone since the launch", envMissing("opus"), factory.ReviewerRecovered("opus")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newOrch(t)
			f.graphWork(t, pieceSpec{"a", 2, nil})
			f.editPiece(t, "a", func(p *factory.Piece) { p.ReviewerModel = "opus" })
			f.orch.Reconcile("w1")
			f.builder(t, "a", "report_done", map[string]any{"summary": "built a", "verification": "go test ./..."})
			// The reviewer was claimed and created on opus, then the daemon stopped before recording it.
			if _, won, err := f.svc.ClaimReviewer("w1", "a", "rv1"); err != nil || !won {
				t.Fatalf("claim: %v %v", won, err)
			}
			if _, err := f.agents.StartReviewer(f.work(t), ReviewerSpec{Piece: "a", SessionID: "rv1", Model: "opus", Effort: "medium"}); err != nil {
				t.Fatal(err)
			}
			if n := len(f.entriesOfKind(KindReviewStarted)); n != 0 {
				t.Fatalf("not recorded yet: %d", n)
			}
			f.setEnv(c.env)
			f.orch.Reconcile("w1")
			started := f.entriesOfKind(KindReviewStarted)
			if len(started) != 1 || started[0].Data["session"] != "rv1" {
				t.Fatalf("recorded once: %+v", started)
			}
			if d := started[0].Data; d["model"] != c.want.Model || d["model_by"] != c.want.By || d["model_reason"] != c.want.Reason {
				t.Fatalf("%+v, want %+v", d, c.want)
			}
			if specs := f.agents.reviewerSpecs(); len(specs) != 1 {
				t.Fatalf("the live session is kept, not started again: %+v", specs)
			}
		})
	}
}

// A routing script can name the reviewer's effort as well as its model.
func TestPieceReviewerEffortFromAScript(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 2, nil})
	f.editPiece(t, "a", func(p *factory.Piece) {
		p.ScriptRoute.Reviewer, p.ScriptRoute.ReviewerEffort, p.ScriptRoute.ReviewerScript = "opus", "high", "pick-models"
	})
	spec, started := f.startReviewerOf(t, "a")
	if spec.Model != "opus" || spec.Effort != "high" || started.Data["effort"] != "high" {
		t.Fatalf("%+v %+v", spec, started.Data)
	}
}
