package skills

import (
	"archive/zip"
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/nickreck/aimessage/internal/paths"
)

// Limits of one import: the copied tree, and for a zip what it unpacks to.
const (
	MaxImportBytes = 50 << 20
	MaxImportFiles = 5000
)

// Dir is the folder of the skill library: $AIMESSAGE_HOME/skills.
func Dir() string { return filepath.Join(paths.Home(), "skills") }

// SkillDir is the folder of one skill.
func SkillDir(id string) string { return filepath.Join(Dir(), id) }

// PluginDir is the Claude plugin folder of one skill.
func PluginDir(id string) string { return filepath.Join(SkillDir(id), "plugin") }

// HasPlugin reports whether the skill has a usable plugin folder.
func HasPlugin(id string) bool {
	st, err := os.Stat(filepath.Join(PluginDir(id), ".claude-plugin", "plugin.json"))
	return err == nil && !st.IsDir()
}

// RemoveFiles deletes the skill's folder.
func RemoveFiles(id string) error {
	if id == "" || strings.ContainsAny(id, `/\.`) {
		return errors.New("bad skill id")
	}
	return os.RemoveAll(SkillDir(id))
}

var slugBad = regexp.MustCompile(`[^a-z0-9]+`)

// Slug makes a skill id or folder name from free text.
func Slug(s string) string {
	s = strings.Trim(slugBad.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if len(s) > 40 {
		s = strings.Trim(s[:40], "-")
	}
	return s
}

// Imported describes what an import copied in.
type Imported struct {
	// Skills are the names of the skills (folders with a SKILL.md) now in the plugin.
	Skills []string `json:"skills"`
	// Suggested is a skill id derived from the source's name.
	Suggested string `json:"suggested_id"`
}

// Import copies a Claude Code skill folder (with SKILL.md), a folder of skills, a plugin folder, or
// a .zip of any of those into the plugin folder of skill id. Nothing is symlinked: the source can
// be deleted afterwards. A failed import leaves no plugin folder behind. description is written
// into plugin.json when the plugin has none.
func Import(src, id, description string) (Imported, error) {
	if !validID(id) {
		return Imported{}, fmt.Errorf("bad skill id %q", id)
	}
	st, err := os.Stat(src)
	if err != nil {
		return Imported{}, err
	}
	root := src
	if !st.IsDir() {
		if !strings.EqualFold(filepath.Ext(src), ".zip") {
			return Imported{}, errors.New("import a folder or a .zip file")
		}
		tmp, err := os.MkdirTemp("", "aimessage-skill-")
		if err != nil {
			return Imported{}, err
		}
		defer os.RemoveAll(tmp)
		if err := unzip(src, tmp); err != nil {
			return Imported{}, err
		}
		root = descend(tmp)
	}
	final := PluginDir(id)
	dst := final + ".new"
	if err := os.RemoveAll(dst); err != nil {
		return Imported{}, err
	}
	if err := os.MkdirAll(SkillDir(id), 0o700); err != nil {
		return Imported{}, err
	}
	names, err := build(root, dst)
	if err == nil && len(names) == 0 {
		err = errors.New("no skill found: a skill folder has a SKILL.md")
	}
	if err == nil {
		err = ensureManifest(dst, id, description)
	}
	if err == nil {
		err = os.RemoveAll(final)
	}
	if err == nil {
		err = os.Rename(dst, final)
	}
	if err != nil {
		_ = os.RemoveAll(dst)
		return Imported{}, err
	}
	return Imported{Skills: names, Suggested: Slug(filepath.Base(strings.TrimSuffix(src, ".zip")))}, nil
}

func validID(id string) bool { return id != "" && Slug(id) == id }

// descend steps into the only folder of an unpacked zip that wraps everything (and skips macOS
// resource folders), so a zip of "my-skill/" imports like the folder.
func descend(root string) string {
	for {
		entries, err := os.ReadDir(root)
		if err != nil {
			return root
		}
		var dirs []fs.DirEntry
		files := 0
		for _, e := range entries {
			if ignored(e.Name()) {
				continue
			}
			if e.IsDir() {
				dirs = append(dirs, e)
			} else {
				files++
			}
		}
		if files == 0 && len(dirs) == 1 && dirs[0].Name() != "skills" && dirs[0].Name() != ".claude-plugin" {
			root = filepath.Join(root, dirs[0].Name())
			continue
		}
		return root
	}
}

func ignored(name string) bool {
	return name == "__MACOSX" || name == ".DS_Store" || name == ".git"
}

func isFile(p string) bool {
	st, err := os.Lstat(p)
	return err == nil && st.Mode().IsRegular()
}

func isDir(p string) bool {
	st, err := os.Lstat(p)
	return err == nil && st.IsDir()
}

func isSkillDir(p string) bool  { return isFile(filepath.Join(p, "SKILL.md")) }
func isPluginDir(p string) bool { return isFile(filepath.Join(p, ".claude-plugin", "plugin.json")) }

// build lays the source out as a plugin folder at dst and returns the skill names in it.
func build(root, dst string) ([]string, error) {
	var budget copyBudget
	switch {
	case isPluginDir(root) || isDir(filepath.Join(root, "skills")):
		// A whole plugin: copy it as it is.
		if err := copyTree(root, dst, &budget); err != nil {
			return nil, err
		}
	case isSkillDir(root):
		name := skillName(root)
		if err := copyTree(root, filepath.Join(dst, "skills", name), &budget); err != nil {
			return nil, err
		}
	default:
		// A folder of skills.
		entries, err := os.ReadDir(root)
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			p := filepath.Join(root, e.Name())
			if ignored(e.Name()) || !e.IsDir() || !isSkillDir(p) {
				continue
			}
			if err := copyTree(p, filepath.Join(dst, "skills", skillName(p)), &budget); err != nil {
				return nil, err
			}
		}
	}
	return listSkills(dst), nil
}

