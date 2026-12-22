package rubrics

import (
	"strings"

	"github.com/nickreck/guild/internal/factory"
)

// Shared is a rubric file a synced repo's teammates shared, for one of the uses.
type Shared struct {
	Use string
	File
}

// NewShared checks a shared file as a file of the use would be checked: a known use, a valid
// name with the extension of its kind, and content within the kind's limit.
func NewShared(use, file, content string) (Shared, error) {
	if _, ok := LookupUse(use); !ok {
		return Shared{}, ErrUnknownUse
	}
	name, kind, err := ParseFile(file)
	if err != nil {
		return Shared{}, err
	}
	if err := validContent(kind, content); err != nil {
		return Shared{}, err
	}
	return Shared{Use: use, File: File{File: file, Name: name, Kind: kind, Content: content}}, nil
}

// AddShared is AddTo with the files a synced repo's teammates shared added after the owner's own
// and the ones that ship with Guild. A shared file is left out when the owner has a file of the same
// name in the same use: the owner's own always wins. The caller passes only shared files this Mac
// may use. Rubrics switched off are left out, as AddTo does.
func AddShared(r *factory.Rubrics, shared []Shared) error {
	err := AddTo(r)
	for _, u := range Uses() {
		own, lerr := List(u.ID)
		files, eerr := Effective(u.ID)
		if lerr != nil || eerr != nil {
			continue // AddTo left the use out and returned why
		}
		n := len(files)
		for _, sh := range shared {
			if sh.Use == u.ID && !hasFile(own, sh.File.File) {
				files = append(files, sh.File)
			}
		}
		if len(files) == n {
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
	return err
}

// HasLocal reports whether the owner has a file of use named file (ignoring case, as the Mac's
// disk does), which a shared file of that name gives way to.
func HasLocal(use, file string) (bool, error) {
	files, err := List(use)
	if err != nil {
		return false, err
	}
	return hasFile(files, file), nil
}

func hasFile(files []File, file string) bool {
	for _, f := range files {
		if strings.EqualFold(f.File, file) {
			return true
		}
	}
	return false
}
