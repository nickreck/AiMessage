package config

import (
	"fmt"
	"strings"
	"time"
)

// RubricEntry is one rubric of the owner's library. Its markdown and Python checks are files under
// $AIMESSAGE_HOME/rubrics/<id>; the settings keep only this entry.
type RubricEntry struct {
	// ID is the slug that names the rubric's folder.
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// Projects are the repo names the rubric applies to, or ["*"] for every project.
	Projects  []string  `json:"projects"`
	CreatedAt time.Time `json:"created_at"`
}

// Normalize fills the defaults: all projects when none are named.
func (e *RubricEntry) Normalize() {
	if len(e.Projects) == 0 {
		e.Projects = []string{"*"}
	}
}

// AllowedIn reports whether the rubric applies to a project ("" is work without one).
func (e RubricEntry) AllowedIn(repo string) bool {
	for _, p := range e.Projects {
		if p == "*" || (repo != "" && p == repo) {
			return true
		}
	}
	return false
}

// ValidateRubricLibrary checks every entry, and that ids and names (ignoring case) are unique.
func ValidateRubricLibrary(list []RubricEntry) error {
	ids, names := map[string]bool{}, map[string]bool{}
	for _, e := range list {
		if !ValidSkillID(e.ID) {
			return fmt.Errorf("rubric id %q must be 1 to 40 lowercase letters, digits or dashes", e.ID)
		}
		n := strings.ToLower(strings.TrimSpace(e.Name))
		if n == "" || len(e.Name) > 80 {
			return fmt.Errorf("rubric %s: the name must be 1 to 80 characters", e.ID)
		}
		if len(e.Description) > 400 {
			return fmt.Errorf("rubric %s: the description must be at most 400 characters", e.ID)
		}
		if ids[e.ID] {
			return fmt.Errorf("rubric id %q is used twice", e.ID)
		}
		if names[n] {
			return fmt.Errorf("rubric name %q is used twice", e.Name)
		}
		ids[e.ID], names[n] = true, true
		if len(e.Projects) == 0 {
			return fmt.Errorf("rubric %s: projects must name a project or be [\"*\"]", e.ID)
		}
		for _, p := range e.Projects {
			if strings.TrimSpace(p) == "" {
				return fmt.Errorf("rubric %s: projects must not contain an empty name", e.ID)
			}
		}
	}
	return nil
}

// Rubric returns the library entry with id.
func (c Config) Rubric(id string) (RubricEntry, bool) {
	for _, e := range c.RubricLibrary {
		if e.ID == id {
			return e, true
		}
	}
	return RubricEntry{}, false
}
