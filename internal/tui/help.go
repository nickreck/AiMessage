package tui

import (
	"github.com/charmbracelet/bubbles/key"
)

func (m Model) writeHelp(c *canvas) {
	c.writeln(titleStyle.Render("Help  ·  " + m.scopeName()))
	c.writeln(dimStyle.Render("F1 opens help from anywhere, including while typing. Esc closes it. ctrl+c always quits."))
	c.writeln("")
	current := m.scopeName()
	var others []scopeDef
	var currentScope scopeDef
	for _, scope := range m.keys.Scopes() {
		if scope.name == current {
			currentScope = scope
			continue
		}
		others = append(others, scope)
	}
	if currentScope.name != "" {
		c.writeln(titleStyle.Render(currentScope.name))
		m.writeFullHelp(c, m.keys.Bindings(currentScope.ids...))
		c.writeln("")
	}
	for _, scope := range others {
		binds := m.keys.Bindings(scope.ids...)
		if len(binds) == 0 {
			continue
		}
		m.help.Width = m.width
		line := m.help.ShortHelpView(binds)
		c.writeln(titleStyle.Render(scope.name) + "  " + line)
	}
	c.writeln("")
	c.writeln(dimStyle.Render("esc close"))
}

func (m Model) writeFullHelp(c *canvas, binds []key.Binding) {
	if len(binds) == 0 {
		c.writeln(dimStyle.Render("  no keys"))
		return
	}
	m.help.Width = 0
	view := m.help.FullHelpView([][]key.Binding{binds})
	for _, line := range splitLines(view) {
		c.writeln(line)
	}
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	out := []string{}
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}
