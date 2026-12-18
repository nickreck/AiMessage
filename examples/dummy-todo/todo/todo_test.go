package todo

import (
	"errors"
	"fmt"
	"sync"
	"testing"
)

func TestAddAssignsIncreasingIDsAndTrimsTitle(t *testing.T) {
	s := New()

	first, err := s.Add("  Buy milk  ")
	if err != nil {
		t.Fatalf("Add: unexpected error: %v", err)
	}
	if first.ID != 1 || first.Title != "Buy milk" || first.Done {
		t.Fatalf("first item = %+v, want {ID:1 Title:%q Done:false}", first, "Buy milk")
	}

	second, err := s.Add("Walk dog")
	if err != nil {
		t.Fatalf("Add: unexpected error: %v", err)
	}
	if second.ID != 2 {
		t.Fatalf("second ID = %d, want 2", second.ID)
	}
}

func TestAddRejectsBlankTitle(t *testing.T) {
	for _, title := range []string{"", "   ", "\t\n"} {
		t.Run(fmt.Sprintf("%q", title), func(t *testing.T) {
			s := New()
			_, err := s.Add(title)
			if !errors.Is(err, ErrEmptyTitle) {
				t.Fatalf("Add(%q) error = %v, want ErrEmptyTitle", title, err)
			}
			if got := s.List(); len(got) != 0 {
				t.Fatalf("List after rejected add = %+v, want empty", got)
			}
		})
	}
}

func TestListReturnsItemsInInsertionOrder(t *testing.T) {
	s := New()
	if got := s.List(); len(got) != 0 {
		t.Fatalf("List on new store = %+v, want empty", got)
	}

	for _, title := range []string{"a", "b", "c"} {
		if _, err := s.Add(title); err != nil {
			t.Fatalf("Add(%q): %v", title, err)
		}
	}

	got := s.List()
	want := []Item{{ID: 1, Title: "a"}, {ID: 2, Title: "b"}, {ID: 3, Title: "c"}}
	if len(got) != len(want) {
		t.Fatalf("List = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("List[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestListReturnsCopy(t *testing.T) {
	s := New()
	if _, err := s.Add("original"); err != nil {
		t.Fatal(err)
	}

	got := s.List()
	got[0].Title = "mutated"

	if again := s.List(); again[0].Title != "original" {
		t.Fatalf("store changed through List result: %+v", again)
	}
}

func TestDoneMarksItemAndKeepsOthers(t *testing.T) {
	s := New()
	for _, title := range []string{"a", "b"} {
		if _, err := s.Add(title); err != nil {
			t.Fatal(err)
		}
	}

	item, err := s.Done(2)
	if err != nil {
		t.Fatalf("Done(2): unexpected error: %v", err)
	}
	if item.ID != 2 || item.Title != "b" || !item.Done {
		t.Fatalf("Done(2) returned %+v, want done item b", item)
	}

	got := s.List()
	if got[0].Done {
		t.Fatalf("item 1 should still be open: %+v", got[0])
	}
	if !got[1].Done {
		t.Fatalf("item 2 should be done: %+v", got[1])
	}
}

func TestDoneIsIdempotent(t *testing.T) {
	s := New()
	if _, err := s.Add("a"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Done(1); err != nil {
		t.Fatalf("first Done: %v", err)
	}
	item, err := s.Done(1)
	if err != nil {
		t.Fatalf("second Done: unexpected error: %v", err)
	}
	if !item.Done {
		t.Fatalf("second Done returned %+v, want Done=true", item)
	}
}

func TestDoneUnknownIDReturnsNotFound(t *testing.T) {
	for _, id := range []int{0, -1, 2, 99} {
		t.Run(fmt.Sprint(id), func(t *testing.T) {
			s := New()
			if _, err := s.Add("only"); err != nil {
				t.Fatal(err)
			}
			_, err := s.Done(id)
			if !errors.Is(err, ErrNotFound) {
				t.Fatalf("Done(%d) error = %v, want ErrNotFound", id, err)
			}
		})
	}
}

func TestIDsAreNotReusedAfterDone(t *testing.T) {
	s := New()
	if _, err := s.Add("a"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Done(1); err != nil {
		t.Fatal(err)
	}
	next, err := s.Add("b")
	if err != nil {
		t.Fatal(err)
	}
	if next.ID != 2 {
		t.Fatalf("next ID = %d, want 2", next.ID)
	}
}

func TestStoresAreIndependent(t *testing.T) {
	a, b := New(), New()
	if _, err := a.Add("only in a"); err != nil {
		t.Fatal(err)
	}
	if got := b.List(); len(got) != 0 {
		t.Fatalf("store b saw items from store a: %+v", got)
	}
}

func TestConcurrentAddsAreSafe(t *testing.T) {
	s := New()
	const n = 50

	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.Add("task"); err != nil {
				t.Errorf("Add: %v", err)
			}
		}()
	}
	wg.Wait()

	items := s.List()
	if len(items) != n {
		t.Fatalf("got %d items, want %d", len(items), n)
	}
	seen := make(map[int]bool, n)
	for _, it := range items {
		if seen[it.ID] {
			t.Fatalf("duplicate ID %d", it.ID)
		}
		seen[it.ID] = true
	}
}
