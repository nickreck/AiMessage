//go:build integration

package store

import (
	"database/sql"
	"errors"
	"slices"
	"testing"
	"time"
)

func addLink(t *testing.T, s *Store, l ItemLink) ItemLink {
	t.Helper()
	got, err := s.AddLink(l)
	if err != nil {
		t.Fatalf("adding %+v: %v", l, err)
	}
	return got
}

func link(id, kind, from, to string) ItemLink {
	return ItemLink{ID: id, Kind: kind, FromKind: "commission", FromID: from, ToKind: "errand", ToID: to, State: LinkSuggested, Source: LinkSourceHaiku}
}

func linkIDs(ls []ItemLink) []string {
	ids := make([]string, len(ls))
	for i, l := range ls {
		ids[i] = l.ID
	}
	return ids
}

func sameIDs(got []ItemLink, want ...string) bool {
	return slices.Equal(linkIDs(got), want)
}

func TestLinkRoundTrip(t *testing.T) {
	s := openTest(t)
	l := link("l1", LinkBuildsOn, "a", "b")
	l.Reason, l.Model = "extends the export", "haiku"
	added := addLink(t, s, l)
	if added.Pair != "a|b" || added.CreatedAt.IsZero() || added.ConfirmedAt != nil {
		t.Fatalf("added = %+v", added)
	}
	got, err := s.GetLink("l1")
	switch {
	case err != nil:
		t.Fatal(err)
	case got.Kind != LinkBuildsOn || got.FromKind != "commission" || got.FromID != "a" || got.ToKind != "errand" || got.ToID != "b":
		t.Fatalf("ends = %+v", got)
	case got.Pair != "a|b" || got.State != LinkSuggested || got.Source != LinkSourceHaiku || got.Reason != "extends the export" || got.Model != "haiku":
		t.Fatalf("fields = %+v", got)
	case !got.CreatedAt.Equal(added.CreatedAt) || got.ConfirmedAt != nil:
		t.Fatalf("times = %+v, added %+v", got, added)
	}

	owner := link("l2", LinkRelatedTo, "c", "a")
	owner.State, owner.Source = LinkConfirmed, LinkSourceOwner
	if o := addLink(t, s, owner); o.Pair != "a|c" || o.ConfirmedAt == nil || !o.ConfirmedAt.Equal(o.CreatedAt) {
		t.Fatalf("an owner link = %+v", o)
	}
	if got, err := s.GetLink("l2"); err != nil || got.ConfirmedAt == nil || got.State != LinkConfirmed {
		t.Fatalf("the owner link read back = %+v, %v", got, err)
	}
	addLink(t, s, link("l3", LinkRelatedTo, "x", "y"))

	if got, err := s.LinksOf("a"); err != nil || !sameIDs(got, "l1", "l2") {
		t.Fatalf("links of a = %v, %v", linkIDs(got), err)
	}
	if got, err := s.LinksOf("b"); err != nil || !sameIDs(got, "l1") {
		t.Fatalf("links of b (the to end) = %v, %v", linkIDs(got), err)
	}
	if got, err := s.LinksOf("nobody"); err != nil || len(got) != 0 {
		t.Fatalf("links of an unlinked item = %v, %v", linkIDs(got), err)
	}
	if got, err := s.ListLinks(); err != nil || !sameIDs(got, "l1", "l2", "l3") {
		t.Fatalf("all links = %v, %v", linkIDs(got), err)
	}
	if _, err := s.GetLink("nope"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("a missing link = %v", err)
	}
}

// A pair links once, whatever the kind or the direction.
func TestLinkPairIsUnique(t *testing.T) {
	s := openTest(t)
	addLink(t, s, link("l1", LinkBuildsOn, "a", "b"))
	for name, l := range map[string]ItemLink{
		"same":           link("l2", LinkBuildsOn, "a", "b"),
		"reversed":       link("l3", LinkBuildsOn, "b", "a"),
		"other kind":     link("l4", LinkRelatedTo, "a", "b"),
		"other kind rev": link("l5", LinkRelatedTo, "b", "a"),
	} {
		if _, err := s.AddLink(l); !errors.Is(err, ErrLinkExists) {
			t.Fatalf("%s: %v, want ErrLinkExists", name, err)
		}
	}
	if got, err := s.ListLinks(); err != nil || !sameIDs(got, "l1") {
		t.Fatalf("links = %v, %v", linkIDs(got), err)
	}
}

