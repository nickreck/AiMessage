//go:build integration

package sessions

import (
	"errors"
	"testing"

	"github.com/nickreck/guild/internal/store"
)

// Builders and reviewers keep the model their work item routed them to: the change is refused
// before anything is looked up or relaunched, and their record is left as it was.
func TestChangeModelRefusesBuildersAndReviewers(t *testing.T) {
	for _, role := range []string{RoleWorker, RoleReviewer} {
		m, _ := newTestManager(t)
		rec := store.Session{ID: "s-" + role, Role: role, WorkID: "w1", Tool: "claude", Model: "opus", ProviderSession: "p1", Status: StatusWaiting}
		if err := m.store.SaveSession(rec); err != nil {
			t.Fatal(err)
		}
		for _, tool := range []string{"", "claude", "grok"} {
			if _, err := m.ChangeModel(rec.ID, "haiku", tool, false, ""); !errors.Is(err, ErrRestricted) {
				t.Fatalf("%s, tool %q: want ErrRestricted, got %v", role, tool, err)
			}
		}
		got, err := m.store.GetSession(rec.ID)
		if err != nil || got.Model != "opus" || got.ProviderSession != "p1" {
			t.Fatalf("%s is unchanged: %+v %v", role, got, err)
		}
	}
}

// An unknown session is not a restriction: the caller gets the lookup error.
func TestChangeModelOfAnUnknownSessionIsNotRestricted(t *testing.T) {
	m, _ := newTestManager(t)
	if _, err := m.ChangeModel("nope", "haiku", "", false, ""); err == nil || errors.Is(err, ErrRestricted) {
		t.Fatalf("%v", err)
	}
}
