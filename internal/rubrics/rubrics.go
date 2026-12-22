// Package rubrics keeps the owner's rubric files: plain markdown (.md) and Python scripts (.py),
// grouped by what they are for, in $GUILD_HOME/rubrics/<use>/<file>. The files are the source of
// truth: the file name is the rubric's name, every file applies to every project, and a file
// added in Finder counts like one added in the app. Other files and folders in a use folder are
// ignored. Callers serialize changes; nothing here locks.
package rubrics

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nickreck/guild/internal/paths"
)

// The uses, by id.
const (
	CodeReview = "code-review"
	Estimating = "estimating"
	Routing    = "routing"
)

// Use is what a group of rubric files is for.
type Use struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// Uses are every use, in the order the app shows them.
func Uses() []Use {
	return []Use{
		{ID: CodeReview, Title: "Code review"},
		{ID: Estimating, Title: "Estimating cost and time"},
		{ID: Routing, Title: "Picking builders and reviewers"},
	}
}

// LookupUse returns the use with id.
func LookupUse(id string) (Use, bool) {
	for _, u := range Uses() {
		if u.ID == id {
			return u, true
		}
	}
	return Use{}, false
}

// Kind is what a rubric file holds.
type Kind string

// The kinds of file.
const (
	Markdown Kind = "markdown"
	Python   Kind = "python"
)

// ext is the extension a new file of the kind gets.
func (k Kind) ext() string {
	if k == Python {
		return ".py"
	}
	return ".md"
}

// maxBytes is the largest file of the kind.
func (k Kind) maxBytes() int {
	if k == Python {
		return MaxScriptBytes
	}
	return MaxMarkdownBytes
}

// Limits of a file.
const (
	MaxMarkdownBytes = 64 << 10
	MaxScriptBytes   = 256 << 10
	MaxNameRunes     = 80
)

// File is one rubric file.
type File struct {
	// File is the file's name in its use folder, extension included.
	File string `json:"file"`
	// Name is the rubric's name: the file name without its extension.
	Name       string    `json:"name"`
	Kind       Kind      `json:"kind"`
	Content    string    `json:"content"`
	ModifiedAt time.Time `json:"modified_at"`
	// Default is true for a rubric that ships with Guild (it cannot be changed or removed) and
	// Disabled for one the owner switched off, so no new work item uses it. Both are only set by
	// Effective.
	Default  bool `json:"default"`
	Disabled bool `json:"disabled"`
}

// Errors the API turns into a status.
var (
	ErrUnknownUse = errors.New("no such rubric use")
	ErrNotFound   = errors.New("no such rubric file")
	ErrExists     = errors.New("a rubric file with this name exists")
)

// InvalidError is input that is not a valid rubric file: its text says why, in a plain sentence.
type InvalidError string

func (e InvalidError) Error() string { return string(e) }

// Dir is the folder of every rubric file: $GUILD_HOME/rubrics.
func Dir() string { return filepath.Join(paths.Home(), "rubrics") }

// UseDir is the folder of one use's files.
func UseDir(use string) string { return filepath.Join(Dir(), use) }