func TestAddLinkRefusesBadLinks(t *testing.T) {
	s := openTest(t)
	for name, change := range map[string]func(*ItemLink){
		"self link":  func(l *ItemLink) { l.ToID = l.FromID },
		"no id":      func(l *ItemLink) { l.ID = "" },
		"no from":    func(l *ItemLink) { l.FromID = "" },
		"no to kind": func(l *ItemLink) { l.ToKind = "" },
		"bad kind":   func(l *ItemLink) { l.Kind = "blocks" },
		"bad state":  func(l *ItemLink) { l.State = "maybe" },
		"bad source": func(l *ItemLink) { l.Source = "gpt" },
	} {
		l := link("l1", LinkBuildsOn, "a", "b")
		change(&l)
		if _, err := s.AddLink(l); err == nil || errors.Is(err, ErrLinkExists) {
			t.Fatalf("%s: %v, want a refusal", name, err)
		}
	}
	if got, err := s.ListLinks(); err != nil || len(got) != 0 {
		t.Fatalf("a refused link was stored: %v, %v", linkIDs(got), err)
	}
}

func TestConfirmLinkOnce(t *testing.T) {
	s := openTest(t)
	addLink(t, s, link("l1", LinkRelatedTo, "a", "b"))
	at := time.UnixMilli(1_700_000_000_000)
	got, changed, err := s.ConfirmLink("l1", at)
	if err != nil || !changed || got.State != LinkConfirmed || got.ConfirmedAt == nil || !got.ConfirmedAt.Equal(at) {
		t.Fatalf("first confirm = %+v, %v, %v", got, changed, err)
	}
	again, changed, err := s.ConfirmLink("l1", at.Add(time.Hour))
	if err != nil || changed || again.State != LinkConfirmed || !again.ConfirmedAt.Equal(at) {
		t.Fatalf("second confirm = %+v, %v, %v", again, changed, err)
	}
	if _, _, err := s.ConfirmLink("nope", at); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("confirming a missing link = %v", err)
	}
}

func TestDeleteLink(t *testing.T) {
	s := openTest(t)
	addLink(t, s, link("l1", LinkRelatedTo, "a", "b"))
	addLink(t, s, link("l2", LinkRelatedTo, "a", "c"))
	if err := s.DeleteLink("l1"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.ListLinks(); err != nil || !sameIDs(got, "l2") {
		t.Fatalf("after delete = %v, %v", linkIDs(got), err)
	}
	if err := s.DeleteLink("l1"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("deleting a missing link = %v", err)
	}
	addLink(t, s, link("l3", LinkBuildsOn, "a", "b"))
	if got, err := s.LinksOf("b"); err != nil || !sameIDs(got, "l3") {
		t.Fatalf("a deleted pair links again: %v, %v", linkIDs(got), err)
	}
}

func TestDeleteLinksOf(t *testing.T) {
	s := openTest(t)
	addLink(t, s, link("l1", LinkBuildsOn, "a", "b"))
	addLink(t, s, link("l2", LinkRelatedTo, "c", "a"))
	addLink(t, s, link("l3", LinkRelatedTo, "b", "c"))
	if err := s.DeleteLinksOf("a"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.ListLinks(); err != nil || !sameIDs(got, "l3") {
		t.Fatalf("after deleting a's links = %v, %v", linkIDs(got), err)
	}
}

func TestDeleteWorkRemovesItsLinks(t *testing.T) {
	s := workStore(t)
	addLink(t, s, link("l1", LinkBuildsOn, "w1", "b"))
	addLink(t, s, link("l2", LinkRelatedTo, "c", "w1"))
	addLink(t, s, link("l3", LinkRelatedTo, "b", "c"))
	if err := s.DeleteWork("w1"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.ListLinks(); err != nil || !sameIDs(got, "l3") {
		t.Fatalf("after deleting w1 = %v, %v", linkIDs(got), err)
	}
}

// A database from before item_links opens and gains the table.
func TestItemLinksMigrate(t *testing.T) {
	path := seedDB(t, migrations[:migrationIndex(t, "CREATE TABLE IF NOT EXISTS item_links")])
	for i := range 2 {
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			addLink(t, s, link("l1", LinkBuildsOn, "a", "b"))
		}
		if got, err := s.LinksOf("a"); err != nil || !sameIDs(got, "l1") {
			t.Fatalf("open %d: %v, %v", i, linkIDs(got), err)
		}
		_ = s.Close()
	}
}

// The item_links migration may run again on a database that already has the table: another
// migration landing at its index moves it to the next version, which a database that ran it re-runs.
func TestItemLinksMigrationRunsTwice(t *testing.T) {
	i := migrationIndex(t, "CREATE TABLE IF NOT EXISTS item_links")
	path := seedDB(t, append(slices.Clone(migrations[:i+1]), migrations[i]))
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	addLink(t, s, link("l1", LinkBuildsOn, "a", "b"))
	if got, err := s.LinksOf("a"); err != nil || !sameIDs(got, "l1") {
		t.Fatalf("%v, %v", linkIDs(got), err)
	}
}
