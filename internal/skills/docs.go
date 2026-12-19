package skills

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// MaxDocBytes is the largest SKILL.md the app may write.
const MaxDocBytes = 256 << 10

// Doc is one skill of a plugin: the folder skills/<name> and its SKILL.md.
type Doc struct {
	Name     string `json:"name"`
	Markdown string `json:"markdown"`
}

func docPath(id, name string) string {
	return filepath.Join(PluginDir(id), "skills", name, "SKILL.md")
}

// ValidDocName reports whether name is usable as the folder of a skill.
func ValidDocName(name string) bool { return name != "" && Slug(name) == name }

// Docs lists the SKILL.md files of the skill's plugin, by name. A skill with no plugin has none.
func Docs(id string) ([]Doc, error) {
	if !validID(id) {
		return nil, errors.New("bad skill id")
	}
	var out []Doc
	for _, name := range listSkills(PluginDir(id)) {
		raw, err := os.ReadFile(docPath(id, name))
		if err != nil {
			return nil, err
		}
		out = append(out, Doc{Name: name, Markdown: string(raw)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// WriteDoc creates or replaces plugin/skills/<name>/SKILL.md of skill id, creating the plugin and
// its manifest when the skill has none. Claude Code needs front matter with a name and a
// description, so markdown without any gets them (description is the text given, else the first
// line of the markdown). Other files of the skill's folder are left alone. The write is atomic.
func WriteDoc(id, name, description, markdown string) error {
	if !validID(id) {
		return errors.New("bad skill id")
	}
	if !ValidDocName(name) {
		return fmt.Errorf("a skill name is lowercase letters, digits and dashes, got %q", name)
	}
	if len(markdown) > MaxDocBytes {
		return fmt.Errorf("the skill text is larger than %d KB", MaxDocBytes>>10)
	}
	if strings.TrimSpace(markdown) == "" {
		return errors.New("write what the skill tells the agent")
	}
	plugin := PluginDir(id)
	if err := os.MkdirAll(filepath.Join(plugin, "skills", name), 0o755); err != nil {
		return err
	}
	if err := ensureManifest(plugin, id, description); err != nil {
		return err
	}
	final := docPath(id, name)
	tmp := final + ".new"
	if err := os.WriteFile(tmp, []byte(withFrontMatter(name, description, markdown)), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, final); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// RemoveDoc deletes one skill's folder from the plugin of skill id.
func RemoveDoc(id, name string) error {
	if !validID(id) || !ValidDocName(name) {
		return errors.New("bad skill name")
	}
	if !isSkillDir(filepath.Join(PluginDir(id), "skills", name)) {
		return os.ErrNotExist
	}
	return os.RemoveAll(filepath.Join(PluginDir(id), "skills", name))
}

// withFrontMatter returns the markdown with front matter: its own when it has some, else a name
// and a description. Strings are written as JSON, which is valid YAML, so nothing in them can
// break out of the line.
func withFrontMatter(name, description, markdown string) string {
	if strings.HasPrefix(markdown, "---") {
		return markdown
	}
	desc := strings.TrimSpace(description)
	if desc == "" {
		for _, l := range strings.Split(markdown, "\n") {
			if l = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(l), "#")); l != "" {
				desc = l
				break
			}
		}
	}
	if len(desc) > 300 {
		desc = desc[:300]
	}
	n, _ := json.Marshal(name)
	d, _ := json.Marshal(desc)
	return fmt.Sprintf("---\nname: %s\ndescription: %s\n---\n\n%s", n, d, strings.TrimLeft(markdown, "\n"))
}
