package daemon

// noFacts is the five yes/no facts of an answer_worker call, all false.
func noFacts() map[string]any {
	return map[string]any{"changes_acceptance_or_scope": false, "irreversible_or_external": false, "security_relevant": false, "adds_cost": false, "owner_preference_only": false}
}
