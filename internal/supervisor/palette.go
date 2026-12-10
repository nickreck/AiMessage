package supervisor

// Palette is the agentctl interface palette. The TUI and the tmux status bar
// both use it, so an attached terminal matches the rest of the app.
type Palette struct {
	Accent string
	Muted  string
	Faint  string
	Bar    string
	OK     string
	Warn   string
	Err    string
}

var (
	DarkPalette = Palette{
		Accent: "#A49BFF",
		Muted:  "#A0A4AB",
		Faint:  "#4A4D53",
		Bar:    "#2E2A52",
		OK:     "#4AC26B",
		Warn:   "#E3B341",
		Err:    "#FF7B72",
	}
	LightPalette = Palette{
		Accent: "#5A4FCF",
		Muted:  "#5F6368",
		Faint:  "#B4B7BD",
		Bar:    "#ECEAFD",
		OK:     "#1A7F37",
		Warn:   "#9A6700",
		Err:    "#CF222E",
	}
)

func (t Theme) Palette() Palette {
	if t.Dark {
		return DarkPalette
	}
	return LightPalette
}
