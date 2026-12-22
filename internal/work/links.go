package work

import "github.com/nickreck/guild/internal/store"

// The directions of a linked item, as seen from the work item whose related_work lists it.
const (
	// LinkedBuildsOn: this work item builds on the linked item.
	LinkedBuildsOn = "builds_on"
	// LinkedBuiltOnBy: the linked item builds on this work item.
	LinkedBuiltOnBy = "built_on_by"
	// LinkedRelatedTo: the two relate, either way.
	LinkedRelatedTo = "related_to"
)

// LinkedWork is a commission or errand linked to the work item, as related_work lists it: finished
// items included.
type LinkedWork struct {
	LinkID string `json:"link_id"`
	// Kind is the link's kind: builds_on or related_to.
	Kind string `json:"kind"`
	// State is suggested (by the cheap model, not yet kept by the owner) or confirmed.
	State string `json:"state"`
	// Direction is LinkedBuildsOn, LinkedBuiltOnBy or LinkedRelatedTo.
	Direction string `json:"direction"`
	// ItemKind is commission or errand.
	ItemKind string `json:"item_kind"`
	ItemID   string `json:"item_id"`
	Title    string `json:"title"`
	Status   string `json:"status"`
	// Summary is the linked item's objective or prompt, clipped.
	Summary string `json:"summary"`
	PRURL   string `json:"pr_url"`
	// PlanExcerpt is a linked commission's current plan, clipped; empty for an errand.
	PlanExcerpt string `json:"plan_excerpt"`
}

// LinkDirection is the direction of a link of kind from fromID, as seen from the item selfID.
func LinkDirection(kind, fromID, selfID string) string {
	switch {
	case kind != store.LinkBuildsOn:
		return LinkedRelatedTo
	case fromID == selfID:
		return LinkedBuildsOn
	default:
		return LinkedBuiltOnBy
	}
}
