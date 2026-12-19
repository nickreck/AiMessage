package work

import (
	"reflect"
	"strings"
	"testing"

	"github.com/nickreck/aimessage/internal/factory"
	"github.com/nickreck/aimessage/internal/store"
)

// Every preset is its dial vector resolved: PolicyFor with the preset's own dials is Resolve, and
// not custom.
func TestEachPresetIsItsDialsResolved(t *testing.T) {
	for l := MinLevel; l <= MaxLevel; l++ {
		d := PresetDials(l)
		got := PolicyFor(l, &d)
		if want := Resolve(l); !reflect.DeepEqual(got, want) {
			t.Errorf("level %d:\n%+v\n%+v", l, got, want)
		}
		if got.Custom {
			t.Errorf("level %d: its own dials are not custom", l)
		}
		bare := ResolveDials(d)
		bare.Level, bare.Name = l, Resolve(l).Name
		if !reflect.DeepEqual(bare, Resolve(l)) {
			t.Errorf("level %d: ResolveDials of the preset vector differs", l)
		}
		if Resolve(l).Dials != d {
			t.Errorf("level %d carries dials %+v", l, Resolve(l).Dials)
		}
		if d.ConsultRights != 3 || d.CodeReview != 3 || d.TestLevel != 3 {
			t.Errorf("level %d: every preset leaves the newer dials at the middle", l)
		}
	}
	if PresetDials(8) == PresetDials(9) {
		t.Error("Very close and Strict are different vectors")
	}
}

// Risky always asks, whatever the dials.
func TestRiskyAlwaysAsksAtEveryDialSetting(t *testing.T) {
	for v := MinDial; v <= MaxDial; v++ {
		d := Dials{v, v, v, v, v, v, v, v}
		p := ResolveDials(d)
		if g := p.Gates[string(ClassRisky)]; g.Disposition != Ask || g.IfImportant != "" {
			t.Errorf("dials at %d: risky %+v", v, g)
		}
		if p.ConsultDispositionFor(ClassRisky, false) != Ask {
			t.Errorf("dials at %d: a consult about something risky is asked", v)
		}
		if len(p.Gates) != len(Classes) || len(p.ConsultGates) != len(Classes) {
			t.Errorf("dials at %d: %d gates, %d consult gates", v, len(p.Gates), len(p.ConsultGates))
		}
	}
}

func TestPolicyForFineTunes(t *testing.T) {
	d := Dials{TestLevel: 5}
	p := PolicyFor(5, &d)
	if !p.Custom || p.Level != 5 || p.Name != "Balanced" || p.Dials.TestLevel != 5 || p.Dials.Discovery != 3 {
		t.Fatalf("zeros take the preset's values: %+v", p)
	}
	if !reflect.DeepEqual(p.Gates, Resolve(5).Gates) {
		t.Fatal("the test level does not move the planner's gates")
	}
	f1 := Dials{PlannerFreedom: 1}
	if got := PolicyFor(9, &f1); got.Disposition(ClassApproach) != Decide || got.Disposition(ClassScope) != Inform || got.Disposition(ClassRisky) != Ask {
		t.Fatalf("planner freedom 1 on Strict: %+v", got.Gates)
	}
	if !strings.Contains(PolicyFor(5, &d).Render(), "fine-tuned") {
		t.Fatal("the planner is told the policy was fine-tuned")
	}
	if err := (Dials{1, 2, 3, 4, 5, 1, 2, 6}).Validate(); err == nil || !strings.Contains(err.Error(), "test_level") {
		t.Fatalf("out of range: %v", err)
	}
	var x Dials
	if err := x.Set("nope", 2); err == nil {
		t.Fatal("unknown dial")
	}
	if err := x.Set(DialCodeReview, 0); err == nil {
		t.Fatal("dial value 0")
	}
	if err := x.Set(DialCodeReview, 4); err != nil || x.CodeReview != 4 {
		t.Fatal(err)
	}
}

