package money

import (
	"fmt"
	"math"
	"strings"
)

const MicrosPerDollar int64 = 1_000_000

func DollarsToMicros(v float64) int64 {
	return int64(math.Round(v * float64(MicrosPerDollar)))
}

func FormatMicros(v int64) string {
	sign := ""
	if v < 0 {
		sign = "-"
		v = -v
	}
	dollars := v / MicrosPerDollar
	frac := v % MicrosPerDollar
	return fmt.Sprintf("%s%d.%06d", sign, dollars, frac)
}

type Cost struct {
	ActualMicros    *int64
	EstimatedMicros *int64
	Unavailable     bool
}

func (c Cost) String() string {
	switch {
	case c.ActualMicros == nil && c.EstimatedMicros == nil:
		return "unavailable"
	case c.ActualMicros != nil && c.EstimatedMicros != nil:
		return FormatMicros(*c.ActualMicros) + " USD + " + FormatMicros(*c.EstimatedMicros) + " USD estimated"
	case c.ActualMicros != nil:
		text := FormatMicros(*c.ActualMicros) + " USD"
		if c.Unavailable {
			text += " (partial)"
		}
		return text
	default:
		text := FormatMicros(*c.EstimatedMicros) + " USD estimated"
		if c.Unavailable {
			text += " (partial)"
		}
		return text
	}
}

func FormatTokens(v *int64) string {
	if v == nil {
		return "unavailable"
	}
	s := fmt.Sprintf("%d", *v)
	var parts []string
	for len(s) > 3 {
		parts = append([]string{s[len(s)-3:]}, parts...)
		s = s[:len(s)-3]
	}
	parts = append([]string{s}, parts...)
	return strings.Join(parts, ",")
}

func Ptr[T any](v T) *T { return &v }

func Add(dst **int64, v *int64) {
	if v == nil {
		return
	}
	if *dst == nil {
		n := int64(0)
		*dst = &n
	}
	**dst += *v
}
