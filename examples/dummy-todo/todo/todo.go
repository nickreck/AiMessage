// Package todo holds an in-memory list of todo items.
//
// Nothing is persisted: a Store lives only as long as the process that
// created it. That is deliberate for this dummy app.
package todo

import (
	"errors"
	"strings"
	"sync"
)

// ErrEmptyTitle is returned when adding an item whose title is blank.
var ErrEmptyTitle = errors.New("title must not be empty")

// ErrNotFound is returned when an item ID does not exist in the store.
var ErrNotFound = errors.New("todo not found")

// Item is a single todo entry.
type Item struct {
	ID    int
	Title string
	Done  bool
}

// Store is an in-memory, concurrency-safe todo list. The zero value is not
// usable; create one with New.
type Store struct {
	mu    sync.Mutex
	next  int
	items []Item
}

// New returns an empty Store. IDs start at 1.
func New() *Store {
	return &Store{next: 1}
}

// Add appends a new, not-done item. Surrounding whitespace is trimmed from the
// title, and a title that is empty after trimming returns ErrEmptyTitle.
func (s *Store) Add(title string) (Item, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return Item{}, ErrEmptyTitle
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	item := Item{ID: s.next, Title: title}
	s.next++
	s.items = append(s.items, item)
	return item, nil
}

// List returns a copy of all items in the order they were added.
func (s *Store) List() []Item {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := make([]Item, len(s.items))
	copy(out, s.items)
	return out
}

// Done marks the item with the given ID as done and returns it. Marking an
// item that is already done is not an error. An unknown ID returns
// ErrNotFound.
func (s *Store) Done(id int) (Item, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i := range s.items {
		if s.items[i].ID == id {
			s.items[i].Done = true
			return s.items[i], nil
		}
	}
	return Item{}, ErrNotFound
}
