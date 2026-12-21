package rubrics

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nickreck/guild/internal/factory"
)

// Before rubrics were files per use, a rubric of the library was a folder rubrics/<id> with
// RUBRIC.md and checks/<name>.py, and the settings held its entry. Only the migration reads them.

var legacyCheckRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)

// Legacy is the content of an old rubric folder.
type Legacy struct {
	Markdown string
	Checks   []factory.RubricCheck
}

// LegacyDir is the folder of the old rubric id.
func LegacyDir(id string) string { return filepath.Join(Dir(), id) }

// ReadLegacy loads an old rubric folder. A folder that does not exist has nothing; one with no
// RUBRIC.md or no checks has an empty part.
func ReadLegacy(id string) (Legacy, error) {
	if id == "" || strings.ContainsAny(id, `/\.`) {
		return Legacy{}, fmt.Errorf("bad rubric id %q", id)
	}
	dir := LegacyDir(id)
	var d Legacy
	raw, err := os.ReadFile(filepath.Join(dir, "RUBRIC.md"))
	switch {
	case err == nil:
		d.Markdown = string(raw)
	case !os.IsNotExist(err):
		return Legacy{}, err
	}
	entries, err := os.ReadDir(filepath.Join(dir, "checks"))
	if err != nil && !os.IsNotExist(err) {
		return Legacy{}, err
	}
	var names []string
	for _, e := range entries {
		if n, ok := strings.CutSuffix(e.Name(), ".py"); ok && e.Type().IsRegular() && legacyCheckRe.MatchString(n) {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	for _, n := range names {
		raw, err := os.ReadFile(filepath.Join(dir, "checks", n+".py"))
		if err != nil {
			return Legacy{}, err
		}
		d.Checks = append(d.Checks, factory.RubricCheck{Name: n, Script: string(raw)})
	}
	return d, nil
}

// SanitizeName turns free text into a valid rubric name: slashes become dashes, control
// characters go, leading dots and spaces are dropped and it is cut to MaxNameRunes. Text with
// nothing left is "Rubric".
func SanitizeName(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '/' || r == '\\':
			return '-'
		case r == utf8.RuneError || unicode.IsControl(r):
			return -1
		}
		return r
	}, s)
	s = strings.TrimLeft(strings.TrimSpace(s), ". ")
	if r := []rune(s); len(r) > MaxNameRunes {
		s = string(r[:MaxNameRunes])
	}
	if s = strings.TrimSpace(s); s == "" {
		return "Rubric"
	}
	return s
}
