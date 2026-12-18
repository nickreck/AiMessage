package main

import "testing"

func TestAddAssignsIncreasingIDs(t *testing.T) {
	l := NewList()
	a, err := l.Add("buy milk")
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	b, err := l.Add("walk dog")
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if a.ID != 1 || b.ID != 2 {
		t.Fatalf("got IDs %d and %d, want 1 and 2", a.ID, b.ID)
	}
}

func TestAddRejectsEmptyTitle(t *testing.T) {
	if _, err := NewList().Add(""); err == nil {
		t.Fatal("expected an error for an empty title")
	}
}

func TestCompleteMovesItemOutOfOpen(t *testing.T) {
	l := NewList()
	item, _ := l.Add("write tests")
	if err := l.Complete(item.ID); err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if open := l.Open(); len(open) != 0 {
		t.Fatalf("expected no open items, got %d", len(open))
	}
	if err := l.Complete(99); err == nil {
		t.Fatal("expected an error for an unknown id")
	}
}