// A policy stored before the dials existed keeps its gates and texts and gets its level's dials.
func TestOldStoredPolicyWithoutDials(t *testing.T) {
	old := `{"level":2,"name":"Hands off","gates":{"approach":{"disposition":"decide"},"assumption":{"disposition":"decide"},` +
		`"handoff":{"disposition":"inform"},"plan_revision":{"disposition":"decide"},"scope":{"disposition":"ask"},"risky":{"disposition":"ask"}},` +
		`"discovery":"old discovery","questions":"old questions","plan_detail":"old detail","supervision":"old supervision"}`
	p := ParsePolicy(old, 7)
	if p.Level != 2 || p.Disposition(ClassPlanRevision) != Decide || p.Discovery != "old discovery" || p.Custom {
		t.Fatalf("the stored gates and texts stand: %+v", p)
	}
	if p.Dials != PresetDials(2) {
		t.Fatalf("dials of its level: %+v", p.Dials)
	}
	if len(p.ConsultGates) != 0 || p.ConsultDispositionFor(ClassPlanRevision, false) != Decide {
		t.Fatal("without consult gates, consults use the planner's own gates")
	}
	if !strings.Contains(p.Render(), "Job settings") {
		t.Fatal("the planner still sees the dials")
	}
	// A new policy round-trips with its dials.
	d := Dials{2, 3, 4, 5, 1, 2, 4, 5}
	np := PolicyFor(4, &d)
	if got := ParsePolicy(np.Marshal(), 1); !reflect.DeepEqual(got, np) {
		t.Fatalf("round trip:\n%+v\n%+v", got, np)
	}
}

// At consult rights 3 a builder's question is gated exactly as before the dial existed (by the
// planner's own gates); 1 and 5 are the documented ends.
func TestConsultRights(t *testing.T) {
	q := factory.DefaultQuestionRubric()
	noFacts := map[string]bool{}
	for _, id := range q.FactIDs() {
		noFacts[id] = false
	}
	for l := MinLevel; l <= MaxLevel; l++ {
		p := Resolve(l)
		w := store.Work{Autonomy: l, PolicyJSON: p.Marshal()}
		for _, c := range Classes {
			for _, imp := range []bool{false, true} {
				if got, want := p.ConsultDispositionFor(c, imp), p.DispositionFor(c, imp); got != want {
					t.Errorf("level %d %s important=%v: %s, want %s", l, c, imp, got, want)
				}
			}
			got := decideConsult(w, q, string(c), noFacts)
			want := Policy{Gates: p.Gates}.DispositionFor(Class(got.EffectiveClass), got.Important)
			if got.Disposition != string(want) {
				t.Errorf("level %d %s: decideConsult %s, want %s", l, c, got.Disposition, want)
			}
		}
	}
	c1, c5 := Dials{ConsultRights: 1}, Dials{ConsultRights: 5}
	p1, p5 := PolicyFor(9, &c1), PolicyFor(1, &c5)
	for _, c := range Classes {
		want1 := Decide
		if c == ClassRisky {
			want1 = Ask
		}
		if got := p1.ConsultDispositionFor(c, true); got != want1 {
			t.Errorf("C1 %s: %s", c, got)
		}
		if got := p5.ConsultDispositionFor(c, false); got != Ask {
			t.Errorf("C5 %s: %s", c, got)
		}
	}
	// Code applies the dial: on Strict with C1 an approach question is answered alone.
	w := store.Work{Autonomy: 9, PolicyJSON: p1.Marshal()}
	if g := decideConsult(w, q, string(ClassApproach), noFacts); g.Disposition != string(Decide) {
		t.Fatalf("%+v", g)
	}
	// On Free rein with C5 the same question goes to the owner, but a pure lookup does not.
	w = store.Work{Autonomy: 1, PolicyJSON: p5.Marshal()}
	if g := decideConsult(w, q, string(ClassApproach), noFacts); g.Disposition != string(Ask) {
		t.Fatalf("%+v", g)
	}
	if g := decideConsult(w, q, ClassNone, noFacts); g.Disposition != string(Decide) {
		t.Fatalf("%+v", g)
	}
	c2, c4 := Dials{ConsultRights: 2}, Dials{ConsultRights: 4}
	if p := PolicyFor(5, &c2); p.ConsultDispositionFor(ClassScope, false) != Ask || p.ConsultDispositionFor(ClassAssumption, true) != Inform {
		t.Errorf("C2: %+v", p.ConsultGates)
	}
	if p := PolicyFor(5, &c4); p.ConsultDispositionFor(ClassAssumption, false) != Ask || p.ConsultDispositionFor(ClassApproach, false) != Inform || p.ConsultDispositionFor(ClassHandoff, false) != Ask {
		t.Errorf("C4: %+v", p.ConsultGates)
	}
}

func withDials(w store.Work, d Dials) store.Work {
	p := PolicyFor(w.Autonomy, &d)
	w.PolicyJSON = p.Marshal()
	return w
}

