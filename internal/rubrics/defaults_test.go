package rubrics

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/nickreck/guild/internal/factory"
)

// shipped is an empty GUILD_HOME where the rubrics that ship with Guild apply.
func shipped(t *testing.T) {
	t.Helper()
	home(t)
	t.Setenv(NoDefaultsEnv, "")
}

func TestShippedRubricsAreEveryUsesFiles(t *testing.T) {
	shipped(t)
	counts := map[string]int{}
	for _, u := range Uses() {
		files, err := Defaults(u.ID)
		if err != nil {
			t.Fatal(err)
		}
		counts[u.ID] = len(files)
		for _, f := range files {
			if f.Content == "" || f.ModifiedAt.IsZero() == false {
				t.Fatalf("%s/%s: %+v", u.ID, f.File, f)
			}
		}
	}
	if counts[CodeReview] != 10 || counts[Estimating] != 3 || counts[Routing] != 2 {
		t.Fatalf("shipped files per use: %v", counts)
	}
	t.Setenv(NoDefaultsEnv, "1")
	if files, _ := Defaults(CodeReview); len(files) != 0 {
		t.Fatal("NoDefaultsEnv must ship nothing")
	}
}

func TestEffectiveListsOwnAndShippedFiles(t *testing.T) {
	shipped(t)
	own, _ := Defaults(CodeReview)
	writeRaw(t, CodeReview, "Go hygiene.md", "My own take.") // replaces the shipped file of that name
	files, err := Effective(CodeReview)
	if err != nil {
		t.Fatal(err)
	}
	var mine, theirs int
	for _, f := range files {
		switch {
		case f.File == "Go hygiene.md" && !f.Default && f.Content == "My own take.":
			mine++
		case f.File == "Go hygiene.md":
			theirs++
		}
	}
	if mine != 1 || theirs != 0 {
		t.Fatalf("own %d shipped %d: %v", mine, theirs, names(files))
	}
	if len(files) < len(own) {
		t.Fatalf("the shipped files not replaced must stay: %d of %d", len(files), len(own))
	}
	for _, f := range files {
		if f.File != "Go hygiene.md" && !f.Default {
			t.Fatalf("%s is not marked as shipped", f.File)
		}
	}
}

func TestSwitchingRubricsOnAndOff(t *testing.T) {
	shipped(t)
	writeRaw(t, CodeReview, "House style.md", "Small functions.")
	if err := SetEnabled(CodeReview, "House style.md", false); err != nil {
		t.Fatal(err)
	}
	if err := SetEnabled(CodeReview, "gofmt.py", false); err != nil {
		t.Fatal(err)
	}
	if err := SetEnabled(CodeReview, "nope.md", false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("%v", err)
	}
	if err := SetEnabled("grading", "x.md", false); !errors.Is(err, ErrUnknownUse) {
		t.Fatalf("%v", err)
	}
	files, _ := Effective(CodeReview)
	off := map[string]bool{}
	for _, f := range files {
		if f.Disabled {
			off[f.File] = true
		}
	}
	if len(off) != 2 || !off["House style.md"] || !off["gofmt.py"] {
		t.Fatalf("switched off: %v", off)
	}
	// A work item records only what is on.
	r := factory.DefaultRubrics()
	if err := AddTo(&r); err != nil {
		t.Fatal(err)
	}
	for _, d := range r.Library {
		if d.Name == "House style" {
			t.Fatal("a rubric that is off was recorded")
		}
	}
	for _, c := range r.ReviewScripts {
		if c.Name == "gofmt" {
			t.Fatal("a script that is off was recorded")
		}
	}
	if len(r.ReviewScripts) != 3 || len(r.Library) != 6 || len(r.EstimatingScripts) != 2 || len(r.RoutingScripts) != 1 || len(r.Estimating) != 1 || len(r.Guides) != 1 {
		t.Fatalf("recorded %d docs, %d scripts; estimating %d/%d routing %d/%d", len(r.Library), len(r.ReviewScripts), len(r.Estimating), len(r.EstimatingScripts), len(r.Guides), len(r.RoutingScripts))
	}
	if err := SetEnabled(CodeReview, "gofmt.py", true); err != nil {
		t.Fatal(err)
	}
	files, _ = Effective(CodeReview)
	for _, f := range files {
		if f.File == "gofmt.py" && f.Disabled {
			t.Fatal("switching it back on did not work")
		}
	}
}