// ValidName checks a rubric name (a file name without its extension, already trimmed).
func ValidName(name string) error {
	switch {
	case !utf8.ValidString(name):
		return InvalidError("the name must be valid text")
	case name == "":
		return InvalidError("give the rubric a name")
	case utf8.RuneCountInString(name) > MaxNameRunes:
		return InvalidError(fmt.Sprintf("the name must be at most %d characters", MaxNameRunes))
	case strings.HasPrefix(name, "."):
		return InvalidError("the name must not start with a dot")
	case strings.ContainsAny(name, `/\`):
		return InvalidError("the name must not contain a slash")
	case strings.IndexFunc(name, unicode.IsControl) >= 0:
		return InvalidError("the name must not contain control characters")
	}
	return nil
}

// ParseFile splits a file name into its rubric name (trimmed) and kind: .md and .markdown are
// markdown, .py is Python, in any case.
func ParseFile(file string) (string, Kind, error) {
	ext := filepath.Ext(file)
	var kind Kind
	switch strings.ToLower(ext) {
	case ".md", ".markdown":
		kind = Markdown
	case ".py":
		kind = Python
	default:
		return "", "", InvalidError("a rubric is a markdown file (.md) or a Python script (.py)")
	}
	name := strings.TrimSpace(strings.TrimSuffix(file, ext))
	if err := ValidName(name); err != nil {
		return "", "", err
	}
	return name, kind, nil
}

func validContent(kind Kind, content string) error {
	if !utf8.ValidString(content) {
		return InvalidError("the file must be UTF-8 text")
	}
	if max := kind.maxBytes(); len(content) > max {
		return InvalidError(fmt.Sprintf("the file is larger than %d KB", max>>10))
	}
	return nil
}

func useDir(use string) (string, error) {
	u, ok := LookupUse(use)
	if !ok {
		return "", ErrUnknownUse
	}
	return UseDir(u.ID), nil
}

// inDir is the path of file in dir. file is a listed or validated name with no slash, so this is
// dir/file; cleaning it as a rooted path keeps any other input inside dir all the same.
func inDir(dir, file string) string {
	return filepath.Join(dir, filepath.Clean("/"+file))
}

// List returns a use's files, sorted by name ignoring case, then markdown before Python. A use
// folder that does not exist has no files. Files that are not .md or .py, have an invalid name,
// are not regular files or are over the size limit are skipped.
func List(use string) ([]File, error) {
	dir, err := useDir(use)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return []File{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []File{}
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		name, kind, err := ParseFile(e.Name())
		if err != nil {
			continue
		}
		if info, err := e.Info(); err != nil || info.Size() > int64(kind.maxBytes()) {
			continue // gone since the listing, or over the limit
		}
		f, err := readFile(dir, e.Name(), name, kind)
		if err != nil {
			slog.Warn("rubrics: skipping a file", "use", use, "file", e.Name(), "err", err)
			continue
		}
		out = append(out, f)
	}
	sortFiles(out)
	return out, nil
}

// sortFiles orders files by name ignoring case, then markdown before Python.
func sortFiles(out []File) {
	sort.Slice(out, func(i, j int) bool {
		a, b := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name)
		if a != b {
			return a < b
		}
		if out[i].Kind != out[j].Kind {
			return out[i].Kind == Markdown
		}
		return out[i].File < out[j].File
	})
}

func readFile(dir, file, name string, kind Kind) (File, error) {
	path := inDir(dir, file)
	st, err := os.Stat(path)
	if err != nil {
		return File{}, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return File{}, err
	}
	return File{File: file, Name: name, Kind: kind, Content: string(raw), ModifiedAt: st.ModTime().UTC()}, nil
}

// find is the listed file named exactly file.
func find(files []File, file string) (File, bool) {
	for _, f := range files {
		if f.File == file {
			return f, true
		}
	}
	return File{}, false
}

// taken reports whether a file of kind named name (ignoring case) exists in dir, other than the
// file except. Files the listing skips count too, so a write never replaces them.
func taken(dir string, files []File, name string, kind Kind, except string) bool {
	for _, f := range files {
		if f.Kind == kind && strings.EqualFold(f.Name, name) && f.File != except {
			return true
		}
	}
	file := name + kind.ext()
	if strings.EqualFold(file, except) {
		return false
	}
	_, err := os.Lstat(inDir(dir, file))
	return err == nil
}

// numbered is name with " <n>" appended, shortened so it stays within MaxNameRunes.
func numbered(name string, n int) string {
	suffix := " " + strconv.Itoa(n)
	r := []rune(name)
	if keep := MaxNameRunes - len(suffix); len(r) > keep {
		r = r[:keep]
	}
	return strings.TrimSpace(string(r)) + suffix
}

// Create adds a file to a use. A name that is taken gets " 2", " 3" and so on. The new file has
// the kind's own extension (.md or .py).
func Create(use, file, content string) (File, error) {
	dir, err := useDir(use)
	if err != nil {
		return File{}, err
	}
	name, kind, err := ParseFile(file)
	if err != nil {
		return File{}, err
	}
	if err := validContent(kind, content); err != nil {
		return File{}, err
	}
	files, err := List(use)
	if err != nil {
		return File{}, err
	}
	candidate := name
	for n := 2; taken(dir, files, candidate, kind, ""); n++ {
		candidate = numbered(name, n)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return File{}, err
	}
	target := candidate + kind.ext()
	if err := writeAtomic(dir, target, content); err != nil {
		return File{}, err
	}
	return readFile(dir, target, candidate, kind)
}

// Save replaces the content of a use's file named exactly file, and renames it when newFile is
// set and differs. A rename keeps the kind, takes the kind's own extension, and fails with
// ErrExists when the new name is taken. A failure leaves the file as it was.
func Save(use, file, newFile, content string) (File, error) {
	dir, err := useDir(use)
	if err != nil {
		return File{}, err
	}
	files, err := List(use)
	if err != nil {
		return File{}, err
	}
	old, ok := find(files, file)
	if !ok {
		if isDefault(use, file) {
			return File{}, ErrDefault
		}
		return File{}, ErrNotFound
	}
	if err := validContent(old.Kind, content); err != nil {
		return File{}, err
	}
	target, name := old.File, old.Name
	if newFile != "" && newFile != old.File {
		n, kind, err := ParseFile(newFile)
		if err != nil {
			return File{}, err
		}
		if kind != old.Kind {
			return File{}, InvalidError("a rubric cannot change between markdown (.md) and a script (.py)")
		}
		if taken(dir, files, n, kind, old.File) {
			return File{}, ErrExists
		}
		target, name = n+kind.ext(), n
	}
	if target == old.File {
		err = writeAtomic(dir, target, content)
	} else {
		err = writeRenamed(dir, old.File, target, content)
	}
	if err != nil {
		return File{}, err
	}
	if target != old.File {
		moveDisabled(use, old.File, target)
	}
	f, err := readFile(dir, target, name, old.Kind)
	f.Disabled = disabledSet()[key(use, target)]
	return f, err
}

// Remove deletes a use's file named exactly file.
func Remove(use, file string) error {
	dir, err := useDir(use)
	if err != nil {
		return err
	}
	files, err := List(use)
	if err != nil {
		return err
	}
	if _, ok := find(files, file); !ok {
		if isDefault(use, file) {
			return ErrDefault
		}
		return ErrNotFound
	}
	if err := os.Remove(filepath.Join(dir, file)); err != nil {
		return err
	}
	moveDisabled(use, file, "")
	return nil
}

// rename is os.Rename; a test replaces it to make a rename fail.
var rename = os.Rename

// writeTemp writes content to a new temporary file in dir and returns its path. The name starts
// with a dot, so a listing never shows it.
func writeTemp(dir, content string) (string, error) {
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return "", err
	}
	_, err = tmp.WriteString(content)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
		return "", err
	}
	return tmp.Name(), nil
}

// writeAtomic writes content to dir/file through a temporary file renamed into place, so a reader
// sees the old file or the new one, never part of it.
func writeAtomic(dir, file, content string) error {
	tmp, err := writeTemp(dir, content)
	if err != nil {
		return err
	}
	if err := rename(tmp, filepath.Join(dir, file)); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// writeRenamed replaces dir/old with dir/file holding content. A failure leaves the old file as it
// was, under its own name. The old file is moved aside before the new one takes its place, because
// on a case-insensitive disk a name that differs only in case is the same file: renaming onto it
// would keep the old name, and removing the old file afterwards would remove the new one.
func writeRenamed(dir, old, file, content string) error {
	tmp, err := writeTemp(dir, content)
	if err != nil {
		return err
	}
	oldPath, aside := filepath.Join(dir, old), tmp+".old"
	if err := rename(oldPath, aside); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := rename(tmp, filepath.Join(dir, file)); err != nil {
		_ = os.Remove(tmp)
		if rerr := rename(aside, oldPath); rerr != nil {
			return errors.Join(err, fmt.Errorf("putting %s back (it is in %s): %w", old, filepath.Base(aside), rerr))
		}
		return err
	}
	if err := os.Remove(aside); err != nil {
		slog.Warn("rubrics: removing the old copy of a renamed file", "file", aside, "err", err)
	}
	return nil
}
