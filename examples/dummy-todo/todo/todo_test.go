package todo

import (
	"errors"
	"reflect"
	"testing"
)

func TestAddAssignsIncreasingIDsAndTrims(t *testing.T) {
	s := New()
	a, err := s.Add("  buy milk  ")
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if a.ID != 1 || a.Title != "buy milk" || a.Done {
		t.Fatalf("first item = %+v", a)
	}
	b, err := s.Add("walk dog")
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if b.ID != 2 {
		t.Fatalf("second ID = %d, want 2", b.ID)
	}
}

func TestAddRejectsBlankTitle(t *testing.T) {
	for _, title := range []string{"", "   ", "\t\n"} {
		s := New()
		if _, err := s.Add(title); !errors.Is(err, ErrEmptyTitle) {
			t.Errorf("Add(%q) err = %v, want ErrEmptyTitle", title, err)
		}
		if got := s.List(); len(got) != 0 {
			t.Errorf("Add(%q) stored %v", title, got)
		}
	}
}

func TestListReturnsCopyInOrder(t *testing.T) {
	s := New()
	s.Add("one")
	s.Add("two")
	got := s.List()
	want := []Item{{ID: 1, Title: "one"}, {ID: 2, Title: "two"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("List = %+v, want %+v", got, want)
	}
	got[0].Title = "changed"
	if s.List()[0].Title != "one" {
		t.Fatal("mutating the returned slice changed the store")
	}
}

func TestListEmpty(t *testing.T) {
	if got := New().List(); len(got) != 0 {
		t.Fatalf("List on empty store = %+v", got)
	}
}

func TestDone(t *testing.T) {
	s := New()
	s.Add("one")
	it, err := s.Done(1)
	if err != nil {
		t.Fatalf("Done: %v", err)
	}
	if !it.Done {
		t.Fatalf("returned item not done: %+v", it)
	}
	if !s.List()[0].Done {
		t.Fatal("store item not marked done")
	}
	// Marking again is fine.
	if _, err := s.Done(1); err != nil {
		t.Fatalf("second Done: %v", err)
	}
}

func TestDoneNotFound(t *testing.T) {
	s := New()
	s.Add("one")
	if _, err := s.Done(99); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Done(99) err = %v, want ErrNotFound", err)
	}
	if _, err := New().Done(1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Done on empty store err = %v, want ErrNotFound", err)
	}
}

func TestRemoveKeepsOrderAndIDsAreNotReused(t *testing.T) {
	s := New()
	s.Add("one")
	s.Add("two")
	s.Add("three")
	it, err := s.Remove(2)
	if err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if it.Title != "two" {
		t.Fatalf("removed %+v, want title two", it)
	}
	want := []Item{{ID: 1, Title: "one"}, {ID: 3, Title: "three"}}
	if got := s.List(); !reflect.DeepEqual(got, want) {
		t.Fatalf("after remove List = %+v, want %+v", got, want)
	}
	next, err := s.Add("four")
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if next.ID != 4 {
		t.Fatalf("ID after remove = %d, want 4", next.ID)
	}
}

func TestRemoveNotFound(t *testing.T) {
	s := New()
	s.Add("one")
	if _, err := s.Remove(0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Remove(0) err = %v, want ErrNotFound", err)
	}
	if got := s.List(); len(got) != 1 {
		t.Fatalf("failed remove changed the store: %+v", got)
	}
}
