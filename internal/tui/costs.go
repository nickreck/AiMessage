package tui

import (
	"fmt"
	"strings"

	"github.com/nickreck/agentctl/internal/money"
	"github.com/nickreck/agentctl/internal/usage"
)

func (m Model) writeCosts(c *canvas) {
	width := min(m.bodyWidth(), 100)
	t := m.month.Totals
	c.writeln(titleStyle.Render(m.month.From.Format("January 2006")) + "   " + shortSpend(t))
	c.writeln(dimStyle.Render(fmt.Sprintf("%s input  ·  %s output  ·  %s cached",
		money.FormatTokens(t.Input), money.FormatTokens(t.Output), money.FormatTokens(t.Cached))))
	c.writeln("")
	section := func(title string, rows []usage.Breakdown, keyWidth int) {
		lines := []string{titleStyle.Render(title)}
		if len(rows) == 0 {
			lines = append(lines, faintStyle.Render("nothing recorded yet"))
		}
		for _, r := range rows {
			lines = append(lines, pad(r.Key, keyWidth)+"  "+spendLine(r.Totals))
		}
		c.writeln(panelStyle.Width(width).Render(strings.Join(lines, "\n")))
	}
	section("By agent", m.month.ByProvider, 16)
	section("By model", m.month.ByModel, 28)
	if bodyHeight(m.height)-len(c.lines) > len(m.month.Daily)+2 {
		section("By day", m.month.Daily, 12)
	}
}
