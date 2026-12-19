package daemon

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/nickreck/aimessage/internal/config"
	"github.com/nickreck/aimessage/internal/factory"
	"github.com/nickreck/aimessage/internal/rubrics"
	"github.com/nickreck/aimessage/internal/skills"
	"github.com/nickreck/aimessage/internal/store"
)

// RubricCheckBody is one Python check of a rubric.
type RubricCheckBody struct {
	Name   string `json:"name"`
	Script string `json:"script"`
}

// RubricWrite creates or replaces a rubric of the library. id is the slug of name when empty
// (made unique on create); a PUT keeps the id of its path.
type RubricWrite struct {
	ID          string            `json:"id,omitempty"`
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Projects    []string          `json:"projects"`
	Markdown    string            `json:"markdown"`
	Checks      []RubricCheckBody `json:"checks"`
}

// RubricView is a library entry with its markdown and checks.
type RubricView struct {
	config.RubricEntry
	Markdown string            `json:"markdown"`
	Checks   []RubricCheckBody `json:"checks"`
}

// RubricLibraryList is every rubric of the library.
type RubricLibraryList struct {
	Rubrics []RubricView `json:"rubrics"`
}

func rubricViewOf(e config.RubricEntry) RubricView {
	v := RubricView{RubricEntry: e, Checks: []RubricCheckBody{}}
	if d, err := rubrics.Read(e.ID); err == nil {
		v.Markdown = d.Markdown
		for _, c := range d.Checks {
			v.Checks = append(v.Checks, RubricCheckBody{Name: c.Name, Script: c.Script})
		}
	}
	return v
}

func (b RubricWrite) doc() rubrics.Doc {
	d := rubrics.Doc{Markdown: b.Markdown}
	for _, c := range b.Checks {
		d.Checks = append(d.Checks, factory.RubricCheck{Name: c.Name, Script: c.Script})
	}
	return d
}

// rubricsFor are the rubrics a new work item in repo records: the settings' rubrics and the
// library entries that apply to the project, with their files read now.
func rubricsFor(cfg config.Config, repo string) factory.Rubrics {
	r := cfg.Rubrics()
	for _, e := range cfg.RubricLibrary {
		if !e.AllowedIn(repo) {
			continue
		}
		d, err := rubrics.Read(e.ID)
		if err != nil {
			continue
		}
		r.Library = append(r.Library, factory.RubricDoc{ID: e.ID, Name: e.Name, Markdown: d.Markdown, Checks: d.Checks})
	}
	return r
}

// rubricsForRepo is rubricsFor with repo (a name or a path) turned into the project's name.
func (s *Server) rubricsForRepo(cfg config.Config, repo string) factory.Rubrics {
	return rubricsFor(cfg, s.workRepoName(store.Work{Repo: repo}))
}

func (s *Server) listRubricLibrary(w http.ResponseWriter, r *http.Request) {
	out := RubricLibraryList{Rubrics: []RubricView{}}
	for _, e := range configOf(s.store).RubricLibrary {
		out.Rubrics = append(out.Rubrics, rubricViewOf(e))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) getRubricLibrary(w http.ResponseWriter, r *http.Request) {
	e, ok := configOf(s.store).Rubric(r.PathValue("id"))
	if !ok {
		writeErr(w, http.StatusNotFound, "no such rubric")
		return
	}
	writeJSON(w, http.StatusOK, rubricViewOf(e))
}

func (s *Server) createRubricLibrary(w http.ResponseWriter, r *http.Request) {
	var body RubricWrite
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.rubricsMu.Lock()
	defer s.rubricsMu.Unlock()
	cfg := configOf(s.store)
	id := strings.TrimSpace(body.ID)
	if id == "" {
		base := skills.Slug(body.Name)
		if base == "" {
			writeErr(w, http.StatusBadRequest, "give the rubric a name")
			return
		}
		id = base
		for n := 2; ; n++ {
			if _, dup := cfg.Rubric(id); !dup {
				break
			}
			id = skills.Slug(base + "-" + strconv.Itoa(n)) // stays within the id length
		}
	} else if _, dup := cfg.Rubric(id); dup {
		writeErr(w, http.StatusConflict, "a rubric with this id exists")
		return
	}
	s.saveRubric(w, cfg, id, body, true)
}

func (s *Server) putRubricLibrary(w http.ResponseWriter, r *http.Request) {
	var body RubricWrite
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.rubricsMu.Lock()
	defer s.rubricsMu.Unlock()
	cfg := configOf(s.store)
	id := r.PathValue("id")
	if _, ok := cfg.Rubric(id); !ok {
		writeErr(w, http.StatusNotFound, "no such rubric")
		return
	}
	s.saveRubric(w, cfg, id, body, false)
}

// saveRubric writes the rubric's files, then the settings entry; when the settings are refused the
// old files come back. The caller holds rubricsMu. It answers the request itself.
func (s *Server) saveRubric(w http.ResponseWriter, cfg config.Config, id string, body RubricWrite, create bool) {
	entry := config.RubricEntry{ID: id, Name: strings.TrimSpace(body.Name), Description: strings.TrimSpace(body.Description), Projects: body.Projects, CreatedAt: time.Now().UTC()}
	entry.Normalize()
	old, hadOld := cfg.Rubric(id)
	if hadOld {
		entry.CreatedAt = old.CreatedAt
	}
	list := make([]config.RubricEntry, 0, len(cfg.RubricLibrary)+1)
	replaced := false
	for _, e := range cfg.RubricLibrary {
		if e.ID == id {
			list, replaced = append(list, entry), true
		} else {
			list = append(list, e)
		}
	}
	if !replaced {
		list = append(list, entry)
	}
	cfg.RubricLibrary = list
	if err := config.Validate(&cfg); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var before rubrics.Doc
	var hadFiles bool
	if !create {
		if d, err := rubrics.Read(id); err == nil {
			before, hadFiles = d, true
		}
	}
	if err := rubrics.Write(id, body.doc()); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.store.SaveConfig(cfg); err != nil {
		if hadFiles {
			_ = rubrics.Write(id, before)
		} else {
			_ = rubrics.Remove(id)
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.applyConfig(cfg)
	writeJSON(w, http.StatusOK, rubricViewOf(entry))
}

func (s *Server) deleteRubricLibrary(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.rubricsMu.Lock()
	defer s.rubricsMu.Unlock()
	cfg := configOf(s.store)
	if _, ok := cfg.Rubric(id); !ok {
		writeErr(w, http.StatusNotFound, "no such rubric")
		return
	}
	var rest []config.RubricEntry
	for _, e := range cfg.RubricLibrary {
		if e.ID != id {
			rest = append(rest, e)
		}
	}
	cfg.RubricLibrary = rest
	if err := s.store.SaveConfig(cfg); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.applyConfig(cfg)
	_ = rubrics.Remove(id) // work already running keeps its own copy
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
