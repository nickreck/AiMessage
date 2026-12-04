package tui

import (
	"fmt"

	"github.com/nickreck/agentctl/internal/money"
)

func (m Model) writeCosts(c *canvas) {
	c.writeln(fmt.Sprintf("%s  %s", titleStyle.Render("This month"), m.month.From.Format("January 2006")))
	c.writeln(spendLine(m.month.Totals))
	c.writeln(fmt.Sprintf("Input %s   Output %s   Cached %s",
		money.FormatTokens(m.month.Totals.Input), money.FormatTokens(m.month.Totals.Output), money.FormatTokens(m.month.Totals.Cached)))
	c.writeln("")
	c.writeln("By provider")
	for _, row := range m.month.ByProvider {
		c.writeln(fmt.Sprintf("  %-16s %s", row.Key, spendLine(row.Totals)))
	}
	c.writeln("")
	c.writeln("By model")
	for _, row := range m.month.ByModel {
		c.writeln(fmt.Sprintf("  %-32s %s", trim(row.Key, 32), spendLine(row.Totals)))
	}
	c.writeln("")
	c.writeln("By day")
	for _, row := range m.month.Daily {
		c.writeln(fmt.Sprintf("  %-12s %s", row.Key, spendLine(row.Totals)))
	}
}
