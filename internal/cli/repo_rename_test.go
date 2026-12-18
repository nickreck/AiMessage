package cli

import "testing"

func TestRepoRenameIsAVerbAndNeedsATitle(t *testing.T) {
	if !isRepoVerb("rename") {
		t.Fatal("rename must be a repo verb, not a repo name")
	}
	// Too few arguments fails before any daemon call.
	if err := repoCmd([]string{"rename", "proj"}); err == nil {
		t.Fatal("rename without a title or --clear must be a usage error")
	}
}
