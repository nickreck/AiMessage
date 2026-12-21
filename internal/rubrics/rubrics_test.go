package rubrics

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/factory"
)

// home is an empty GUILD_HOME with no shipped rubrics, so a test sees only the files it writes.
func home(t *testing.T) {
	t.Helper()
	t.Setenv("GUILD_HOME", t.TempDir())
	t.Setenv(NoDefaultsEnv, "1")
}

func names(files []File) []string {
	var out []string
	for _, f := range files {
		out = append(out, f.File)
	}
	return out
}

func writeRaw(t *testing.T, use, file, content string) {
	t.Helper()
	if err := os.MkdirAll(UseDir(use), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(UseDir(use), file), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestUses(t *testing.T) {
	var ids []string
	for _, u := range Uses() {
		ids = append(ids, u.ID+"="+u.Title)
	}
	if got := strings.Join(ids, ","); got != "code-review=Code review,estimating=Estimating cost and time,routing=Picking builders and reviewers" {
		t.Fatal(got)
	}
	if _, ok := LookupUse("grading"); ok {
		t.Fatal("unknown use found")
	}
}

func TestParseFileAndNames(t *testing.T) {
	for file, want := range map[string]struct {
		name string
		kind Kind
	}{
		"Tone.md":           {"Tone", Markdown},
		"  House style .MD": {"House style", Markdown},
		"notes.markdown":    {"notes", Markdown},
		"lint.py":           {"lint", Python},
		"Lint.PY":           {"Lint", Python},
		"Ünïcode 日本.md":     {"Ünïcode 日本", Markdown},
		"a.b.md":            {"a.b", Markdown},
	} {
		name, kind, err := ParseFile(file)
		if err != nil || name != want.name || kind != want.kind {
			t.Errorf("%q: %q %q %v", file, name, kind, err)
		}
	}
	for _, bad := range []string{
		"", ".md", "  .md", "tone.txt", "tone", "../x.md", "a/b.md", `a\b.md`, ".hidden.md", "..md",
		"nul\x00.md", "bell\a.md", "tab\there.md", "new\nline.py", strings.Repeat("a", MaxNameRunes+1) + ".md", "\xff\xfe.md",
	} {
		if _, _, err := ParseFile(bad); err == nil {
			t.Errorf("%q accepted", bad)
		} else if !errors.As(err, new(InvalidError)) {
			t.Errorf("%q: not an InvalidError: %v", bad, err)
		}
	}
	if _, _, err := ParseFile(strings.Repeat("é", MaxNameRunes) + ".md"); err != nil {
		t.Errorf("80 characters (more bytes) must be allowed: %v", err)
	}
}

func TestCreateListSaveRemove(t *testing.T) {
	home(t)
	if files, err := List(CodeReview); err != nil || len(files) != 0 || files == nil {
		t.Fatalf("a use without a folder has no files: %v %v", files, err)
	}
	f, err := Create(CodeReview, "Tone.md", "# Tone\nBe kind.")
	if err != nil {
		t.Fatal(err)
	}
	if f.File != "Tone.md" || f.Name != "Tone" || f.Kind != Markdown || f.Content != "# Tone\nBe kind." || f.ModifiedAt.IsZero() {
		t.Fatalf("created %+v", f)
	}
	raw, err := os.ReadFile(filepath.Join(Dir(), "code-review", "Tone.md"))
	if err != nil || string(raw) != "# Tone\nBe kind." {
		t.Fatalf("the file on disk: %q %v", raw, err)
	}
	// A taken name, ignoring case, gets " 2", then " 3"; another kind does not clash.
	for _, want := range []string{"tone 2.md", "TONE 3.md"} {
		if f, err := Create(CodeReview, strings.Split(want, " ")[0]+".md", "x"); err != nil || f.File != want {
			t.Fatalf("want %s: %+v %v", want, f, err)
		}
	}
	if f, err := Create(CodeReview, "Tone.py", "print(1)"); err != nil || f.File != "Tone.py" || f.Kind != Python {
		t.Fatalf("a script named like a document: %+v %v", f, err)
	}
	// .markdown is stored as .md.
	if f, err := Create(CodeReview, "Notes.markdown", ""); err != nil || f.File != "Notes.md" {
		t.Fatalf("%+v %v", f, err)
	}
	// Another use is its own folder.
	if f, err := Create(Routing, "Tone.md", "y"); err != nil || f.File != "Tone.md" {
		t.Fatalf("%+v %v", f, err)
	}

	// Save replaces the content; a rename keeps the kind and fails on a clash.
	if f, err := Save(CodeReview, "Tone.md", "", "Be kinder."); err != nil || f.Content != "Be kinder." || f.File != "Tone.md" {
		t.Fatalf("save: %+v %v", f, err)
	}
	if _, err := Save(CodeReview, "Tone.md", "notes.md", "x"); !errors.Is(err, ErrExists) {
		t.Fatalf("rename onto another file: %v", err)
	}
	if _, err := Save(CodeReview, "Tone.md", "Tone.py", "x"); !errors.As(err, new(InvalidError)) {
		t.Fatalf("a rename may not change the kind: %v", err)
	}
	if _, err := Save(CodeReview, "Tone.md", "../evil.md", "x"); !errors.As(err, new(InvalidError)) {
		t.Fatalf("traversal in a rename: %v", err)
	}
	if f, err := Save(CodeReview, "Tone.md", "Style.md", "Renamed."); err != nil || f.File != "Style.md" || f.Name != "Style" || f.Content != "Renamed." {
		t.Fatalf("rename: %+v %v", f, err)
	}
	if _, err := os.Stat(filepath.Join(UseDir(CodeReview), "Tone.md")); !os.IsNotExist(err) {
		t.Fatal("the old name is still there")
	}
	// A rename that only changes the case is the same file.
	if f, err := Save(CodeReview, "Style.md", "style.md", "lower"); err != nil || f.File != "style.md" || f.Content != "lower" {
		t.Fatalf("case rename: %+v %v", f, err)
	}
	if listed, _ := List(CodeReview); !strings.Contains(strings.Join(names(listed), ","), "style.md") || strings.Contains(strings.Join(names(listed), ","), "Style.md") {
		t.Fatalf("the listing must show the new case: %v", names(listed))
	}
	if _, err := Save(CodeReview, "Missing.md", "", "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("save of a missing file: %v", err)
	}
	if _, err := Save(CodeReview, "style.md", "", strings.Repeat("a", MaxMarkdownBytes+1)); !errors.As(err, new(InvalidError)) {
		t.Fatalf("too big: %v", err)
	}

	files, _ := List(CodeReview)
	if got := strings.Join(names(files), ","); got != "Notes.md,style.md,Tone.py,tone 2.md,TONE 3.md" {
		t.Fatalf("order: %s", got)
	}
	if err := Remove(CodeReview, "Tone.py"); err != nil {
		t.Fatal(err)
	}
	if err := Remove(CodeReview, "Tone.py"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second remove: %v", err)
	}
	if err := Remove(CodeReview, "../routing/Tone.md"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("remove outside the use: %v", err)
	}
	if _, err := os.Stat(filepath.Join(UseDir(Routing), "Tone.md")); err != nil {
		t.Fatal("a file of another use was removed")
	}
	for _, err := range []error{
		func() error { _, err := List("grading"); return err }(),
		func() error { _, err := Create("grading", "a.md", ""); return err }(),
		func() error { _, err := Save("..", "a.md", "", ""); return err }(),
		Remove("", "a.md"),
	} {
		if !errors.Is(err, ErrUnknownUse) {
			t.Errorf("unknown use: %v", err)
		}
	}
}

func TestContentLimits(t *testing.T) {
	home(t)
	for name, c := range map[string]struct{ file, content string }{
		"big markdown": {"a.md", strings.Repeat("a", MaxMarkdownBytes+1)},
		"big script":   {"a.py", strings.Repeat("a", MaxScriptBytes+1)},
		"not utf-8":    {"a.md", "\xff\xfe"},
	} {
		if _, err := Create(Estimating, c.file, c.content); !errors.As(err, new(InvalidError)) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := os.Stat(UseDir(Estimating)); !os.IsNotExist(err) {
		t.Error("a refused create made the folder")
	}
	if _, err := Create(Estimating, "a.md", strings.Repeat("a", MaxMarkdownBytes)); err != nil {
		t.Errorf("64 KB of markdown: %v", err)
	}
	if _, err := Create(Estimating, "a.py", strings.Repeat("a", MaxScriptBytes)); err != nil {
		t.Errorf("256 KB of script: %v", err)
	}
}

// Files added outside the app count; what is not a rubric file is ignored, and a write never
// replaces a file the listing skipped.
func TestFilesOnDiskAreTheSourceOfTruth(t *testing.T) {
	home(t)
	writeRaw(t, Estimating, "From Finder.md", "hello")
	writeRaw(t, Estimating, "b.PY", "print(1)")
	writeRaw(t, Estimating, "notes.txt", "no")
	writeRaw(t, Estimating, ".hidden.md", "no")
	writeRaw(t, Estimating, ".tmp-123", "no")
	writeRaw(t, Estimating, "Big.md", strings.Repeat("a", MaxMarkdownBytes+1))
	if err := os.Mkdir(filepath.Join(UseDir(Estimating), "folder.md"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(UseDir(Estimating), "From Finder.md"), filepath.Join(UseDir(Estimating), "link.md")); err != nil {
		t.Fatal(err)
	}
	files, err := List(Estimating)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(names(files), ","); got != "b.PY,From Finder.md" {
		t.Fatalf("listed %s", got)
	}
	if files[1].Content != "hello" || files[1].Name != "From Finder" || files[0].Kind != Python {
		t.Fatalf("%+v", files)
	}
	// "Big" is skipped by the listing but is still a file: a new "Big" does not replace it.
	if f, err := Create(Estimating, "Big.md", "small"); err != nil || f.File != "Big 2.md" {
		t.Fatalf("%+v %v", f, err)
	}
	if _, err := Save(Estimating, "From Finder.md", "Big.md", "x"); !errors.Is(err, ErrExists) {
		t.Fatalf("a rename onto a skipped file: %v", err)
	}
	// An edit in the app changes the file.
	if _, err := Save(Estimating, "From Finder.md", "", "edited"); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(filepath.Join(UseDir(Estimating), "From Finder.md")); string(raw) != "edited" {
		t.Fatalf("on disk: %q", raw)
	}
}

// A write goes through a temporary file renamed into place: no temporary file is left, and a write
// that cannot finish leaves the old content.
func TestWriteIsAtomic(t *testing.T) {
	home(t)
	if _, err := Create(CodeReview, "Tone.md", "old"); err != nil {
		t.Fatal(err)
	}
	if _, err := Save(CodeReview, "Tone.md", "", "new"); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(UseDir(CodeReview))
	if len(entries) != 1 || entries[0].Name() != "Tone.md" {
		t.Fatalf("left behind: %v", entries)
	}
	if err := os.Chmod(UseDir(CodeReview), 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(UseDir(CodeReview), 0o700) })
	if _, err := Save(CodeReview, "Tone.md", "", "newer"); err == nil {
		t.Fatal("a write into a read-only folder succeeded")
	}
	if raw, _ := os.ReadFile(filepath.Join(UseDir(CodeReview), "Tone.md")); string(raw) != "new" {
		t.Fatalf("a failed write changed the file: %q", raw)
	}
}

func TestNumberedStaysWithinTheLimit(t *testing.T) {
	home(t)
	long := strings.Repeat("ä", MaxNameRunes)
	if _, err := Create(Routing, long+".md", "1"); err != nil {
		t.Fatal(err)
	}
	f, err := Create(Routing, long+".md", "2")
	if err != nil {
		t.Fatal(err)
	}
	if f.Name != strings.Repeat("ä", MaxNameRunes-2)+" 2" {
		t.Fatalf("%q", f.Name)
	}
}

func TestAddTo(t *testing.T) {
	home(t)
	r := factory.DefaultRubrics()
	if err := AddTo(&r); err != nil {
		t.Fatal(err)
	}
	if r.Hash() != factory.DefaultRubrics().Hash() {
		t.Fatal("no files must leave the rubrics as they were")
	}
	writeRaw(t, CodeReview, "House style.md", "Small functions.")
	writeRaw(t, CodeReview, "house-style.md", "Twice.") // the same slug as "House style"
	writeRaw(t, CodeReview, "Blank.md", "  \n")
	writeRaw(t, CodeReview, "Lint.py", "print(1)")
	writeRaw(t, CodeReview, "日本.py", "print(2)") // no slug
	writeRaw(t, Estimating, "Sizes.md", "Big is big.")
	writeRaw(t, Estimating, "facts.py", "print('{}')")
	writeRaw(t, Routing, "Guide.md", "Docs to haiku.")
	writeRaw(t, Routing, "pick.py", "print('{}')")
	if err := AddTo(&r); err != nil {
		t.Fatal(err)
	}
	if len(r.Library) != 2 || r.Library[0].ID != "house-style" || r.Library[0].Name != "House style" || r.Library[0].Markdown != "Small functions." ||
		r.Library[1].ID != "house-style-2" || len(r.Library[0].Checks) != 0 {
		t.Fatalf("library %+v", r.Library)
	}
	if len(r.ReviewScripts) != 2 || r.ReviewScripts[0].Name != "lint" || r.ReviewScripts[0].Script != "print(1)" || r.ReviewScripts[1].Name != "rubric" {
		t.Fatalf("review scripts %+v", r.ReviewScripts)
	}
	if len(r.Estimating) != 1 || r.Estimating[0].Markdown != "Big is big." || len(r.EstimatingScripts) != 1 || r.EstimatingScripts[0].Name != "facts" {
		t.Fatalf("estimating %+v %+v", r.Estimating, r.EstimatingScripts)
	}
	if len(r.Guides) != 1 || r.Guides[0].Name != "Guide" || len(r.RoutingScripts) != 1 || r.RoutingScripts[0].Name != "pick" {
		t.Fatalf("routing %+v %+v", r.Guides, r.RoutingScripts)
	}
	if errs := r.Validate(); len(errs) > 0 {
		t.Fatal(errs)
	}
	got, err := factory.ParseRubrics(r.JSON())
	if err != nil || got.Hash() != r.Hash() {
		t.Fatalf("the snapshot does not round-trip: %v", err)
	}
	// A use whose folder cannot be read is left out; the others are recorded.
	if err := os.RemoveAll(UseDir(Routing)); err != nil {
		t.Fatal(err)
	}
	writeRaw(t, "", "routing", "a file, not a folder")
	r = factory.DefaultRubrics()
	if err := AddTo(&r); err == nil || len(r.Library) != 2 || len(r.Guides) != 0 {
		t.Fatalf("%v %+v", err, r.Guides)
	}
}

func TestUniqueSlugStaysWithinTheLimit(t *testing.T) {
	seen := map[string]bool{}
	long := strings.Repeat("a", 60)
	first, second := uniqueSlug(long, seen), uniqueSlug(long, seen)
	if len(first) != maxSlug || len(second) != maxSlug || first == second || !strings.HasSuffix(second, "-2") {
		t.Fatalf("%q %q", first, second)
	}
}

func TestReadLegacyAndSanitize(t *testing.T) {
	home(t)
	dir := LegacyDir("tone")
	if err := os.MkdirAll(filepath.Join(dir, "checks"), 0o700); err != nil {
		t.Fatal(err)
	}
	for file, content := range map[string]string{"RUBRIC.md": "Be kind.", "checks/b.py": "print(2)", "checks/a.py": "print(1)", "checks/Bad.py": "no", "checks/x.txt": "no"} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	d, err := ReadLegacy("tone")
	if err != nil || d.Markdown != "Be kind." || len(d.Checks) != 2 || d.Checks[0].Name != "a" || d.Checks[1].Script != "print(2)" {
		t.Fatalf("%+v %v", d, err)
	}
	if d, err := ReadLegacy("missing"); err != nil || d.Markdown != "" || len(d.Checks) != 0 {
		t.Fatalf("a missing folder has nothing: %+v %v", d, err)
	}
	if _, err := ReadLegacy("../x"); err == nil {
		t.Fatal("traversal accepted")
	}
	for in, want := range map[string]string{
		"House style":            "House style",
		"a/b\\c":                 "a-b-c",
		"..hidden":               "hidden",
		" \x00bell\a ":           "bell",
		"":                       "Rubric",
		"...":                    "Rubric",
		strings.Repeat("x", 100): strings.Repeat("x", MaxNameRunes),
	} {
		got := SanitizeName(in)
		if got != want || ValidName(got) != nil {
			t.Errorf("%q: %q (%v)", in, got, ValidName(got))
		}
	}
}

// dotFiles are the hidden files of a use folder: temporary files a write must not leave behind.
func dotFiles(t *testing.T, use string) []string {
	t.Helper()
	entries, err := os.ReadDir(UseDir(use))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			out = append(out, e.Name())
		}
	}
	return out
}

// A rename with new content that fails at any rename leaves the old file, with its old content,
// under its old name, and no temporary file.
func TestFailedRenameKeepsTheOldFile(t *testing.T) {
	home(t)
	if _, err := Create(CodeReview, "Tone.md", "old"); err != nil {
		t.Fatal(err)
	}
	for _, failing := range []string{"moving the old file aside", "placing the new file"} {
		calls := 0
		rename = func(from, to string) error {
			calls++
			if (failing == "moving the old file aside" && calls == 1) || (failing == "placing the new file" && calls == 2) {
				return errors.New("injected rename failure")
			}
			return os.Rename(from, to)
		}
		t.Cleanup(func() { rename = os.Rename })
		if _, err := Save(CodeReview, "Tone.md", "Style.md", "new"); err == nil {
			t.Fatalf("%s: the save must fail", failing)
		}
		rename = os.Rename
		files, _ := List(CodeReview)
		if len(files) != 1 || files[0].File != "Tone.md" || files[0].Content != "old" {
			t.Fatalf("%s: %+v", failing, files)
		}
		if left := dotFiles(t, CodeReview); len(left) != 0 {
			t.Fatalf("%s: left behind %v", failing, left)
		}
	}
	// A save without a rename that cannot place its file keeps the old content too.
	rename = func(string, string) error { return errors.New("injected rename failure") }
	if _, err := Save(CodeReview, "Tone.md", "", "new"); err == nil {
		t.Fatal("the save must fail")
	}
	rename = os.Rename
	if files, _ := List(CodeReview); len(files) != 1 || files[0].Content != "old" || len(dotFiles(t, CodeReview)) != 0 {
		t.Fatalf("%+v %v", files, dotFiles(t, CodeReview))
	}
	// And a rename that works leaves only the new file.
	if f, err := Save(CodeReview, "Tone.md", "Style.md", "new"); err != nil || f.File != "Style.md" || f.Content != "new" {
		t.Fatalf("%+v %v", f, err)
	}
	if files, _ := List(CodeReview); len(files) != 1 || files[0].File != "Style.md" || len(dotFiles(t, CodeReview)) != 0 {
		t.Fatalf("%+v %v", files, dotFiles(t, CodeReview))
	}
}
