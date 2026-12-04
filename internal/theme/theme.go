// Package theme reads the outer terminal's colors before the TUI takes over
// the screen, so agent sessions can be styled to match.
package theme

import (
	"os"
	"strings"

	"github.com/mattn/go-isatty"
	"github.com/muesli/termenv"
	"github.com/nickreck/agentctl/internal/supervisor"
)

func Detect() supervisor.Theme {
	if !isatty.IsTerminal(os.Stdout.Fd()) {
		return supervisor.Theme{Dark: true}
	}
	out := termenv.NewOutput(os.Stdout)
	t := supervisor.Theme{Dark: out.HasDarkBackground()}
	t.FG = hex(out.ForegroundColor())
	t.BG = hex(out.BackgroundColor())
	return t
}

func hex(c termenv.Color) string {
	rgb, ok := c.(termenv.RGBColor)
	if !ok {
		return ""
	}
	s := strings.ToLower(string(rgb))
	if len(s) != 7 || !strings.HasPrefix(s, "#") {
		return ""
	}
	return s
}