func TestShippedRubricsCannotBeChangedOrRemoved(t *testing.T) {
	shipped(t)
	if _, err := Save(CodeReview, "gofmt.py", "", "print(1)"); !errors.Is(err, ErrDefault) {
		t.Fatalf("save: %v", err)
	}
	if err := Remove(CodeReview, "Go hygiene.md"); !errors.Is(err, ErrDefault) {
		t.Fatalf("remove: %v", err)
	}
	if _, err := Save(CodeReview, "missing.md", "", "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("%v", err)
	}
	// A file of the same name of the owner's own replaces it, and removing that brings it back.
	if _, err := Create(CodeReview, "Go hygiene.md", "Mine."); err != nil {
		t.Fatal(err)
	}
	if err := Remove(CodeReview, "Go hygiene.md"); err != nil {
		t.Fatal(err)
	}
	files, _ := Effective(CodeReview)
	for _, f := range files {
		if f.File == "Go hygiene.md" && !f.Default {
			t.Fatal("the shipped file did not come back")
		}
	}
}

func TestRenamingAFileKeepsItSwitchedOff(t *testing.T) {
	shipped(t)
	if _, err := Create(CodeReview, "Tone.md", "Kind."); err != nil {
		t.Fatal(err)
	}
	if err := SetEnabled(CodeReview, "Tone.md", false); err != nil {
		t.Fatal(err)
	}
	f, err := Save(CodeReview, "Tone.md", "Voice.md", "Kind.")
	if err != nil || !f.Disabled {
		t.Fatalf("%+v %v", f, err)
	}
	if err := Remove(CodeReview, "Voice.md"); err != nil {
		t.Fatal(err)
	}
	if got := disabledSet(); got[key(CodeReview, "Voice.md")] || got[key(CodeReview, "Tone.md")] {
		t.Fatalf("stale marks: %v", got)
	}
}

// The routing script that ships picks a builder with an effort for every piece it can, and never a
// weaker model than it wants.
func TestShippedRoutingScriptPicksBuildersWithEfforts(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not installed")
	}
	shipped(t)
	files, _ := Defaults(Routing)
	script, ok := find(files, "balanced routing.py")
	if !ok {
		t.Fatal("the routing script does not ship")
	}
	path := filepath.Join(t.TempDir(), "route.py")
	if err := os.WriteFile(path, []byte(script.Content), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(models []string, pieces ...map[string]any) map[string]map[string]string {
		in, _ := json.Marshal(map[string]any{"repo": "", "models": models, "pieces": pieces})
		cmd := exec.Command(py, "-I", path)
		cmd.Stdin = bytes.NewReader(in)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%v: %s %s", err, out, err.(*exec.ExitError).Stderr)
		}
		var got map[string]map[string]string
		if err := json.Unmarshal(out, &got); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return got
	}
	piece := func(id, kind string, grade, tier int, scope []string, facts ...string) map[string]any {
		return map[string]any{"id": id, "kind": kind, "scope": scope, "grade": grade, "tier": tier, "facts": append([]string{}, facts...)}
	}
	all := []string{"haiku", "sonnet", "opus", "fable"}
	got := run(all,
		piece("plain", "backend", 3, 3, []string{"a.go"}),
		piece("docs", "docs", 1, 1, []string{"docs/a.md"}),
		piece("auth", "backend", 2, 2, []string{"a.go"}, "touches_auth_or_permissions"),
		piece("hard", "backend", 5, 5, []string{"a.go"}, "no_precedent"))
	want := map[string]map[string]string{
		"plain": {"builder": "sonnet", "effort": "medium", "reviewer": "sonnet"},
		"docs":  {"builder": "haiku", "effort": "low", "reviewer": "sonnet"},
		"auth":  {"builder": "opus", "effort": "medium", "reviewer": "opus"},
		"hard":  {"builder": "fable", "effort": "medium", "reviewer": "fable"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
	// Without fable the hardest work goes to opus; with only haiku, work that wants more is left
	// for the owner to decide.
	if got := run([]string{"haiku", "sonnet", "opus"}, piece("hard", "backend", 5, 5, []string{"a.go"}, "no_precedent")); got["hard"]["builder"] != "opus" {
		t.Fatalf("%v", got)
	}
	if got := run([]string{"haiku"}, piece("plain", "backend", 3, 3, []string{"a.go"})); len(got) != 0 {
		t.Fatalf("a weaker model is never used: %v", got)
	}
}
