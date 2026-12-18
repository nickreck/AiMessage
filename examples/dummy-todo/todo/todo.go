// Package todo holds an in-memory list of todo items.
//
// The store lives only as long as the value returned by New. Nothing is
// written to disk, so a todo added in one process is gone in the next.
package todo

import (
	"errors"
	"strings"
)

// ErrEmptyTitle is returned by Add when the title is blank after trimming.
var ErrEmptyTitle = errors.New("title is empty")

// ErrNotFound is returned when no item has the requested ID.
var ErrNotFound = errors.New("todo not found")

// Item is a single todo.
type Item struct {
	ID    int
	Title string
	Done  bool
}

// Store is an in-memory todo list. The zero value is not usable; call New.
type Store struct {
	next  int
	items []Item
}

// New returns an empty store. IDs start at 1 and are never reused.
func New() *Store {
	return &Store{next: 1}
}

// Add appends a todo with the trimmed title and returns it.
func (s *Store) Add(title string) (Item, error) {
	t := strings.TrimSpace(title)
	if t == "" {
		return Item{}, ErrEmptyTitle
	}
	it := Item{ID: s.next, Title: t}
	s.next++
	s.items = append(s.items, it)
	return it, nil
}

// List returns a copy of all items in the order they were added.
func (s *Store) List() []Item {
	out := make([]Item, len(s.items))
	copy(out, s.items)
	return out
}

// Done marks the item with the given ID as done. Marking a done item again
// is not an error.
func (s *Store) Done(id int) (Item, error) {
	i := s.index(id)
	if i < 0 {
		return Item{}, ErrNotFound
	}
	s.items[i].Done = true
	return s.items[i], nil
}

// Remove deletes the item with the given ID and returns it.
func (s *Store) Remove(id int) (Item, error) {
	i := s.index(id)
	if i < 0 {
		return Item{}, ErrNotFound
	}
	it := s.items[i]
	s.items = append(s.items[:i], s.items[i+1:]...)
	return it, nil
}

func (s *Store) index(id int) int {
	for i, it := range s.items {
		if it.ID == id {
			return i
		}
	}
	return -1
}
