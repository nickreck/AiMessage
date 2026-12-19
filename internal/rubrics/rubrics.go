// Package rubrics keeps the files of the owner's written rubrics: markdown the reviewer judges and
// Python checks code runs. A rubric is a folder $AIMESSAGE_HOME/rubrics/<id> with RUBRIC.md and
// checks/<name>.py. The settings hold the entry (name, projects); this package holds the files.
package rubrics

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/nickreck/aimessage/internal/factory"
	"github.com/nickreck/aimessage/internal/paths"
)

// Limits of one rubric.
const (
	MaxMarkdownBytes = 64 << 10
	MaxScriptBytes   = 256 << 10
	MaxChecks        = 20
)

const markdownFile = "RUBRIC.md"

var checkNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)

// Doc is the content of one rubric.
type Doc struct {
	Markdown string
	Checks   []factory.RubricCheck
}

// Dir is the folder of the rubric library: $AIMESSAGE_HOME/rubrics.
func Dir() string { return filepath.Join(paths.Home(), "rubrics") }

// RubricDir is the folder of one rubric.
func RubricDir(id string) string { return filepath.Join(Dir(), id) }

func validID(id string) bool {
	return id != "" && !strings.ContainsAny(id, `/\.`) && id == strings.ToLower(id)
}

// Validate checks a doc against the limits and names.
func (d Doc) Validate() error {
	if len(d.Markdown) > MaxMarkdownBytes {
		return fmt.Errorf("the rubric text is larger than %d KB", MaxMarkdownBytes>>10)
	}
	if len(d.Checks) > MaxChecks {
		return fmt.Errorf("a rubric has at most %d checks", MaxChecks)
	}
	seen := map[string]bool{}
	for _, c := range d.Checks {
		if !checkNameRe.MatchString(c.Name) {
			return fmt.Errorf("check name %q must be 1 to 40 lowercase letters, digits, dashes or underscores", c.Name)
		}
		if seen[c.Name] {
			return fmt.Errorf("check name %q is used twice", c.Name)
		}
		seen[c.Name] = true
		if strings.TrimSpace(c.Script) == "" {
			return fmt.Errorf("check %q is empty", c.Name)
		}
		if len(c.Script) > MaxScriptBytes {
			return fmt.Errorf("check %q is larger than %d KB", c.Name, MaxScriptBytes>>10)
		}
	}
	return nil
}

// Read loads a rubric's files. A rubric folder that does not exist is an error; one with no
// RUBRIC.md or no checks is an empty part, not an error.
func Read(id string) (Doc, error) {
	if !validID(id) {
		return Doc{}, errors.New("bad rubric id")
	}
	dir := RubricDir(id)
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return Doc{}, fmt.Errorf("rubric %s has no files", id)
	}
	var d Doc
	if raw, err := os.ReadFile(filepath.Join(dir, markdownFile)); err == nil {
		d.Markdown = string(raw)
	}
	entries, _ := os.ReadDir(filepath.Join(dir, "checks"))
	var names []string
	for _, e := range entries {
		if n, ok := strings.CutSuffix(e.Name(), ".py"); ok && e.Type().IsRegular() && checkNameRe.MatchString(n) {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	for _, n := range names {
		raw, err := os.ReadFile(filepath.Join(dir, "checks", n+".py"))
		if err != nil {
			return Doc{}, err
		}
		d.Checks = append(d.Checks, factory.RubricCheck{Name: n, Script: string(raw)})
	}
	return d, nil
}

// Write replaces a rubric's files: the new folder is built beside the old one and renamed into
// place, so a failure leaves the old files.
func Write(id string, d Doc) error {
	if !validID(id) {
		return errors.New("bad rubric id")
	}
	if err := d.Validate(); err != nil {
		return err
	}
	final := RubricDir(id)
	tmp := final + ".new"
	if err := os.RemoveAll(tmp); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(tmp, "checks"), 0o700); err != nil {
		return err
	}
	err := os.WriteFile(filepath.Join(tmp, markdownFile), []byte(d.Markdown), 0o600)
	for _, c := range d.Checks {
		if err == nil {
			err = os.WriteFile(filepath.Join(tmp, "checks", c.Name+".py"), []byte(c.Script), 0o600)
		}
	}
	if err == nil {
		err = os.RemoveAll(final)
	}
	if err == nil {
		err = os.Rename(tmp, final)
	}
	if err != nil {
		_ = os.RemoveAll(tmp)
		return err
	}
	return nil
}

// Remove deletes a rubric's folder.
func Remove(id string) error {
	if !validID(id) {
		return errors.New("bad rubric id")
	}
	return os.RemoveAll(RubricDir(id))
}
