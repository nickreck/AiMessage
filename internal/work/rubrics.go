package work

import (
	"github.com/nickreck/aimessage/internal/factory"
	"github.com/nickreck/aimessage/internal/store"
)

// RubricsOf are the rubrics a work item uses: the ones recorded when it was created. An item from
// before rubrics were recorded (or whose record cannot be read) uses the shipped rubrics. Nothing
// here reads the settings, so editing them never changes a request that exists.
func RubricsOf(w store.Work) factory.Rubrics {
	r, err := factory.ParseRubrics(w.RubricsJSON)
	if err != nil {
		return factory.DefaultRubrics()
	}
	return r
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
