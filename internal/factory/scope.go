package factory

import (
	"path"
	"strings"
)

// normalizeScope turns a scope entry into path segments. A path whose last part is not a file name (no
// extension) or a wildcard covers its whole subtree, so "internal/store" is "internal/store/**". An empty entry, ".", "/" and "**" are
// the whole repository.
func normalizeScope(s string) []string {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, "\\", "/")
	for strings.HasPrefix(s, "./") {
		s = s[2:]
	}
	s = strings.Trim(s, "/")
	if s == "" || s == "." {
		return []string{"**"}
	}
	var segs []string
	for _, seg := range strings.Split(s, "/") {
		if seg == "" || seg == "." {
			continue
		}
		segs = append(segs, seg)
	}
	if len(segs) == 0 {
		return []string{"**"}
	}
	if last := segs[len(segs)-1]; !hasWildcard(last) && !looksLikeFile(last) {
		segs = append(segs, "**")
	}
	return segs
}

// looksLikeFile reports whether a path's last part names a file: it has an extension. A folder
// with a dot inside its name is taken for a file, which only makes the overlap check narrower for it.
func looksLikeFile(seg string) bool { return strings.LastIndex(seg, ".") > 0 }

func hasWildcard(s string) bool { return strings.ContainsAny(s, "*?[") }

// segmentsMeet reports whether two path segments can name the same entry. When both are patterns
// the answer is conservatively yes.
func segmentsMeet(a, b string) bool {
	if a == b {
		return true
	}
	wa, wb := hasWildcard(a), hasWildcard(b)
	switch {
	case !wa && !wb:
		return false
	case wa && wb:
		return true
	case wa:
		ok, err := path.Match(a, b)
		return err != nil || ok
	default:
		ok, err := path.Match(b, a)
		return err != nil || ok
	}
}

func meet(a, b []string) bool {
	switch {
	case len(a) > 0 && a[0] == "**":
		if meet(a[1:], b) {
			return true
		}
		return len(b) > 0 && meet(a, b[1:])
	case len(b) > 0 && b[0] == "**":
		if meet(a, b[1:]) {
			return true
		}
		return len(a) > 0 && meet(a[1:], b)
	case len(a) == 0 || len(b) == 0:
		return len(a) == 0 && len(b) == 0
	}
	return segmentsMeet(a[0], b[0]) && meet(a[1:], b[1:])
}

// ScopesOverlap reports whether two scope entries (path prefixes or globs) can name a common
// path. A path covers its subtree; "*" matches within one folder and "**" across folders. Two
// patterns that both have wildcards in the same position count as overlapping: the check errs
// toward overlap.
func ScopesOverlap(a, b string) bool {
	return meet(normalizeScope(a), normalizeScope(b))
}

// ScopeSetsOverlap reports whether any entry of a overlaps any entry of b, and the first pair that
// does.
func ScopeSetsOverlap(a, b []string) (string, string, bool) {
	for _, x := range a {
		for _, y := range b {
			if ScopesOverlap(x, y) {
				return x, y, true
			}
		}
	}
	return "", "", false
}
