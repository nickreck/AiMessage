package tui

import "strings"

type itemKind int

const (
	itemOption itemKind = iota
	itemHeader
	itemOther
	itemNote
)

type ddItem struct {
	label  string
	detail string
	value  string
	group  string
	kind   itemKind
}

func (i ddItem) selectable() bool { return i.kind == itemOption || i.kind == itemOther }

// dropdown is a filterable list that opens under a form field.
type dropdown struct {
	items  []ddItem
	cursor int
	filter string
	open   bool
}

// visible returns item indexes that match the filter. Group headers stay
// visible while at least one of their options matches.
func (d dropdown) visible() []int {
	q := strings.ToLower(strings.TrimSpace(d.filter))
	var out []int
	matches := func(item ddItem) bool {
		if q == "" {
			return true
		}
		return strings.Contains(strings.ToLower(item.label), q) || strings.Contains(strings.ToLower(item.detail), q)
	}
	for i, item := range d.items {
		switch item.kind {
		case itemHeader:
			if q == "" {
				out = append(out, i)
				continue
			}
			for _, other := range d.items {
				if other.group == item.group && other.kind == itemOption && matches(other) {
					out = append(out, i)
					break
				}
			}
		case itemNote:
			if q == "" {
				out = append(out, i)
			}
		case itemOther:
			if q == "" || matches(item) || strings.Contains("other", q) {
				out = append(out, i)
			}
		default:
			if matches(item) {
				out = append(out, i)
			}
		}
	}
	return out
}

func (d *dropdown) clampCursor() {
	vis := d.visible()
	if len(vis) == 0 {
		d.cursor = 0
		return
	}
	if d.cursor >= len(vis) {
		d.cursor = len(vis) - 1
	}
	if d.cursor < 0 {
		d.cursor = 0
	}
	if !d.items[vis[d.cursor]].selectable() {
		d.move(1)
		if !d.items[vis[d.cursor]].selectable() {
			d.move(-1)
		}
	}
}

func (d *dropdown) move(delta int) {
	vis := d.visible()
	if len(vis) == 0 || delta == 0 {
		return
	}
	i := d.cursor + delta
	if i < 0 {
		i = 0
	}
	if i >= len(vis) {
		i = len(vis) - 1
	}
	step := 1
	if delta < 0 {
		step = -1
	}
	for {
		if d.items[vis[i]].selectable() {
			d.cursor = i
			return
		}
		i += step
		if i < 0 || i >= len(vis) {
			return
		}
	}
}

func (d *dropdown) toStart() {
	d.cursor = 0
	d.clampCursor()
}

func (d *dropdown) toEnd() {
	vis := d.visible()
	if len(vis) == 0 {
		d.cursor = 0
		return
	}
	d.cursor = len(vis) - 1
	if !d.items[vis[d.cursor]].selectable() {
		d.move(-1)
	}
}

func (d dropdown) current() (ddItem, bool) {
	vis := d.visible()
	if d.cursor < 0 || d.cursor >= len(vis) {
		return ddItem{}, false
	}
	item := d.items[vis[d.cursor]]
	return item, item.selectable()
}

func (d *dropdown) selectValue(value string) bool {
	d.filter = ""
	for pos, i := range d.visible() {
		if d.items[i].value == value && d.items[i].selectable() {
			d.cursor = pos
			return true
		}
	}
	return false
}

func (d *dropdown) setFilter(f string) {
	d.filter = f
	d.cursor = 0
	d.clampCursor()
}

func (d *dropdown) close() {
	d.open = false
	d.filter = ""
}
