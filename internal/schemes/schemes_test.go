package schemes

import (
	"regexp"
	"testing"

	"github.com/nickreck/aimessage/internal/config"
)

func TestContrast(t *testing.T) {
	ratio, err := Contrast("#1C1B19", "#F7F5F2")
	if err != nil {
		t.Fatal(err)
	}
	if ratio < 4.5 {
		t.Fatalf("day scheme contrast %f", ratio)
	}
	if _, err := Contrast("nope", "#000000"); err == nil {
		t.Fatal("expected bad color")
	}
}

func TestBuiltinSchemesReadable(t *testing.T) {
	hexRE := regexp.MustCompile(`^#[0-9A-F]{6}$`)
	seen := map[string]bool{}
	for _, s := range config.BuiltinSchemes() {
		if seen[s.Name] {
			t.Fatalf("duplicate scheme %s", s.Name)
		}
		seen[s.Name] = true
		if s.Name == "system" {
			continue
		}
		for field, v := range map[string]string{"background": s.Background, "foreground": s.Foreground, "accent": s.Accent, "warning": s.Warning, "danger": s.Danger, "muted": s.Muted} {
			if !hexRE.MatchString(v) {
				t.Errorf("%s %s %q is not #RRGGBB", s.Name, field, v)
			}
		}
		ratio := func(fg, bg string) float64 {
			r, err := Contrast(fg, bg)
			if err != nil {
				t.Fatal(err)
			}
			return r
		}
		if r := ratio(s.Foreground, s.Background); r < 7 {
			t.Errorf("%s foreground contrast %.2f < 7", s.Name, r)
		}
		for field, v := range map[string]string{"muted": s.Muted, "warning": s.Warning, "danger": s.Danger} {
			if r := ratio(v, s.Background); r < 4.5 {
				t.Errorf("%s %s contrast %.2f < 4.5", s.Name, field, r)
			}
		}
		// Accent is a fill, not text: 2.5 is enough (Falcons red is the low end).
		if r := ratio(s.Accent, s.Background); r < 2.5 {
			t.Errorf("%s accent contrast %.2f < 2.5", s.Name, r)
		}
		// Label on accent: white, else the scheme background, else the better of white/black.
		label := "#FFFFFF"
		if ratio(label, s.Accent) < 4.5 {
			label = s.Background
			if ratio(label, s.Accent) < 4.5 {
				label = "#FFFFFF"
				if ratio("#000000", s.Accent) > ratio("#FFFFFF", s.Accent) {
					label = "#000000"
				}
			}
		}
		if r := ratio(label, s.Accent); r < 4.5 {
			t.Errorf("%s label %s on accent contrast %.2f < 4.5", s.Name, label, r)
		}
	}
	if len(seen) != 6 {
		t.Fatalf("want 6 built-ins, got %d", len(seen))
	}
}
