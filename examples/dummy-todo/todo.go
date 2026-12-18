package main

import (
	"errors"
	"fmt"
	"strings"
)

// Item is one entry in the todo list.
type Item struct {
	Text string
	Done bool
}

// List is an in-memory todo list. It is not persisted anywhere, so a new
// process always starts with an empty list.
type List struct {
	items []Item
}

// ErrNoSuchItem is returned when an item number is out of range.
var ErrNoSuchItem = errors.New("no such item")

// Add appends a todo with the given text. Surrounding whitespace is trimmed,
// and empty text is rejected.
func (l *List) Add(text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return errors.New("todo text is empty")
	}
	l.items = append(l.items, Item{Text: text})
	return nil
}

// Items returns a copy of the list in insertion order.
func (l *List) Items() []Item {
	out := make([]Item, len(l.items))
	copy(out, l.items)
	return out
}

// Done marks item n (1-based) as done.
func (l *List) Done(n int) error {
	if n < 1 || n > len(l.items) {
		return fmt.Errorf("%w: %d (have %d)", ErrNoSuchItem, n, len(l.items))
	}
	l.items[n-1].Done = true
	return nil
}

// Format renders one item as a numbered line, e.g. "2. [x] buy milk".
func Format(n int, it Item) string {
	mark := " "
	if it.Done {
		mark = "x"
	}
	return fmt.Sprintf("%d. [%s] %s", n, mark, it.Text)
}
