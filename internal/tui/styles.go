package tui

import (
	"strings"

	"github.com/charmbracelet/bubbles/help"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// Colors adapt to the terminal background so text stays readable in light and dark themes.
var (
	colAccent = lipgloss.AdaptiveColor{Light: "#5A4FCF", Dark: "#A49BFF"}
	colMuted  = lipgloss.AdaptiveColor{Light: "#5F6368", Dark: "#A0A4AB"}
	colFaint  = lipgloss.AdaptiveColor{Light: "#B4B7BD", Dark: "#4A4D53"}
	colOK     = lipgloss.AdaptiveColor{Light: "#1A7F37", Dark: "#4AC26B"}
	colWarn   = lipgloss.AdaptiveColor{Light: "#9A6700", Dark: "#E3B341"}
	colErr    = lipgloss.AdaptiveColor{Light: "#CF222E", Dark: "#FF7B72"}
	colSelBg  = lipgloss.AdaptiveColor{Light: "#ECEAFD", Dark: "#2E2A52"}
)

var (
	titleStyle  = lipgloss.NewStyle().Bold(true)
	brandStyle  = lipgloss.NewStyle().Bold(true).Foreground(colAccent)
	accentStyle = lipgloss.NewStyle().Foreground(colAccent)
	dimStyle    = lipgloss.NewStyle().Foreground(colMuted)
	faintStyle  = lipgloss.NewStyle().Foreground(colFaint)
	okStyle     = lipgloss.NewStyle().Foreground(colOK)
	warnStyle   = lipgloss.NewStyle().Foreground(colWarn)
	errStyle    = lipgloss.NewStyle().Foreground(colErr)
	selStyle    = lipgloss.NewStyle().Background(colSelBg).Bold(true)
	colHeader   = lipgloss.NewStyle().Foreground(colMuted).Bold(true)
	panelStyle  = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(colFaint).Padding(0, 1)
	focusPanel  = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(colAccent).Padding(0, 1)
	buttonStyle = lipgloss.NewStyle().Padding(0, 2).Border(lipgloss.RoundedBorder()).BorderForeground(colFaint)
	buttonFocus = lipgloss.NewStyle().Padding(0, 2).Border(lipgloss.RoundedBorder()).BorderForeground(colAccent).Foreground(colAccent).Bold(true)
)

func newHelp() help.Model {
	h := help.New()
	h.ShortSeparator = "   "
	h.Styles.ShortKey = lipgloss.NewStyle().Foreground(colAccent).Bold(true)
	h.Styles.ShortDesc = lipgloss.NewStyle().Foreground(colMuted)
	h.Styles.ShortSeparator = lipgloss.NewStyle().Foreground(colFaint)
	h.Styles.FullKey = lipgloss.NewStyle().Foreground(colAccent).Bold(true)
	h.Styles.FullDesc = lipgloss.NewStyle().Foreground(colMuted)
	h.Styles.FullSeparator = lipgloss.NewStyle().Foreground(colFaint)
	h.Styles.Ellipsis = lipgloss.NewStyle().Foreground(colFaint)
	return h
}

// row renders a list row. Selected rows get a marker and a tinted background
// across the full width so the cursor is easy to find.
func row(text string, selected bool, width int) string {
	if !selected {
		return "  " + text
	}
	plain := ansi.Strip(text)
	pad := width - 2 - ansi.StringWidth(plain)
	if pad < 0 {
		pad = 0
	}
	return accentStyle.Render("▌ ") + selStyle.Render(plain+strings.Repeat(" ", pad))
}

func fit(s string, width int) string {
	if width <= 0 {
		return ""
	}
	return ansi.Truncate(s, width, "…")
}

// pad truncates or right-pads s to exactly width cells.
func pad(s string, width int) string {
	s = fit(s, width)
	if gap := width - ansi.StringWidth(s); gap > 0 {
		s += strings.Repeat(" ", gap)
	}
	return s
}

func rule(width int) string {
	if width < 1 {
		return ""
	}
	return faintStyle.Render(strings.Repeat("─", width))
}

func statusStyle(status string) lipgloss.Style {
	switch status {
	case "running":
		return okStyle
	case "waiting_for_input", "approval_required":
		return warnStyle
	case "failed":
		return errStyle
	case "initializing":
		return accentStyle
	default:
		return dimStyle
	}
}
