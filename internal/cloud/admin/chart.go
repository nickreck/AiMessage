package admin

import (
	"math"
	"strconv"

	"github.com/nickreck/guild/internal/cloud/wire"
)

const (
	// chartWidth is the width of every chart's view box; the style sheet scales it to the card.
	chartWidth = 560
	// maxVersionBars is how many versions the versions chart shows, "Other" included.
	maxVersionBars = 10
	// maxLabelChars is the longest version label shown in full.
	maxLabelChars = 16
	// cornerRadius rounds the data end of a bar.
	cornerRadius = 4
)

// chart is an SVG chart: its lines, its marks (one per bar, each with a hover title) and the
// texts drawn over them.
type chart struct {
	Width, Height float64
	Label         string
	Lines         []line
	Marks         []mark
	Texts         []text
}

// line is an axis or gridline.
type line struct {
	Class          string
	X1, Y1, X2, Y2 float64
}

// text is a label, tick or value. Anchor is its text-anchor, the start when empty.
type text struct {
	Class  string
	X, Y   float64
	Anchor string
	Text   string
}

// mark is one bar of a chart: the area that shows Title on hover, the bar's path (none for a
// zero value) and its texts.
type mark struct {
	Title string
	Hit   rect
	Bar   string
	Texts []text
}

// rect is a rectangle.
type rect struct{ X, Y, Width, Height float64 }