func TestQualityBarInTheBuilderAndWorkerPrompts(t *testing.T) {
	w := store.Work{Title: "T", Objective: "o", Autonomy: 5, PolicyJSON: Resolve(5).Marshal()}
	plan := store.WorkPlan{Version: 1, Body: "the plan"}
	bp := BuilderPiece{ID: "a", Title: "A", Kind: "backend"}
	std := BuilderPrompt(w, plan, bp)
	if !strings.Contains(std, "# Quality bar for this job") || !strings.Contains(std, "Testing: standard (the default)") {
		t.Fatal(std)
	}
	if strings.Index(std, "# Quality bar for this job") > strings.Index(std, "# YOUR PIECE") {
		t.Fatal("the quality bar comes before the piece")
	}
	strict := withDials(w, Dials{TestLevel: 5, CodeReview: 1})
	got := BuilderPrompt(strict, plan, bp)
	if got == std || !strings.Contains(got, "Testing: thorough") || !strings.Contains(got, "Code review: essentials only") {
		t.Fatal("the section follows the test level and code review")
	}
	// Apart from the section, the prompt at the middle is what it was.
	if strings.Replace(std, Resolve(5).QualityBarText()+"\n", "", 1) != strings.Replace(got, PolicyFor(5, &Dials{TestLevel: 5, CodeReview: 1}).QualityBarText()+"\n", "", 1) {
		t.Fatal("only the quality bar section differs")
	}
	for name, text := range map[string]string{
		"bootstrap":        BuilderBootstrapPrompt(strict, plan, bp, "", "", ""),
		"worker":           WorkerPrompt(strict, plan),
		"worker bootstrap": WorkerBootstrapPrompt(strict, plan, nil, ""),
	} {
		if !strings.Contains(text, "Quality bar for this job") || !strings.Contains(text, "Testing: thorough") {
			t.Errorf("%s prompt lacks the quality bar: %s", name, text)
		}
	}
	rr := ReviewRequestText(ReviewRequest{Round: 1, Piece: bp, QualityBar: policyOf(strict).QualityBarText()})
	if !strings.Contains(rr, "Quality bar for this job") || !strings.Contains(rr, "Testing: thorough") {
		t.Fatal(rr)
	}
	if strings.Contains(ReviewRequestText(ReviewRequest{Round: 1, Piece: bp}), "Quality bar") {
		t.Fatal("no bar given, no section")
	}
}

func TestPlannerSeesEveryDial(t *testing.T) {
	r := Resolve(5).Render()
	for _, def := range DialInfos() {
		if !strings.Contains(r, def.Label+": 3") && !strings.Contains(r, def.Label+": 4") {
			t.Errorf("render lacks %s: %s", def.Label, r)
		}
	}
	if !strings.Contains(r, "acceptance criteria that match") {
		t.Error("the planner is told to match the test level")
	}
	c5 := Dials{ConsultRights: 5}
	if !strings.Contains(PolicyFor(5, &c5).Render(), "When a builder or reviewer consults you") {
		t.Error("non-default consult rights are spelled out")
	}
	if len(DialInfos()) != 8 || len(DialInfos()[0].Levels) != 5 {
		t.Fatal("eight dials of five levels")
	}
	for _, d := range DialInfos() {
		for _, l := range d.Levels {
			if l.Label == "" || l.Description == "" {
				t.Errorf("%s level %d is missing text", d.ID, l.Level)
			}
		}
	}
}

func qualityBarDirectives(t *testing.T, st *store.Store) []store.WorkEntry {
	t.Helper()
	es, err := st.EntriesOfKind("w1", KindDirective)
	if err != nil {
		t.Fatal(err)
	}
	var out []store.WorkEntry
	for _, e := range es {
		if b, _ := e.Data["quality_bar"].(bool); b {
			out = append(out, e)
		}
	}
	return out
}

