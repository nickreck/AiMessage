package work

import (
	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
)

// RubricsOf are the rubrics a work item uses: the ones recorded when it was created. An item from
// before rubrics were recorded (or whose record cannot be read) uses the shipped rubrics. Nothing
// here reads the settings, so editing them never changes a request that exists.
func RubricsOf(w store.Work) factory.Rubrics { return rubricsFrom(w.RubricsJSON) }

// RepoRubrics are the rubrics recorded for one project of a work item, as RubricsOf is for its
// main one.
func RepoRubrics(r store.WorkRepo) factory.Rubrics { return rubricsFrom(r.RubricsJSON) }

// rubricsIn are the rubrics recorded for a project of a work item, named as pieces name it ("" for
// the primary one). A project the item does not have gets the shipped rubrics.
func rubricsIn(w store.Work, repo string) factory.Rubrics {
	r, _ := w.RepoNamed(repo)
	return RepoRubrics(r)
}

func rubricsFrom(recorded string) factory.Rubrics {
	r, err := factory.ParseRubrics(recorded)
	if err != nil {
		return factory.DefaultRubrics()
	}
	return r
}

// sensitiveByRepo is the sensitive paths recorded for each project of a work item, by the name
// its pieces give it ("" for the main one).
func sensitiveByRepo(w store.Work) factory.SensitiveByRepo {
	out := factory.SensitiveByRepo{"": RubricsOf(w).Sensitive}
	for _, r := range w.ExtraRepos {
		out[r.Repo] = RepoRubrics(r).Sensitive
	}
	return out
}

// RubricHashOf is the hash of the rubrics a work item uses.
func RubricHashOf(w store.Work) string {
	if w.RubricsHash != "" {
		return w.RubricsHash
	}
	return RubricsOf(w).Hash()
}

// RecordRubrics sets the rubrics on a work item that is about to be created.
func RecordRubrics(w *store.Work, r factory.Rubrics) {
	w.RubricsJSON, w.RubricsHash = r.JSON(), r.Hash()
}

// RecordRepoRubrics sets the rubrics on a project of a work item that is about to be created.
func RecordRepoRubrics(repo *store.WorkRepo, r factory.Rubrics) {
	repo.RubricsJSON, repo.RubricsHash = r.JSON(), r.Hash()
}
