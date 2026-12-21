package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/rubrics"
	"github.com/nickreck/guild/internal/store"
)

// migratedRubricSettings are the settings the rubric migration clears. The backup's settings.json
// keeps them as they were.
type migratedRubricSettings struct {
	RubricLibrary      []config.RubricEntry    `json:"rubric_library"`
	WorkRoutingGuide   string                  `json:"work_routing_guide"`
	WorkGradingRubric  *factory.GradingRubric  `json:"work_grading_rubric"`
	WorkReviewRubric   []factory.ReviewItem    `json:"work_review_rubric"`
	WorkQuestionRubric *factory.QuestionRubric `json:"work_question_rubric"`
	WorkRoutingWeights *factory.Weights        `json:"work_routing_weights"`
}

func migratedRubricSettingsOf(c config.Config) migratedRubricSettings {
	return migratedRubricSettings{RubricLibrary: c.RubricLibrary, WorkRoutingGuide: c.WorkRoutingGuide, WorkGradingRubric: c.WorkGradingRubric,
		WorkReviewRubric: c.WorkReviewRubric, WorkQuestionRubric: c.WorkQuestionRubric, WorkRoutingWeights: c.WorkRoutingWeights}
}

// due reports whether there is anything to migrate.
func (m migratedRubricSettings) due() bool {
	return len(m.RubricLibrary) > 0 || strings.TrimSpace(m.WorkRoutingGuide) != "" || m.WorkGradingRubric != nil ||
		m.WorkReviewRubric != nil || m.WorkQuestionRubric != nil || m.WorkRoutingWeights != nil
}

// clearMigratedRubricSettings empties every setting the migration clears.
func clearMigratedRubricSettings(c *config.Config) {
	c.RubricLibrary, c.WorkRoutingGuide = nil, ""
	c.WorkGradingRubric, c.WorkReviewRubric, c.WorkQuestionRubric, c.WorkRoutingWeights = nil, nil, nil, nil
}

// rubricsMigratedKey is the store's record that migrateRubrics ran.
const rubricsMigratedKey = "rubrics:migrated_to_files"

// routingGuideFile is the file the old routing guide becomes.
const routingGuideFile = "Routing guide.md"

// migrateRubrics moves the old rubric settings into rubric files, once, at daemon start before
// anything is served. Each rubric_library entry's markdown becomes code-review/<name>.md and each
// of its checks code-review/<name> - <check>.py; work_routing_guide becomes routing/Routing
// guide.md. The old rubric folders and the settings it clears (those two, the structured grading,
// review and question rubrics and the older routing weights) go to rubrics/.backup-<UTC time>,
// the settings as settings.json; the shipped rubrics apply afterwards. With nothing to migrate it
// does nothing. Either way it runs only once: the store remembers it ran, so settings saved
// afterwards (through the settings API) are kept. A failure undoes what it did and keeps the
// settings, so the next start tries again from the start.
func migrateRubrics(st *store.Store) error {
	if _, done, err := st.KVGet(rubricsMigratedKey); err != nil || done {
		return err
	}
	cfg, err := st.LoadConfig()
	if err != nil {
		return err
	}
	old := migratedRubricSettingsOf(cfg)
	if !old.due() {
		markRubricsMigrated(st)
		return nil
	}
	docs := make([]rubrics.Legacy, len(old.RubricLibrary))
	for i, e := range old.RubricLibrary {
		if docs[i], err = rubrics.ReadLegacy(e.ID); err != nil {
			return fmt.Errorf("reading the old rubric %s: %w", e.ID, err)
		}
	}
	m := &rubricMigration{}
	err = m.run(st, cfg, old, docs)
	if err != nil {
		if uerr := m.undo(); uerr != nil {
			err = errors.Join(err, fmt.Errorf("undoing the migration (the backup %s keeps the old rubrics): %w", m.backup, uerr))
		}
		return err
	}
	slog.Info("rubrics: the old rubric settings are now rubric files", "backup", m.backup)
	markRubricsMigrated(st)
	return nil
}

// markRubricsMigrated records that the migration ran. Failing to is only logged: the settings are
// cleared by then, so the next start has nothing to migrate and records it then.
func markRubricsMigrated(st *store.Store) {
	if err := st.KVSet(rubricsMigratedKey, time.Now().UTC().Format(time.RFC3339)); err != nil {
		slog.Warn("rubrics: recording that the migration ran", "err", err)
	}
}

