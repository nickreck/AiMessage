package store

// Request types: what a request turned out to be, tagged by the planner at completion.
const (
	WorkTypeFeature       = "feature"
	WorkTypeFix           = "fix"
	WorkTypeImprovement   = "improvement"
	WorkTypeMaintenance   = "maintenance"
	WorkTypeInvestigation = "investigation"
)

// Where a request's type came from.
const (
	TypeSourcePlanner = "planner"
	TypeSourceGuessed = "guessed"
)

// WorkTypeKeys are the valid request types, in display order.
var WorkTypeKeys = []string{WorkTypeFeature, WorkTypeFix, WorkTypeImprovement, WorkTypeMaintenance, WorkTypeInvestigation}

var workTypeLabels = map[string]string{
	WorkTypeFeature: "New feature", WorkTypeFix: "Fix", WorkTypeImprovement: "Improvement",
	WorkTypeMaintenance: "Maintenance", WorkTypeInvestigation: "Investigation",
}

// ValidWorkType reports whether t is one of the request types.
func ValidWorkType(t string) bool { _, ok := workTypeLabels[t]; return ok }

// WorkTypeLabel is the plain-language name of a type; "" is "Not tagged yet".
func WorkTypeLabel(t string) string {
	if l, ok := workTypeLabels[t]; ok {
		return l
	}
	return "Not tagged yet"
}

// GuessWorkType guesses a request's type from the kinds of its pieces, for work that ended
// without a tag. It is for reports only and is never stored.
func GuessWorkType(pieceKinds []string) string {
	var maint, invest, other int
	for _, k := range pieceKinds {
		switch k {
		case "docs", "refactor", "infra", "test":
			maint++
		case "investigation":
			invest++
		default:
			other++
		}
	}
	switch {
	case invest > 0 && invest >= maint+other:
		return WorkTypeInvestigation
	case maint > 0 && maint > other+invest:
		return WorkTypeMaintenance
	}
	return WorkTypeFeature
}
