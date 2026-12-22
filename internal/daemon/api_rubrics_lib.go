package daemon

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/rubrics"
)

// RubricUseView is one use of the owner's rubric files with its files.
type RubricUseView struct {
	rubrics.Use
	Files []rubrics.File `json:"files"`
}

// RubricUseList is every use of the owner's rubric files, in the order the app shows them.
type RubricUseList struct {
	Uses []RubricUseView `json:"uses"`
	// MigrationError says, for the owner, why moving the old rubric settings into files failed at
	// the daemon's start. Omitted when it did not fail.
	MigrationError string `json:"migration_error,omitempty"`
}

// RubricFileCreate adds a rubric file to a use. file is its name with the extension (.md or .py).
type RubricFileCreate struct {
	File    string `json:"file"`
	Content string `json:"content"`
}

// RubricFileSave replaces a rubric file's content, and renames it when file is set and differs
// from the file of the path.
type RubricFileSave struct {
	File    string `json:"file,omitempty"`
	Content string `json:"content"`
}

// RubricEnabled switches a rubric on or off (PUT /v1/rubrics/{use}/{file}/enabled).
type RubricEnabled struct {
	Enabled bool `json:"enabled"`
}

// rubricsFor are the rubrics a new work item records: the settings' rubrics, every rubric that is on
// (the owner's files and the ones that ship) and the shared files of its repo this Mac uses
// (Shared.Rubrics), read now. Every rubric of the owner's applies to every project. A use that
// cannot be read is left out.
func rubricsFor(cfg config.Config, shared []rubrics.Shared) factory.Rubrics {
	r := cfg.Rubrics()
	if err := rubrics.AddShared(&r, shared); err != nil {
		slog.Warn("rubrics: reading the rubric files", "err", err)
	}
	return r
}

// writeRubricErr answers a request with the status of a rubrics error.
func writeRubricErr(w http.ResponseWriter, err error) {
	var invalid rubrics.InvalidError
	switch {
	case errors.Is(err, rubrics.ErrUnknownUse), errors.Is(err, rubrics.ErrNotFound):
		writeErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, rubrics.ErrExists):
		writeErr(w, http.StatusConflict, err.Error())
	case errors.As(err, &invalid):
		writeErr(w, http.StatusBadRequest, err.Error())
	default:
		writeErr(w, http.StatusInternalServerError, err.Error())
	}
}

func (s *Server) listRubricFiles(w http.ResponseWriter, r *http.Request) {
	s.rubricsMu.Lock()
	defer s.rubricsMu.Unlock()
	out := RubricUseList{Uses: []RubricUseView{}, MigrationError: s.rubricsMigrationErr}
	for _, u := range rubrics.Uses() {
		files, err := rubrics.Effective(u.ID)
		if err != nil {
			writeRubricErr(w, err)
			return
		}
		out.Uses = append(out.Uses, RubricUseView{Use: u, Files: files})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) createRubricFile(w http.ResponseWriter, r *http.Request) {
	var body RubricFileCreate
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.rubricsMu.Lock()
	defer s.rubricsMu.Unlock()
	f, err := rubrics.Create(r.PathValue("use"), body.File, body.Content)
	if err != nil {
		writeRubricErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, f)
}

func (s *Server) saveRubricFile(w http.ResponseWriter, r *http.Request) {
	var body RubricFileSave
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.rubricsMu.Lock()
	defer s.rubricsMu.Unlock()
	f, err := rubrics.Save(r.PathValue("use"), r.PathValue("file"), body.File, body.Content)
	if err != nil {
		writeRubricErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, f)
}

func (s *Server) deleteRubricFile(w http.ResponseWriter, r *http.Request) {
	s.rubricsMu.Lock()
	defer s.rubricsMu.Unlock()
	if err := rubrics.Remove(r.PathValue("use"), r.PathValue("file")); err != nil {
		writeRubricErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) enableRubricFile(w http.ResponseWriter, r *http.Request) {
	var body RubricEnabled
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.rubricsMu.Lock()
	defer s.rubricsMu.Unlock()
	use, file := r.PathValue("use"), r.PathValue("file")
	if err := rubrics.SetEnabled(use, file, body.Enabled); err != nil {
		writeRubricErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, body)
}