// num writes a coordinate the way JavaScript would: the shortest form that reads back the same.
func num(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// barPath is a bar from (x, y) to the right, w long and h thick: rounded at its data end, square
// at the baseline.
func barPath(x, y, w, h float64) string {
	r := min(cornerRadius, w/2, h/2)
	return "M" + num(x) + " " + num(y) + "H" + num(x+w-r) +
		"Q" + num(x+w) + " " + num(y) + " " + num(x+w) + " " + num(y+r) + "V" + num(y+h-r) +
		"Q" + num(x+w) + " " + num(y+h) + " " + num(x+w-r) + " " + num(y+h) + "H" + num(x) + "Z"
}

// columnPath is a column standing on the baseline at y, w wide and h tall: rounded at its top.
func columnPath(x, y, w, h float64) string {
	r := min(cornerRadius, w/2, h)
	return "M" + num(x) + " " + num(y) + "V" + num(y-h+r) +
		"Q" + num(x) + " " + num(y-h) + " " + num(x+r) + " " + num(y-h) + "H" + num(x+w-r) +
		"Q" + num(x+w) + " " + num(y-h) + " " + num(x+w) + " " + num(y-h+r) + "V" + num(y) + "Z"
}

// shortLabel cuts a label longer than maxLabelChars to fit, ending it with "…".
func shortLabel(label string) string {
	r := []rune(label)
	if len(r) <= maxLabelChars {
		return label
	}
	return string(r[:maxLabelChars-1]) + "…"
}

// versionsWithOther keeps at most limit versions, folding the ones with fewest machines into one
// "Other". versions are sorted by machines, most first.
func versionsWithOther(versions []wire.VersionCount, limit int) []wire.VersionCount {
	if len(versions) <= limit {
		return versions
	}
	other := wire.VersionCount{Version: "Other"}
	for _, v := range versions[limit-1:] {
		other.Machines += v.Machines
	}
	return append(versions[:limit-1:limit-1], other)
}

// niceStep is a round tick step (1, 2 or 5 times a power of ten) that splits peak into about
// four parts.
func niceStep(peak int) int {
	raw := float64(max(peak, 1)) / 4
	power := math.Pow(10, math.Floor(math.Log10(raw)))
	step := 10 * power
	for _, m := range []float64{1, 2, 5} {
		if m*power >= raw {
			step = m * power
			break
		}
	}
	return max(1, int(math.Round(step)))
}

// versionsChart is a horizontal bar chart of the machines on each version, or nil when no
// machine reported.
func versionsChart(versions []wire.VersionCount) *chart {
	if len(versions) == 0 {
		return nil
	}
	const rowH, barH, labelW, valueW = 28.0, 16.0, 120.0, 48.0
	const plotW = chartWidth - labelW - valueW
	rows := versionsWithOther(versions, maxVersionBars)
	peak := 1
	for _, v := range rows {
		peak = max(peak, v.Machines)
	}
	height := float64(len(rows)) * rowH
	c := &chart{Width: chartWidth, Height: height, Label: "Machines per app version",
		Lines: []line{{Class: "axis", X1: labelW, X2: labelW, Y1: 0, Y2: height}}}
	for i, v := range rows {
		y := float64(i) * rowH
		w := float64(v.Machines) / float64(peak) * plotW
		name := versionName(v.Version)
		m := mark{Title: name + ": " + plural(v.Machines, "machine", "machines"),
			Hit: rect{X: 0, Y: y, Width: chartWidth, Height: rowH},
			Texts: []text{
				{Class: "label", X: labelW - 8, Y: y + rowH/2, Anchor: "end", Text: shortLabel(name)},
				{Class: "value", X: labelW + w + 6, Y: y + rowH/2, Text: formatInt(v.Machines)},
			}}
		if w > 0 {
			m.Bar = barPath(labelW, y+(rowH-barH)/2, w, barH)
		}
		c.Marks = append(c.Marks, m)
	}
	return c
}

// dailyChart is a column chart of the users active each day, oldest first, with round ticks, a
// day label every 7 days counting back from the last, and the last day's value over its column.
func dailyChart(days []wire.DayCount) *chart {
	const height, left, bottom, top = 200.0, 40.0, 24.0, 16.0
	const plotW, plotH, baseY = chartWidth - left, height - bottom - top, height - bottom
	peak := 0
	for _, d := range days {
		peak = max(peak, d.Users)
	}
	step := niceStep(peak)
	axisMax := max(step, (peak+step-1)/step*step)
	slot := plotW / float64(max(len(days), 1))
	colW := min(24, slot-2)
	c := &chart{Width: chartWidth, Height: height, Label: "Users active each day over the last 30 days"}
	for tick := 0; tick <= axisMax; tick += step {
		y := baseY - float64(tick)/float64(axisMax)*plotH
		class := "gridline"
		if tick == 0 {
			class = "axis"
		}
		c.Lines = append(c.Lines, line{Class: class, X1: left, X2: chartWidth, Y1: y, Y2: y})
		c.Texts = append(c.Texts, text{Class: "tick", X: left - 6, Y: y, Anchor: "end", Text: formatInt(tick)})
	}
	for i, d := range days {
		x := left + float64(i)*slot
		h := float64(d.Users) / float64(axisMax) * plotH
		m := mark{Title: formatDay(d.Day) + ": " + plural(d.Users, "user", "users"),
			Hit: rect{X: x, Y: top, Width: slot, Height: plotH}}
		if h > 0 {
			m.Bar = columnPath(x+(slot-colW)/2, baseY, colW, h)
		}
		c.Marks = append(c.Marks, m)
		switch fromEnd := len(days) - 1 - i; {
		case fromEnd == 0:
			c.Texts = append(c.Texts, text{Class: "tick", X: x + slot, Y: baseY + 16, Anchor: "end", Text: formatDay(d.Day)})
		case fromEnd%7 == 0:
			c.Texts = append(c.Texts, text{Class: "tick", X: x + slot/2, Y: baseY + 16, Anchor: "middle", Text: formatDay(d.Day)})
		}
	}
	if len(days) > 0 {
		last := days[len(days)-1]
		c.Texts = append(c.Texts, text{Class: "value", X: left + (float64(len(days))-0.5)*slot,
			Y: baseY - float64(last.Users)/float64(axisMax)*plotH - 6, Anchor: "middle", Text: formatInt(last.Users)})
	}
	return c
}