// migrateRubricFiles runs migrateRubrics at daemon start and keeps its failure for the owner:
// GET /v1/rubrics answers it as migration_error until the next start. The daemon serves either way.
func (s *Server) migrateRubricFiles() {
	err := migrateRubrics(s.store)
	msg := ""
	if err != nil {
		slog.Error("rubrics: migrating the old rubric settings into files", "err", err)
		reason := strings.TrimSuffix(strings.ReplaceAll(err.Error(), "\n", "; "), ".")
		msg = "Your old rubrics could not be moved into files: " + reason + ". They are unchanged and Guild tries again at the next start."
	}
	s.rubricsMu.Lock()
	defer s.rubricsMu.Unlock()
	s.rubricsMigrationErr = msg
}

// rubricMigration is one attempt at migrating, with what it did so far, so a failure can undo it.
type rubricMigration struct {
	backup string
	// moved are the ids of the old rubric folders moved into the backup.
	moved []string
	// created are the files written, as use and file.
	created [][2]string
}

func (m *rubricMigration) run(st *store.Store, cfg config.Config, old migratedRubricSettings, docs []rubrics.Legacy) error {
	if err := m.makeBackup(time.Now()); err != nil {
		return err
	}
	// The old folders move first: an old id may be a use's name, such as code-review.
	for _, e := range old.RubricLibrary {
		if !isLegacyFolder(e.ID) {
			continue
		}
		if err := os.Rename(rubrics.LegacyDir(e.ID), filepath.Join(m.backup, e.ID)); err != nil {
			return err
		}
		m.moved = append(m.moved, e.ID)
	}
	raw, err := json.MarshalIndent(old, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(m.backup, "settings.json"), raw, 0o600); err != nil {
		return err
	}
	for i, e := range old.RubricLibrary {
		if strings.TrimSpace(docs[i].Markdown) != "" {
			if err := m.create(rubrics.CodeReview, rubrics.SanitizeName(e.Name)+".md", docs[i].Markdown); err != nil {
				return err
			}
		}
		for _, c := range docs[i].Checks {
			if err := m.create(rubrics.CodeReview, rubrics.SanitizeName(e.Name+" - "+c.Name)+".py", c.Script); err != nil {
				return err
			}
		}
	}
	if guide := strings.TrimSpace(old.WorkRoutingGuide); guide != "" {
		if err := m.create(rubrics.Routing, routingGuideFile, guide+"\n"); err != nil {
			return err
		}
	}
	clearMigratedRubricSettings(&cfg)
	return st.SaveConfig(cfg)
}

// makeBackup creates a new backup folder named for the time.
func (m *rubricMigration) makeBackup(now time.Time) error {
	if err := os.MkdirAll(rubrics.Dir(), 0o700); err != nil {
		return err
	}
	base := filepath.Join(rubrics.Dir(), ".backup-"+now.UTC().Format("20060102T150405Z"))
	dir := base
	for n := 2; ; n++ {
		err := os.Mkdir(dir, 0o700)
		if err == nil {
			m.backup = dir
			return nil
		}
		if !errors.Is(err, os.ErrExist) {
			return err
		}
		dir = base + "-" + strconv.Itoa(n)
	}
}

// isLegacyFolder reports whether rubrics/<id> is an old rubric folder to move. A use's own folder
// (when an old id is a use's name) counts only when it has the old rubric's files.
func isLegacyFolder(id string) bool {
	dir := rubrics.LegacyDir(id)
	if _, err := os.Lstat(dir); err != nil {
		return false
	}
	if _, isUse := rubrics.LookupUse(id); !isUse {
		return true
	}
	for _, part := range []string{"RUBRIC.md", "checks"} {
		if _, err := os.Lstat(filepath.Join(dir, part)); err == nil {
			return true
		}
	}
	return false
}

// create writes a rubric file, with text an old version may have stored as invalid UTF-8 made valid.
func (m *rubricMigration) create(use, file, content string) error {
	f, err := rubrics.Create(use, file, strings.ToValidUTF8(content, "�"))
	if err != nil {
		return fmt.Errorf("writing %s/%s: %w", use, file, err)
	}
	m.created = append(m.created, [2]string{use, f.File})
	return nil
}

// undo removes the files written and moves the old folders back. The backup folder goes too once
// every old folder is back.
func (m *rubricMigration) undo() error {
	var errs []error
	for _, c := range m.created {
		if err := os.Remove(filepath.Join(rubrics.UseDir(c[0]), c[1])); err != nil {
			errs = append(errs, err)
		}
	}
	for _, id := range m.moved {
		if _, isUse := rubrics.LookupUse(id); isUse {
			_ = os.Remove(rubrics.UseDir(id)) // the use folder this attempt made, now empty, gives way
		}
		if err := os.Rename(filepath.Join(m.backup, id), rubrics.LegacyDir(id)); err != nil {
			errs = append(errs, err)
		}
	}
	if m.backup != "" && len(errs) == 0 {
		errs = append(errs, os.RemoveAll(m.backup))
	}
	return errors.Join(errs...)
}
