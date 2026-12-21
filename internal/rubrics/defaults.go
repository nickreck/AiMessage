package rubrics

import (
	"embed"
	"encoding/json"
	"errors"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// The rubrics that ship with Guild live in defaults/<use>/ and are embedded in the program. They
// apply to every project like the owner's own files, can be switched off one by one, and cannot be
// changed or removed: a file of the same name among the owner's own replaces the shipped one.

//go:embed defaults
var defaultFS embed.FS

// NoDefaultsEnv, when set, makes Guild ship no rubrics: the tests of everything but the rubrics use
// it, so what they check does not depend on the files that ship.
const NoDefaultsEnv = "GUILD_NO_DEFAULT_RUBRICS"

// disabledFile holds the rubrics the owner switched off, as a JSON list of "use/file". It starts
// with a dot, so it is not a use folder or a rubric.
const disabledFile = ".disabled.json"

// ErrDefault is returned for a change to a shipped rubric.
var ErrDefault = InvalidError("this rubric ships with Guild and cannot be changed or removed; switch it off, or add a file of the same name of your own to replace it")

// Defaults returns the rubrics that ship for a use (none with NoDefaultsEnv set), sorted like List. They are not marked Default or
// Disabled; Effective does that.
func Defaults(use string) ([]File, error) {
	if _, err := useDir(use); err != nil {
		return nil, err
	}
	if os.Getenv(NoDefaultsEnv) != "" {
		return []File{}, nil
	}
	dir := path.Join("defaults", use)
	entries, err := defaultFS.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return []File{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []File{}
	for _, e := range entries {
		name, kind, err := ParseFile(e.Name())
		if err != nil || e.IsDir() {
			continue
		}
		raw, err := defaultFS.ReadFile(path.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		out = append(out, File{File: e.Name(), Name: name, Kind: kind, Content: string(raw)})
	}
	sortFiles(out)
	return out, nil
}

func key(use, file string) string { return use + "/" + file }

// disabledSet reads the switched-off rubrics. A missing or unreadable list switches nothing off.
func disabledSet() map[string]bool {
	out := map[string]bool{}
	raw, err := os.ReadFile(filepath.Join(Dir(), disabledFile))
	if err != nil {
		return out
	}
	var list []string
	if json.Unmarshal(raw, &list) != nil {
		return out
	}
	for _, k := range list {
		out[k] = true
	}
	return out
}

func writeDisabled(set map[string]bool) error {
	list := make([]string, 0, len(set))
	for k := range set {
		list = append(list, k)
	}
	sort.Strings(list)
	raw, err := json.Marshal(list)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(Dir(), 0o700); err != nil {
		return err
	}
	return writeAtomic(Dir(), disabledFile, string(raw))
}

// Effective returns every rubric of a use that applies: the owner's files and the shipped ones the
// owner's files do not replace, with Default and Disabled set. Disabled rubrics are included, so a
// list can show them; AddTo leaves them out.
func Effective(use string) ([]File, error) {
	own, err := List(use)
	if err != nil {
		return nil, err
	}
	shipped, err := Defaults(use)
	if err != nil {
		return nil, err
	}
	replaced := map[string]bool{}
	for _, f := range own {
		replaced[strings.ToLower(f.File)] = true
	}
	out := own
	for _, f := range shipped {
		if !replaced[strings.ToLower(f.File)] {
			f.Default = true
			out = append(out, f)
		}
	}
	sortFiles(out)
	off := disabledSet()
	for i := range out {
		out[i].Disabled = off[key(use, out[i].File)]
	}
	return out, nil
}

// SetEnabled switches a rubric on or off: one of the owner's files or a shipped one that applies.
// It fails with ErrNotFound for any other name.
func SetEnabled(use, file string, enabled bool) error {
	files, err := Effective(use)
	if err != nil {
		return err
	}
	if _, ok := find(files, file); !ok {
		return ErrNotFound
	}
	off := disabledSet()
	if enabled {
		delete(off, key(use, file))
	} else {
		off[key(use, file)] = true
	}
	return writeDisabled(off)
}

// moveDisabled moves the switched-off mark of a renamed file to its new name, or drops it when to is
// empty. A failure is ignored: the mark is only a preference.
func moveDisabled(use, from, to string) {
	off := disabledSet()
	if !off[key(use, from)] {
		return
	}
	delete(off, key(use, from))
	if to != "" {
		off[key(use, to)] = true
	}
	_ = writeDisabled(off)
}

// isDefault reports whether file is a shipped rubric of the use, and none of the owner's files.
func isDefault(use, file string) bool {
	shipped, err := Defaults(use)
	if err != nil {
		return false
	}
	_, ok := find(shipped, file)
	return ok
}
