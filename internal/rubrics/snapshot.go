package rubrics

import (
	"errors"
	"strconv"
	"strings"

	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/skills"
)

// AddTo records the rubrics of every use that apply in r (the owner's files and the shipped ones, but
// not those switched off), as a new work item keeps them: the code-review
// markdown in Library, the estimating markdown in Estimating, the routing markdown in Guides, and
// each use's scripts in ReviewScripts, EstimatingScripts and RoutingScripts, in file order.
// Rubrics with only blank text are left out. A use whose folder cannot be read is left out and its
// error returned; the other uses are still recorded.
func AddTo(r *factory.Rubrics) error {
	var errs []error
	for _, u := range Uses() {
		files, err := Effective(u.ID)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		docs, scripts := snapshotOf(files)
		switch u.ID {
		case CodeReview:
			r.Library, r.ReviewScripts = docs, scripts
		case Estimating:
			r.Estimating, r.EstimatingScripts = docs, scripts
		case Routing:
			r.Guides, r.RoutingScripts = docs, scripts
		}
	}
	return errors.Join(errs...)
}

// snapshotOf splits files into markdown documents and scripts, each named by a slug of the file's
// name that is unique among its kind.
func snapshotOf(files []File) ([]factory.RubricDoc, []factory.RubricCheck) {
	var docs []factory.RubricDoc
	var scripts []factory.RubricCheck
	docIDs, scriptNames := map[string]bool{}, map[string]bool{}
	for _, f := range files {
		if f.Disabled || strings.TrimSpace(f.Content) == "" {
			continue
		}
		if f.Kind == Python {
			scripts = append(scripts, factory.RubricCheck{Name: uniqueSlug(f.Name, scriptNames), Script: f.Content})
			continue
		}
		docs = append(docs, factory.RubricDoc{ID: uniqueSlug(f.Name, docIDs), Name: f.Name, Markdown: f.Content})
	}
	return docs, scripts
}

// maxSlug is the length of the longest slug (skills.Slug's limit).
const maxSlug = 40

// uniqueSlug is the slug of name ("rubric" when it has none) not yet in seen, with "-2", "-3" and
// so on added when it is; it is added to seen.
func uniqueSlug(name string, seen map[string]bool) string {
	base := skills.Slug(name)
	if base == "" {
		base = "rubric"
	}
	slug := base
	for n := 2; seen[slug]; n++ {
		suffix := "-" + strconv.Itoa(n)
		slug = strings.TrimRight(base[:min(len(base), maxSlug-len(suffix))], "-") + suffix
	}
	seen[slug] = true
	return slug
}
