package pricing

import (
	"regexp"
	"strconv"
	"strings"
)

var familyID = regexp.MustCompile(`^claude-(opus|sonnet|haiku|fable)((?:-\d+)+)$`)

// ResolveAlias maps a Claude Code family alias ("haiku", "sonnet", "opus", "fable") to the newest
// model of that family in the catalog, which is what the CLI's alias runs. Any other name comes
// back unchanged, so a full id or a model of another tool passes through.
func (c *Catalog) ResolveAlias(model string) string {
	family := strings.ToLower(strings.TrimSpace(model))
	switch family {
	case "opus", "sonnet", "haiku", "fable":
	default:
		return model
	}
	best, bestKey := "", []int(nil)
	for _, r := range c.Claude {
		m := familyID.FindStringSubmatch(r.ID)
		if m == nil || m[1] != family {
			continue
		}
		var key []int
		for _, part := range strings.Split(strings.TrimPrefix(m[2], "-"), "-") {
			n, _ := strconv.Atoi(part)
			key = append(key, n)
		}
		if best == "" || versionLess(bestKey, key) {
			best, bestKey = r.ID, key
		}
	}
	if best == "" {
		return model
	}
	return best
}

// versionLess compares version number lists like tuples; a longer list wins a tie.
func versionLess(a, b []int) bool {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return len(a) < len(b)
}
