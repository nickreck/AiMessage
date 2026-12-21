package config

import (
	"fmt"
	"strings"
	"time"
)

// RubricEntry is one rubric of the owner's old library (the rubric_library setting). Its markdown
// and Python checks were files under $GUILD_HOME/rubrics/<id>. Rubrics are now files per use
// (internal/rubrics): the daemon migrates these entries into files once at start and clears the
// setting.
type RubricEntry struct {
	// ID is the slug that names the rubric's folder.
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// Projects are the repo names the rubric applies to, or ["*"] for every project.
	Projects  []string  `json:"projects"`
	CreatedAt time.Time `json:"created_at"`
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
