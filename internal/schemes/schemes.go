// Package schemes checks color contrast and describes palettes.
package schemes

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/nickreck/aimessage/internal/config"
)

// Contrast is the WCAG contrast ratio between two #RRGGBB colors.
func Contrast(foreground, background string) (float64, error) {
	fg, err := luminance(foreground)
	if err != nil {
		return 0, err
	}
	bg, err := luminance(background)
	if err != nil {
		return 0, err
	}
	lighter, darker := fg, bg
	if darker > lighter {
		lighter, darker = darker, lighter
	}
	return (lighter + 0.05) / (darker + 0.05), nil
}

// Check reports whether foreground text on background clears WCAG AA body text.
func Check(s config.Scheme) (ratio float64, ok bool, err error) {
	if s.Name == "system" {
		return 0, true, nil
	}
	ratio, err = Contrast(s.Foreground, s.Background)
	if err != nil {
		return 0, false, err
	}
	return ratio, ratio >= 4.5, nil
}

func luminance(hex string) (float64, error) {
	hex = strings.TrimPrefix(strings.TrimSpace(hex), "#")
	if len(hex) == 8 {
		hex = hex[:6]
	}
	if len(hex) != 6 {
		return 0, fmt.Errorf("color %q must be #RRGGBB", hex)
	}
	n, err := strconv.ParseUint(hex, 16, 32)
	if err != nil {
		return 0, err
	}
	r := channel(float64((n>>16)&0xff) / 255)
	g := channel(float64((n>>8)&0xff) / 255)
	b := channel(float64(n&0xff) / 255)
	return 0.2126*r + 0.7152*g + 0.0722*b, nil
}

func channel(c float64) float64 {
	if c <= 0.03928 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}
