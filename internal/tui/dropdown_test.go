package tui

import "testing"

func catalogFixture() dropdown {
	return dropdown{items: []ddItem{
		{label: "Claude Code", group: "claude", kind: itemHeader},
		{label: "opus", value: "claude\x00opus", group: "claude"},
		{label: "sonnet", value: "claude\x00sonnet", group: "claude"},
		{label: "Other Claude Code model…", value: "claude", group: "claude", kind: itemOther},
		{label: "Grok Build", group: "grok", kind: itemHeader},
		{label: "grok-4.7", value: "grok\x00grok-4.7", group: "grok"},
	}}
}

func TestDropdownSkipsHeaders(t *testing.T) {
	d := catalogFixture()
	d.clampCursor()
	item, ok := d.current()
	if !ok || item.label != "opus" {
		t.Fatalf("first = %+v", item)
	}
	d.move(1)
	d.move(1)
	d.move(1)
	item, _ = d.current()
	if item.label != "grok-4.7" {
		t.Fatalf("after moves = %+v", item)
	}
	d.move(1)
	item, _ = d.current()
	if item.label != "grok-4.7" {
		t.Fatalf("moved past end = %+v", item)
	}
}

func TestDropdownFilterKeepsGroupHeader(t *testing.T) {
	d := catalogFixture()
	d.setFilter("grok")
	vis := d.visible()
	if len(vis) != 2 || d.items[vis[0]].kind != itemHeader || d.items[vis[1]].label != "grok-4.7" {
		t.Fatalf("visible = %v", vis)
	}
	item, ok := d.current()
	if !ok || item.label != "grok-4.7" {
		t.Fatalf("current = %+v", item)
	}
}

func TestDropdownSelectValue(t *testing.T) {
	d := catalogFixture()
	if !d.selectValue("claude\x00sonnet") {
		t.Fatal("not found")
	}
	item, _ := d.current()
	if item.label != "sonnet" {
		t.Fatalf("current = %+v", item)
	}
}