// Changing the test level or code review tells each live builder once; a planner dial tells no
// builder; the next review round reads the new items.
func TestQualityBarChangeReachesLiveBuildersOnly(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil}, pieceSpec{"b", 1, []string{"a"}})
	f.orch.Reconcile("w1")
	if f.piece(t, "a").SessionID == "" || f.piece(t, "b").SessionID != "" {
		t.Fatalf("a is built, b waits: %+v", f.statuses(t))
	}
	// A planner dial alone: the manager is told, no builder is.
	if _, err := f.svc.SetPolicy("w1", 5, &Dials{Discovery: 5}); err != nil {
		t.Fatal(err)
	}
	if got := qualityBarDirectives(t, f.st); len(got) != 0 {
		t.Fatalf("a planner dial reaches no builder: %+v", got)
	}
	// The test level: exactly one directive, to a's builder.
	if _, err := f.svc.SetPolicy("w1", 5, &Dials{Discovery: 5, TestLevel: 5}); err != nil {
		t.Fatal(err)
	}
	got := qualityBarDirectives(t, f.st)
	if len(got) != 1 || got[0].Data["piece"] != "a" || got[0].ToRole != RoleWorker || !strings.Contains(got[0].Body, "Testing: thorough") {
		t.Fatalf("%+v", got)
	}
	// The same again changes nothing.
	if _, err := f.svc.SetPolicy("w1", 5, &Dials{Discovery: 5, TestLevel: 5}); err != nil {
		t.Fatal(err)
	}
	if n := len(qualityBarDirectives(t, f.st)); n != 1 {
		t.Fatalf("the same policy again: %d directives", n)
	}
	f.orch.Reconcile("w1")
	sa := f.piece(t, "a").SessionID
	told := 0
	for _, s := range f.agents.sendsTo(sa) {
		if strings.Contains(s.text, "quality bar") {
			told++
		}
	}
	if told != 1 {
		t.Fatalf("a's builder is told once, got %d", told)
	}
	// Back and forth: each change delivers once more.
	if _, err := f.svc.SetPolicy("w1", 5, nil); err != nil {
		t.Fatal(err)
	}
	if n := len(qualityBarDirectives(t, f.st)); n != 2 {
		t.Fatalf("back to the preset: %d directives", n)
	}
	if _, err := f.svc.SetPolicy("w1", 5, &Dials{TestLevel: 5}); err != nil {
		t.Fatal(err)
	}
	if n := len(qualityBarDirectives(t, f.st)); n != 3 {
		t.Fatalf("and again: %d directives", n)
	}
	// The review round reads the policy in force.
	f.builder(t, "a", "report_done", map[string]any{"summary": "built a", "verification": "go test"})
	f.orch.Reconcile("w1")
	reqs, _ := f.st.EntriesOfKind("w1", KindReviewRequested)
	if len(reqs) == 0 || !strings.Contains(reqs[len(reqs)-1].Body, factory.ItemTestsRegress) || !strings.Contains(reqs[len(reqs)-1].Body, "Testing: thorough") {
		t.Fatalf("%+v", reqs)
	}
	w, _ := f.st.GetWork("w1")
	if !hasItem(integrationItems(w), factory.ItemTestsEdgeCases) {
		t.Fatal("the whole-change review follows the bar too")
	}
}

func hasItem(items []factory.ReviewItem, id string) bool {
	for _, it := range items {
		if it.ID == id {
			return true
		}
	}
	return false
}

func TestQualityBarChangeReachesTheSingleWorker(t *testing.T) {
	f := newOrch(t)
	wid := f.startedWork(t)
	if _, err := f.svc.SetPolicy("w1", 0, &Dials{CodeReview: 4}); err != nil {
		t.Fatal(err)
	}
	w, _ := f.st.GetWork("w1")
	if w.Autonomy != 5 || !policyOf(w).Custom || policyOf(w).Dials.CodeReview != 4 {
		t.Fatalf("level 0 keeps the level: %+v", policyOf(w))
	}
	got := qualityBarDirectives(t, f.st)
	if len(got) != 1 || got[0].Data["piece"] != nil {
		t.Fatalf("%+v", got)
	}
	f.orch.Reconcile("w1")
	told := false
	for _, s := range f.agents.sendsTo(wid) {
		told = told || strings.Contains(s.text, "Code review: strict")
	}
	if !told {
		t.Fatal("the worker is told")
	}
	if _, err := f.svc.SetPolicy("w1", 5, &Dials{TestLevel: 6}); err == nil {
		t.Fatal("out of range")
	}
}

// The middle of both quality dials leaves the review items as the rubric makes them.
func TestReviewItemsAtTheMiddleAreTheRubricItems(t *testing.T) {
	w := store.Work{Autonomy: 5, PolicyJSON: Resolve(5).Marshal()}
	rub := RubricsOf(w)
	if got, want := integrationItems(w), append(factory.IntegrationReviewItemsOf(rub.Review), rub.LibraryItems()...); !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v\n%+v", got, want)
	}
	low := withDials(w, Dials{CodeReview: 1, TestLevel: 1})
	if hasItem(integrationItems(low), "no_unrelated_changes") {
		t.Fatal("Q1 drops no_unrelated_changes from the whole-change review")
	}
}
