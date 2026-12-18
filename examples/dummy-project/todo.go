// Package main is a tiny in-memory todo list used as a sandbox project
// for trying out AiMessage.
package main

import (
	"errors"
	"fmt"
)

// Item is a single todo entry.
type Item struct {
	ID    int
	Title string
	Done  bool
}

// List holds todo items in memory.
type List struct {
	items  []Item
	nextID int
}

// NewList returns an empty list.
func NewList() *List {
	return &List{nextID: 1}
}

// Add appends a new open item and returns it.
func (l *List) Add(title string) (Item, error) {
	if title == "" {
		return Item{}, errors.New("title must not be empty")
	}
	item := Item{ID: l.nextID, Title: title}
	l.nextID++
	l.items = append(l.items, item)
	return item, nil
}

// Complete marks the item with the given ID as done.
func (l *List) Complete(id int) error {
	for i := range l.items {
		if l.items[i].ID == id {
			l.items[i].Done = true
			return nil
		}
	}
	return fmt.Errorf("no item with id %d", id)
}

// Items returns a copy of all items in insertion order.
func (l *List) Items() []Item {
	out := make([]Item, len(l.items))
	copy(out, l.items)
	return out
}

// Open returns only the items that are not done yet.
func (l *List) Open() []Item {
	var out []Item
	for _, it := range l.items {
		if !it.Done {
			out = append(out, it)
		}
	}
	return out
}

// Greeting returns a friendly line for the given name.
// TODO(demo): an empty name should fall back to "world" but currently does not.
func Greeting(name string) string {
	return fmt.Sprintf("Hello, %s!", name)
}
