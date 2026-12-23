//go:build integration

package work

import (
	"reflect"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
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
		if d.ConsultRights != 3 {
			t.Errorf("level %d: every preset leaves consult rights at the middle", l)
		}
		if d.CodeReview != MaxDial || d.TestLevel != MaxDial {
			t.Errorf("level %d: every preset has code review and testing at the strictest: %+v", l, d)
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
	d := Dials{Discovery: 5}
	p := PolicyFor(5, &d)
	if !p.Custom || p.Level != 5 || p.Name != "Balanced" || p.Dials.Discovery != 5 || p.Dials.Requirements != 3 {
		t.Fatalf("zeros take the preset's values: %+v", p)
	}
	if !reflect.DeepEqual(p.Gates, Resolve(5).Gates) {
		t.Fatal("discovery does not move the planner's gates")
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

// Code review and test level are always at the strictest: whatever is asked for them is replaced,
// asking for them alone is not fine-tuning, and they are not offered to the owner.
func TestQualityBarIsAlwaysTheStrictest(t *testing.T) {
	p := PolicyFor(5, &Dials{CodeReview: 1, TestLevel: 2})
	if p.Dials.CodeReview != 5 || p.Dials.TestLevel != 5 || p.Custom {
		t.Fatalf("code review 1 and testing 2 on Balanced: %+v", p.Dials)
	}
	if !reflect.DeepEqual(p, Resolve(5)) {
		t.Fatalf("asking only for the quality dials is the preset:\n%+v\n%+v", p, Resolve(5))
	}
	tuned := PolicyFor(2, &Dials{Discovery: 4, CodeReview: 3, TestLevel: 3})
	if !tuned.Custom || tuned.Dials.Discovery != 4 || tuned.Dials.CodeReview != 5 || tuned.Dials.TestLevel != 5 {
		t.Fatalf("another dial still fine-tunes: %+v", tuned.Dials)
	}
	if r := ResolveDials(Dials{1, 1, 1, 1, 1, 1, 1, 1}); r.Dials.CodeReview != 5 || r.Dials.TestLevel != 5 || r.Dials.Discovery != 1 {
		t.Fatalf("ResolveDials: %+v", r.Dials)
	}
	if err := (Dials{CodeReview: 9, TestLevel: -1}).ValidateAt(5); err != nil {
		t.Fatalf("values for code review and testing are ignored, not refused: %v", err)
	}
	if err := (Dials{Supervision: 6}).ValidateAt(5); err == nil || !strings.Contains(err.Error(), "supervision") {
		t.Fatalf("another dial out of range is refused: %v", err)
	}
	if bar := Resolve(1).QualityBarText(); !strings.Contains(bar, "Code review: very strict") || !strings.Contains(bar, "Testing: thorough") {
		t.Fatal(bar)
	}
	infos := DialInfos()
	if len(infos) != 6 {
		t.Fatalf("six dials are offered: %+v", infos)
	}
	for _, d := range infos {
		if IsQualityDial(d.ID) {
			t.Fatalf("%s is offered", d.ID)
		}
	}
	if got := TunableDialIDs(); !reflect.DeepEqual(got, []string{DialDiscovery, DialRequirements, DialPlannerFreedom, DialPlanDetail, DialSupervision, DialConsultRights}) {
		t.Fatalf("tunable ids: %v", got)
	}
	var x Dials
	if err := x.Set("nope", 2); err == nil || strings.Contains(err.Error(), "code_review") {
		t.Fatalf("an unknown dial lists only the dials that can be changed: %v", err)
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

// storedBar is w with a policy stored at the code review and test level given, as an item stored
// before they were pinned at the strictest still has.
func storedBar(w store.Work, codeReview, testLevel int) store.Work {
	p := Resolve(w.Autonomy)
	p.Dials.CodeReview, p.Dials.TestLevel = codeReview, testLevel
	w.PolicyJSON = p.Marshal()
	return w
}

func TestQualityBarInTheBuilderAndWorkerPrompts(t *testing.T) {
	w := store.Work{Title: "T", Objective: "o", Autonomy: 5, PolicyJSON: Resolve(5).Marshal()}
	plan := store.WorkPlan{Version: 1, Body: "the plan"}
	bp := BuilderPiece{ID: "a", Title: "A", Kind: "backend"}
	strict := w
	got := BuilderPrompt(strict, plan, bp)
	if !strings.Contains(got, "# Quality bar for this job") || !strings.Contains(got, "Testing: thorough") || !strings.Contains(got, "Code review: very strict") {
		t.Fatal(got)
	}
	if strings.Index(got, "# Quality bar for this job") > strings.Index(got, "# YOUR PIECE") {
		t.Fatal("the quality bar comes before the piece")
	}
	// A stored bar below the strictest (an item not raised yet) is what its section says.
	old := storedBar(w, 1, 3)
	std := BuilderPrompt(old, plan, bp)
	if std == got || !strings.Contains(std, "Testing: standard (the default)") || !strings.Contains(std, "Code review: essentials only") {
		t.Fatal("the section follows the stored test level and code review")
	}
	if strings.Replace(std, policyOf(old).QualityBarText()+"\n", "", 1) != strings.Replace(got, Resolve(5).QualityBarText()+"\n", "", 1) {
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
	for _, def := range dialDefs {
		if !strings.Contains(r, def.label+": 3") && !strings.Contains(r, def.label+": 4") && !strings.Contains(r, def.label+": 5") {
			t.Errorf("render lacks %s: %s", def.label, r)
		}
	}
	if !strings.Contains(r, "Code review: 5 (Very strict)") || !strings.Contains(r, "Testing: 5 (Thorough)") {
		t.Errorf("the planner sees the quality bar: %s", r)
	}
	if !strings.Contains(r, "acceptance criteria that match") {
		t.Error("the planner is told to match the test level")
	}
	c5 := Dials{ConsultRights: 5}
	if !strings.Contains(PolicyFor(5, &c5).Render(), "When a builder or reviewer consults you") {
		t.Error("non-default consult rights are spelled out")
	}
	if len(DialInfos()) != 6 || len(DialInfos()[0].Levels) != 5 {
		t.Fatal("six dials of five levels")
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

// No owner change moves the quality bar, so no builder is told of one: a planner dial reaches the
// manager only, and asking for code review or testing changes nothing.
func TestOwnerChangesNeverMoveTheQualityBar(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil})
	f.orch.Reconcile("w1")
	if f.piece(t, "a").SessionID == "" {
		t.Fatalf("a is built: %+v", f.statuses(t))
	}
	if _, err := f.svc.SetPolicy("w1", 5, &Dials{Discovery: 5}); err != nil {
		t.Fatal(err)
	}
	before, _ := f.st.EntriesOfKind("w1", KindAutonomy)
	if _, err := f.svc.SetPolicy("w1", 5, &Dials{Discovery: 5, CodeReview: 1, TestLevel: 2}); err != nil {
		t.Fatal(err)
	}
	after, _ := f.st.EntriesOfKind("w1", KindAutonomy)
	if len(after) != len(before) {
		t.Fatal("asking for code review or testing changes nothing")
	}
	if got := qualityBarDirectives(t, f.st); len(got) != 0 {
		t.Fatalf("no builder is told: %+v", got)
	}
	if d := policyOf(f.work(t)).Dials; d.CodeReview != 5 || d.TestLevel != 5 {
		t.Fatalf("%+v", d)
	}
}

// raiseFixture is w1 stored with code review and testing at the middle, as items were before the
// bar was pinned.
func raiseFixture(t *testing.T, f *orchFixture) {
	t.Helper()
	if _, err := f.st.UpdateWork("w1", func(x *store.Work) error { *x = storedBar(*x, 3, 3); return nil }); err != nil {
		t.Fatal(err)
	}
}

// Raising the bar on an open item rewrites its stored dials, records it once for the manager and
// tells each live builder once; a second raise changes nothing, and the next review reads the bar.
func TestRaiseQualityBarsReachesLiveBuildersOnce(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil}, pieceSpec{"b", 1, []string{"a"}})
	f.orch.Reconcile("w1")
	if f.piece(t, "a").SessionID == "" || f.piece(t, "b").SessionID != "" {
		t.Fatalf("a is built, b waits: %+v", f.statuses(t))
	}
	raiseFixture(t, f)
	f.svc.RaiseQualityBars()
	w := f.work(t)
	pol := policyOf(w)
	if pol.Dials.CodeReview != 5 || pol.Dials.TestLevel != 5 || pol.Custom || pol.Dials != PresetDials(5) || w.Autonomy != 5 {
		t.Fatalf("stored: %+v", pol)
	}
	es, _ := f.st.EntriesOfKind("w1", KindAutonomy)
	if len(es) != 1 || es[0].FromRole != RoleSystem || es[0].ToRole != RoleManager || es[0].Title != "Code review and testing set to the strictest" ||
		!strings.Contains(es[0].Body, "Testing: thorough") {
		t.Fatalf("one autonomy entry for the manager: %+v", es)
	}
	got := qualityBarDirectives(t, f.st)
	if len(got) != 1 || got[0].Data["piece"] != "a" || got[0].ToRole != RoleWorker ||
		!strings.Contains(got[0].Body, `code review from "Standard" to "Very strict"`) || !strings.Contains(got[0].Body, `testing from "Standard" to "Thorough"`) {
		t.Fatalf("one directive, to a's builder: %+v", got)
	}
	f.svc.RaiseQualityBars()
	if es, _ := f.st.EntriesOfKind("w1", KindAutonomy); len(es) != 1 {
		t.Fatalf("a second raise records nothing: %+v", es)
	}
	if n := len(qualityBarDirectives(t, f.st)); n != 1 {
		t.Fatalf("a second raise tells nobody: %d directives", n)
	}
	f.orch.Reconcile("w1")
	told := 0
	for _, s := range f.agents.sendsTo(f.piece(t, "a").SessionID) {
		if strings.Contains(s.text, "quality bar") {
			told++
		}
	}
	if told != 1 {
		t.Fatalf("a's builder is told once, got %d", told)
	}
	f.builder(t, "a", "report_done", map[string]any{"summary": "built a", "verification": "go test"})
	f.orch.Reconcile("w1")
	reqs, _ := f.st.EntriesOfKind("w1", KindReviewRequested)
	if len(reqs) == 0 || !strings.Contains(reqs[len(reqs)-1].Body, factory.ItemTestsRegress) || !strings.Contains(reqs[len(reqs)-1].Body, "Testing: thorough") {
		t.Fatalf("%+v", reqs)
	}
	if !hasItem(integrationItems(f.work(t)), factory.ItemTestsEdgeCases) {
		t.Fatal("the whole-change review follows the bar too")
	}
}

// A raise that failed partway is finished by the next one, without a second entry or directive:
// first when only the entry was written, then when only storing the policy failed.
func TestRaiseQualityBarsFinishesAPartialRun(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil})
	f.orch.Reconcile("w1")
	if f.piece(t, "a").SessionID == "" {
		t.Fatalf("a is built: %+v", f.statuses(t))
	}
	raiseFixture(t, f)
	if _, _, err := f.svc.appendEntry(f.work(t), store.WorkEntry{Kind: KindAutonomy, FromRole: RoleSystem, ToRole: RoleManager,
		Title: "Code review and testing set to the strictest", IdemKey: qualityBarRaiseKey("w1")}); err != nil {
		t.Fatal(err)
	}
	check := func(stage string) {
		t.Helper()
		if d := policyOf(f.work(t)).Dials; d.CodeReview != 5 || d.TestLevel != 5 {
			t.Fatalf("%s: stored %+v", stage, d)
		}
		if es, _ := f.st.EntriesOfKind("w1", KindAutonomy); len(es) != 1 {
			t.Fatalf("%s: one raise entry, got %+v", stage, es)
		}
		if got := qualityBarDirectives(t, f.st); len(got) != 1 || got[0].Data["piece"] != "a" {
			t.Fatalf("%s: one directive to a's builder, got %+v", stage, got)
		}
	}
	f.svc.RaiseQualityBars()
	check("entry written, policy not stored")
	f.svc.RaiseQualityBars()
	check("a second raise")
	raiseFixture(t, f) // as if storing the raised policy had failed after the entry and the directive
	f.svc.RaiseQualityBars()
	check("entry and directive written, policy not stored")
}

// A fine-tuned item keeps its other dials and stays fine-tuned; one that differed from its preset
// only in the quality dials is no longer fine-tuned.
func TestRaiseQualityBarsKeepsTheOtherDials(t *testing.T) {
	f := newOrch(t)
	if _, err := f.st.UpdateWork("w1", func(x *store.Work) error {
		p := PolicyFor(5, &Dials{Discovery: 1})
		p.Dials.CodeReview, p.Dials.TestLevel = 2, 5
		x.PolicyJSON = p.Marshal()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.svc.RaiseQualityBars()
	if pol := policyOf(f.work(t)); !pol.Custom || pol.Dials.Discovery != 1 || pol.Dials.CodeReview != 5 || pol.Dials.TestLevel != 5 {
		t.Fatalf("%+v", pol)
	}
	if _, err := f.st.UpdateWork("w1", func(x *store.Work) error {
		p := Resolve(5)
		p.Dials.CodeReview, p.Custom = 4, true
		x.PolicyJSON = p.Marshal()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.svc.RaiseQualityBars()
	if pol := policyOf(f.work(t)); pol.Custom || pol.Dials != PresetDials(5) {
		t.Fatalf("only the quality dials differed: %+v", pol)
	}
}

// A policy stored before the dials existed had the middle bar: it is raised, keeping its gates and
// texts. An item with no stored policy already resolves at the strictest and is left alone.
func TestRaiseQualityBarsOnOldStoredPolicies(t *testing.T) {
	f := newOrch(t)
	old := `{"level":5,"name":"Balanced","gates":{"approach":{"disposition":"decide"},"assumption":{"disposition":"decide"},` +
		`"handoff":{"disposition":"inform"},"plan_revision":{"disposition":"decide"},"scope":{"disposition":"ask"},"risky":{"disposition":"ask"}},` +
		`"discovery":"old discovery"}`
	if _, err := f.st.UpdateWork("w1", func(x *store.Work) error { x.PolicyJSON = old; return nil }); err != nil {
		t.Fatal(err)
	}
	f.svc.RaiseQualityBars()
	pol := policyOf(f.work(t))
	if pol.Dials != PresetDials(5) || pol.Custom || pol.Discovery != "old discovery" || pol.Disposition(ClassApproach) != Decide {
		t.Fatalf("raised, with its gates and texts: %+v", pol)
	}
	if es, _ := f.st.EntriesOfKind("w1", KindAutonomy); len(es) != 1 {
		t.Fatalf("recorded once: %+v", es)
	}
	if _, err := f.st.UpdateWork("w1", func(x *store.Work) error { x.PolicyJSON = ""; return nil }); err != nil {
		t.Fatal(err)
	}
	f.svc.RaiseQualityBars()
	if w := f.work(t); w.PolicyJSON != "" {
		t.Fatalf("nothing stored, nothing written: %s", w.PolicyJSON)
	}
	if es, _ := f.st.EntriesOfKind("w1", KindAutonomy); len(es) != 1 {
		t.Fatalf("nothing more recorded: %+v", es)
	}
}

// A closed or cancelled item keeps the bar it was built with.
func TestRaiseQualityBarsSkipsClosedItems(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		f := newOrch(t)
		raiseFixture(t, f)
		if _, err := f.svc.Finish("w1", cancel); err != nil {
			t.Fatal(err)
		}
		before := f.work(t).PolicyJSON
		autonomy, _ := f.st.EntriesOfKind("w1", KindAutonomy)
		f.svc.RaiseQualityBars()
		if f.work(t).PolicyJSON != before || policyOf(f.work(t)).Dials.CodeReview != 3 {
			t.Fatalf("cancel=%v: the stored bar is left alone", cancel)
		}
		if es, _ := f.st.EntriesOfKind("w1", KindAutonomy); len(es) != len(autonomy) {
			t.Fatalf("cancel=%v: nothing recorded: %+v", cancel, es)
		}
	}
}

// The Orchestrator raises the bar before its first sweep.
func TestRunRaisesQualityBarsAtStart(t *testing.T) {
	f := newOrch(t)
	raiseFixture(t, f)
	quit := make(chan struct{})
	done := make(chan struct{})
	go func() { defer close(done); f.orch.Run(quit) }()
	t.Cleanup(func() { close(quit); <-done; f.orch.Wait() })
	waitUntil(t, "the bar raised", func() bool { return policyOf(f.work(t)).Dials.CodeReview == 5 })
}

func hasItem(items []factory.ReviewItem, id string) bool {
	for _, it := range items {
		if it.ID == id {
			return true
		}
	}
	return false
}

func TestRaiseQualityBarsReachesTheSingleWorker(t *testing.T) {
	f := newOrch(t)
	wid := f.startedWork(t)
	if _, err := f.st.UpdateWork("w1", func(x *store.Work) error { *x = storedBar(*x, 3, 5); return nil }); err != nil {
		t.Fatal(err)
	}
	f.svc.RaiseQualityBars()
	got := qualityBarDirectives(t, f.st)
	if len(got) != 1 || got[0].Data["piece"] != nil || got[0].ToRole != RoleWorker || strings.Contains(got[0].Body, "testing from") {
		t.Fatalf("one directive to the worker, naming only what moved: %+v", got)
	}
	f.svc.RaiseQualityBars()
	if n := len(qualityBarDirectives(t, f.st)); n != 1 {
		t.Fatalf("a second raise tells nobody: %d", n)
	}
	f.orch.Reconcile("w1")
	told := false
	for _, s := range f.agents.sendsTo(wid) {
		told = told || strings.Contains(s.text, "Code review: very strict")
	}
	if !told {
		t.Fatal("the worker is told")
	}
}

// The middle of both quality dials (on an item stored before they were pinned) leaves the review
// items as the rubric makes them; the strictest, every new item's, adds the strict items.
func TestReviewItemsAtTheMiddleAreTheRubricItems(t *testing.T) {
	w := storedBar(store.Work{Autonomy: 5}, 3, 3)
	rub := RubricsOf(w)
	if got, want := integrationItems(w), append(factory.IntegrationReviewItemsOf(rub.Review), rub.LibraryItems()...); !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v\n%+v", got, want)
	}
	strict := store.Work{Autonomy: 5, PolicyJSON: Resolve(5).Marshal()}
	for _, id := range []string{factory.ItemTestsEdgeCases, factory.ItemTestsRegress} {
		if !hasItem(integrationItems(strict), id) {
			t.Errorf("the strictest bar adds %s", id)
		}
	}
	low := storedBar(w, 1, 1)
	if hasItem(integrationItems(low), "no_unrelated_changes") {
		t.Fatal("Q1 drops no_unrelated_changes from the whole-change review")
	}
}
