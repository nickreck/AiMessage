//go:build integration

package daemon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/rubrics"
	"github.com/nickreck/guild/internal/store"
)

// legacyRubric writes an old rubric folder rubrics/<id>: RUBRIC.md (when markdown is set) and
// checks/<name>.py.
func legacyRubric(t *testing.T, id, markdown string, checks map[string]string) {
	t.Helper()
	dir := rubrics.LegacyDir(id)
	if err := os.MkdirAll(filepath.Join(dir, "checks"), 0o700); err != nil {
		t.Fatal(err)
	}
	if markdown != "" {
		if err := os.WriteFile(filepath.Join(dir, "RUBRIC.md"), []byte(markdown), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, script := range checks {
		if err := os.WriteFile(filepath.Join(dir, "checks", name+".py"), []byte(script), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// useFiles is every file of a use as "file=content", in order.
func useFiles(t *testing.T, use string) []string {
	t.Helper()
	files, err := rubrics.List(use)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range files {
		out = append(out, f.File+"="+f.Content)
	}
	return out
}

func backups(t *testing.T) []string {
	t.Helper()
	got, err := filepath.Glob(filepath.Join(rubrics.Dir(), ".backup-*"))
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// oldRubricSettings is a config with every setting the migration clears set, and the old folders.
func oldRubricSettings(t *testing.T, st store.API) config.Config {
	t.Helper()
	legacyRubric(t, "house-style", "Be kind.", map[string]string{"lint": "print(1)"})
	legacyRubric(t, "code-review", "Review well.", map[string]string{"vet": "print(2)"}) // an old id that is a use's name
	legacyRubric(t, "scripts-only", "", map[string]string{"a": "print(3)"})
	cfg, err := st.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	cfg.RubricLibrary = []config.RubricEntry{
		{ID: "house-style", Name: "House style", Projects: []string{"*"}},
		{ID: "code-review", Name: "Code review", Projects: []string{"app"}},
		{ID: "scripts-only", Name: "Scripts/only", Projects: []string{"*"}},
		{ID: "gone", Name: "Gone", Projects: []string{"*"}}, // its folder is missing
	}
	cfg.WorkRoutingGuide = "  Docs go to haiku.  "
	cfg.WorkGradingRubric = ptr(customGrading())
	cfg.WorkReviewRubric = []factory.ReviewItem{{ID: "safe", Question: "Is it safe?", Required: true, When: "danger >= 3"}}
	cfg.WorkQuestionRubric = ptr(customQuestions())
	cfg.WorkRoutingWeights = &factory.Weights{"danger": 2}
	if err := st.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	return cfg
}

var migratedCodeReview = []string{
	"Code review.md=Review well.",
	"Code review - vet.py=print(2)",
	"House style.md=Be kind.",
	"House style - lint.py=print(1)",
	"Scripts-only - a.py=print(3)",
}

func TestMigrateRubrics(t *testing.T) {
	h := newHarness(t)
	st := h.srv.store
	before := oldRubricSettings(t, st)
	if err := migrateRubrics(st); err != nil {
		t.Fatal(err)
	}
	if got := useFiles(t, rubrics.CodeReview); !reflect.DeepEqual(got, migratedCodeReview) {
		t.Fatalf("code-review files:\n%s", strings.Join(got, "\n"))
	}
	if got := useFiles(t, rubrics.Routing); !reflect.DeepEqual(got, []string{"Routing guide.md=Docs go to haiku.\n"}) {
		t.Fatalf("routing files: %v", got)
	}
	if got := useFiles(t, rubrics.Estimating); len(got) != 0 {
		t.Fatalf("estimating files: %v", got)
	}
	// The old code-review folder is no longer inside the use's folder.
	if exists(filepath.Join(rubrics.UseDir(rubrics.CodeReview), "RUBRIC.md")) || exists(filepath.Join(rubrics.UseDir(rubrics.CodeReview), "checks")) {
		t.Fatal("the old code-review rubric is mixed into the use's folder")
	}
	for _, id := range []string{"house-style", "scripts-only"} {
		if exists(rubrics.LegacyDir(id)) {
			t.Fatalf("the old folder %s is still in place", id)
		}
	}

	// The backup holds the old folders and the cleared settings.
	bk := backups(t)
	if len(bk) != 1 {
		t.Fatalf("backups: %v", bk)
	}
	for file, want := range map[string]string{"house-style/RUBRIC.md": "Be kind.", "house-style/checks/lint.py": "print(1)", "code-review/RUBRIC.md": "Review well.", "scripts-only/checks/a.py": "print(3)"} {
		if raw, err := os.ReadFile(filepath.Join(bk[0], file)); err != nil || string(raw) != want {
			t.Errorf("backup %s: %q %v", file, raw, err)
		}
	}
	raw, err := os.ReadFile(filepath.Join(bk[0], "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var saved migratedRubricSettings
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	if want := migratedRubricSettingsOf(before); !reflect.DeepEqual(saved, want) {
		t.Fatalf("settings.json:\n%s", raw)
	}
	for _, key := range []string{"rubric_library", "work_routing_guide", "work_grading_rubric", "work_review_rubric", "work_question_rubric", "work_routing_weights"} {
		if !strings.Contains(string(raw), `"`+key+`"`) {
			t.Errorf("settings.json lacks %s", key)
		}
	}

	// The settings are cleared: the shipped rubrics apply.
	cfg, _ := st.LoadConfig()
	if migratedRubricSettingsOf(cfg).due() || cfg.RubricLibrary != nil || cfg.WorkReviewRubric != nil {
		t.Fatalf("settings left: %+v", migratedRubricSettingsOf(cfg))
	}
	if cfg.Rubrics().Hash() != config.Default().Rubrics().Hash() {
		t.Fatal("the shipped rubrics must apply after the migration")
	}
	snap := rubricsFor(cfg, nil)
	if len(snap.Library) != 2 || len(snap.ReviewScripts) != 3 || len(snap.Guides) != 1 || snap.Guides[0].Name != "Routing guide" {
		t.Fatalf("a new work item records: %+v", snap)
	}

	// A second start does nothing.
	if err := migrateRubrics(st); err != nil {
		t.Fatal(err)
	}
	if got := useFiles(t, rubrics.CodeReview); !reflect.DeepEqual(got, migratedCodeReview) || len(backups(t)) != 1 {
		t.Fatalf("a second start changed the files: %v %v", got, backups(t))
	}
	// A rubric setting saved after the migration is kept by the next start.
	cfg.WorkQuestionRubric = ptr(customQuestions())
	if err := st.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if err := migrateRubrics(st); err != nil {
		t.Fatal(err)
	}
	if cfg, _ := st.LoadConfig(); cfg.WorkQuestionRubric == nil || len(backups(t)) != 1 {
		t.Fatal("a setting saved after the migration was cleared")
	}
}

// A failure partway undoes the migration and keeps the settings; the next start completes it,
// without duplicate files.
func TestMigrateRubricsRecoversFromAFailure(t *testing.T) {
	h := newHarness(t)
	st := h.srv.store
	before := oldRubricSettings(t, st)
	// The routing guide cannot be written: "routing" is a file, not a folder. The code-review files
	// are written before it.
	block := rubrics.UseDir(rubrics.Routing)
	if err := os.WriteFile(block, []byte("in the way"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := migrateRubrics(st); err == nil {
		t.Fatal("the migration must fail")
	}
	cfg, _ := st.LoadConfig()
	if !reflect.DeepEqual(migratedRubricSettingsOf(cfg), migratedRubricSettingsOf(before)) {
		t.Fatalf("a failed migration changed the settings: %+v", migratedRubricSettingsOf(cfg))
	}
	if _, done, _ := st.KVGet(rubricsMigratedKey); done {
		t.Fatal("a failed migration is recorded as done")
	}
	for file, want := range map[string]string{"house-style/RUBRIC.md": "Be kind.", "code-review/RUBRIC.md": "Review well.", "code-review/checks/vet.py": "print(2)", "scripts-only/checks/a.py": "print(3)"} {
		if raw, err := os.ReadFile(filepath.Join(rubrics.Dir(), file)); err != nil || string(raw) != want {
			t.Errorf("old folder %s not restored: %q %v", file, raw, err)
		}
	}
	if left := backups(t); len(left) != 0 {
		t.Fatalf("a failed migration left a backup: %v", left)
	}
	if exists(filepath.Join(rubrics.UseDir(rubrics.CodeReview), "House style.md")) {
		t.Fatal("a failed migration left its files")
	}

	if err := os.Remove(block); err != nil {
		t.Fatal(err)
	}
	if err := migrateRubrics(st); err != nil {
		t.Fatal(err)
	}
	if got := useFiles(t, rubrics.CodeReview); !reflect.DeepEqual(got, migratedCodeReview) {
		t.Fatalf("after the retry:\n%s", strings.Join(got, "\n"))
	}
	if got := useFiles(t, rubrics.Routing); len(got) != 1 {
		t.Fatalf("routing after the retry: %v", got)
	}
	if cfg, _ := st.LoadConfig(); migratedRubricSettingsOf(cfg).due() {
		t.Fatal("the retry did not clear the settings")
	}
}

// Only structured settings: they are backed up and cleared, and no file is written.
func TestMigrateRubricsStructuredOnly(t *testing.T) {
	h := newHarness(t)
	st := h.srv.store
	cfg, _ := st.LoadConfig()
	cfg.WorkRoutingWeights = &factory.Weights{factory.DefaultGrading().Categories[0].ID: 3}
	if err := st.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if err := migrateRubrics(st); err != nil {
		t.Fatal(err)
	}
	bk := backups(t)
	if len(bk) != 1 {
		t.Fatalf("backups: %v", bk)
	}
	entries, _ := os.ReadDir(bk[0])
	if len(entries) != 1 || entries[0].Name() != "settings.json" {
		t.Fatalf("backup: %v", entries)
	}
	all, _ := os.ReadDir(rubrics.Dir())
	var names []string
	for _, e := range all {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	if len(names) != 1 {
		t.Fatalf("files written: %v", names)
	}
	if cfg, _ := st.LoadConfig(); cfg.WorkRoutingWeights != nil {
		t.Fatal("weights not cleared")
	}
}

// With nothing to migrate it writes nothing, and records that it ran.
func TestMigrateRubricsNothingToDo(t *testing.T) {
	h := newHarness(t)
	st := h.srv.store
	if err := migrateRubrics(st); err != nil {
		t.Fatal(err)
	}
	if exists(rubrics.Dir()) {
		t.Fatal("nothing to migrate must write nothing")
	}
	if _, done, _ := st.KVGet(rubricsMigratedKey); !done {
		t.Fatal("not recorded")
	}
	// Settings saved after the first start are the owner's now.
	cfg, _ := st.LoadConfig()
	cfg.WorkRoutingGuide = "later"
	if err := st.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if err := migrateRubrics(st); err != nil {
		t.Fatal(err)
	}
	if exists(rubrics.Dir()) {
		t.Fatal("a second start migrated")
	}
}

// A failed migration at start is told to the owner through GET /v1/rubrics while the daemon keeps
// serving; a start where it worked tells nothing.
func TestRubricsMigrationErrorReachesTheAPI(t *testing.T) {
	h := newHarness(t)
	oldRubricSettings(t, h.srv.store)
	block := rubrics.UseDir(rubrics.Routing)
	if err := os.WriteFile(block, []byte("in the way"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.srv.migrateRubricFiles()
	if err := os.Remove(block); err != nil { // so the listing itself can read every use
		t.Fatal(err)
	}
	var list RubricUseList
	h.want(200, "GET", "/v1/rubrics", nil, &list)
	if !strings.HasPrefix(list.MigrationError, "Your old rubrics could not be moved into files: ") ||
		!strings.HasSuffix(list.MigrationError, ". They are unchanged and Guild tries again at the next start.") ||
		!strings.Contains(list.MigrationError, "routing/Routing guide.md") || strings.Contains(list.MigrationError, "\n") {
		t.Fatalf("migration_error: %q", list.MigrationError)
	}
	if len(list.Uses) != 3 {
		t.Fatalf("the uses are still listed: %+v", list)
	}

	h.srv.migrateRubricFiles() // the next start
	var after RubricUseList
	h.want(200, "GET", "/v1/rubrics", nil, &after)
	if after.MigrationError != "" || strings.Contains(h.lastBody, "migration_error") {
		t.Fatalf("a start that worked must say nothing: %s", h.lastBody)
	}
	if len(after.Uses[0].Files) != len(migratedCodeReview) {
		t.Fatalf("the retry did not migrate: %+v", after.Uses[0].Files)
	}
}