func listSkills(plugin string) []string {
	var out []string
	entries, _ := os.ReadDir(filepath.Join(plugin, "skills"))
	for _, e := range entries {
		if e.IsDir() && isSkillDir(filepath.Join(plugin, "skills", e.Name())) {
			out = append(out, e.Name())
		}
	}
	return out
}

// skillName is the folder name a skill gets in the plugin: the name in SKILL.md's front matter,
// else the source folder's name.
func skillName(dir string) string {
	if f, err := os.Open(filepath.Join(dir, "SKILL.md")); err == nil {
		defer f.Close()
		sc := bufio.NewScanner(f)
		if sc.Scan() && strings.TrimSpace(sc.Text()) == "---" {
			for sc.Scan() {
				line := strings.TrimSpace(sc.Text())
				if line == "---" {
					break
				}
				if v, ok := strings.CutPrefix(line, "name:"); ok {
					if s := Slug(strings.Trim(strings.TrimSpace(v), `"'`)); s != "" {
						return s
					}
				}
			}
		}
	}
	if s := Slug(filepath.Base(dir)); s != "" {
		return s
	}
	return "skill"
}

// ensureManifest writes the minimal .claude-plugin/plugin.json when the plugin has none.
func ensureManifest(plugin, id, description string) error {
	p := filepath.Join(plugin, ".claude-plugin", "plugin.json")
	if isFile(p) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	raw, _ := json.MarshalIndent(map[string]string{"name": id, "version": "1.0.0", "description": description}, "", "  ")
	return os.WriteFile(p, append(raw, '\n'), 0o644)
}

type copyBudget struct {
	bytes int64
	files int
}

func (b *copyBudget) add(n int64) error {
	b.files++
	b.bytes += n
	if b.files > MaxImportFiles {
		return fmt.Errorf("the skill has more than %d files", MaxImportFiles)
	}
	if b.bytes > MaxImportBytes {
		return fmt.Errorf("the skill is larger than %d MB", MaxImportBytes>>20)
	}
	return nil
}

// copyTree copies regular files and folders of src into dst. Symlinks and special files are
// skipped, never followed, so nothing outside the source is copied in.
func copyTree(src, dst string, b *copyBudget) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		if rel != "." && ignored(d.Name()) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		target := filepath.Join(dst, rel)
		switch {
		case d.IsDir():
			return os.MkdirAll(target, 0o755)
		case d.Type().IsRegular():
			info, err := d.Info()
			if err != nil {
				return err
			}
			if err := b.add(info.Size()); err != nil {
				return err
			}
			return copyFile(p, target, info.Mode()&0o111 != 0)
		}
		return nil
	})
}

func copyFile(src, dst string, exec bool) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	mode := os.FileMode(0o644)
	if exec {
		mode = 0o755
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// unzip unpacks a zip into dst, refusing anything that could write outside it (absolute or ".."
// names, backslashes, symlinks) and anything too big, however the zip declares its sizes.
func unzip(src, dst string) error {
	zr, err := zip.OpenReader(src)
	if err != nil {
		return fmt.Errorf("reading zip: %w", err)
	}
	defer zr.Close()
	var b copyBudget
	for _, f := range zr.File {
		name := f.Name
		if strings.Contains(name, `\`) || strings.ContainsRune(name, 0) || path.IsAbs(name) || filepath.IsAbs(name) {
			return fmt.Errorf("zip entry %q has an unsafe path", name)
		}
		clean := path.Clean(name)
		if clean == ".." || strings.HasPrefix(clean, "../") || clean == "." && !f.FileInfo().IsDir() {
			return fmt.Errorf("zip entry %q leaves the folder it unpacks to", name)
		}
		if f.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("zip entry %q is a symlink", name)
		}
		target := filepath.Join(dst, filepath.FromSlash(clean))
		if rel, err := filepath.Rel(dst, target); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return fmt.Errorf("zip entry %q leaves the folder it unpacks to", name)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if !f.Mode().IsRegular() {
			continue
		}
		if err := b.add(int64(f.UncompressedSize64)); err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		mode := os.FileMode(0o644)
		if f.Mode()&0o111 != 0 {
			mode = 0o755
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
		if err != nil {
			rc.Close()
			return err
		}
		// Read one byte past the declared size: a zip that lies about it is refused.
		n, err := io.Copy(out, io.LimitReader(rc, int64(f.UncompressedSize64)+1))
		rc.Close()
		cerr := out.Close()
		if err != nil {
			return err
		}
		if cerr != nil {
			return cerr
		}
		if n > int64(f.UncompressedSize64) || n > MaxImportBytes {
			return fmt.Errorf("zip entry %q is larger than it says", name)
		}
	}
	return nil
}
