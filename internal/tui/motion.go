package tui

import tea "github.com/charmbracelet/bubbletea"

// moved reports whether msg was a list motion. A bare g on the standard
// preset waits for a second g, which jumps to the top.
func (m *Model) moved(msg tea.KeyMsg) bool {
	id, ok := m.matchMotion(msg, true)
	if !ok {
		return false
	}
	if id != "" {
		m.applyListMotion(id)
	}
	return true
}

func (m *Model) matchMotion(msg tea.KeyMsg, leader bool) (string, bool) {
	if m.leader == "g" {
		m.leader = ""
		if msg.String() == "g" {
			return "top", true
		}
	} else if leader && msg.String() == "g" && m.keys.Preset == "standard" && !m.keys.bound("g") {
		m.leader = "g"
		return "", true
	}
	if id := m.keys.Match(msg, "up", "down", "page_up", "page_down", "half_up", "half_down", "top", "bottom"); id != "" {
		return id, true
	}
	return "", false
}

func (m Model) pageSize() int {
	n := bodyHeight(m.height) - 4
	if n < 1 {
		return 1
	}
	return n
}

func (m *Model) applyListMotion(id string) {
	if m.screen == screenCreate {
		if dd := m.form.list(); dd != nil {
			m.moveDropdown(dd, id)
			return
		}
	}
	page := m.pageSize()
	half := max(1, page/2)
	switch id {
	case "up":
		m.moveCursor(-1)
	case "down":
		m.moveCursor(1)
	case "page_up":
		m.moveCursor(-page)
	case "page_down":
		m.moveCursor(page)
	case "half_up":
		m.moveCursor(-half)
	case "half_down":
		m.moveCursor(half)
	case "top":
		m.moveCursor(-1 << 20)
	case "bottom":
		m.moveCursor(1 << 20)
	}
}

func (m *Model) moveDropdown(dd *dropdown, id string) {
	page := m.pageSize()
	half := max(1, page/2)
	switch id {
	case "up":
		dd.move(-1)
	case "down":
		dd.move(1)
	case "page_up":
		dd.move(-page)
	case "page_down":
		dd.move(page)
	case "half_up":
		dd.move(-half)
	case "half_down":
		dd.move(half)
	case "top":
		dd.toStart()
	case "bottom":
		dd.toEnd()
	}
}

func (m Model) modalSession() bool {
	return m.keys.Preset == "standard"
}

// leaving is the vim "h" or the left arrow, used to step back on menus.
func (m Model) leaving(msg tea.KeyMsg) bool {
	if msg.String() == "left" {
		return true
	}
	return m.modalSession() && msg.String() == "h"
}
