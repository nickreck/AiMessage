package usage

import "testing"

func TestUSDGroupsThousands(t *testing.T) {
	cases := []struct {
		v        float64
		decimals int
		want     string
	}{
		{0, 2, "$0.00"},
		{12.5, 2, "$12.50"},
		{999.99, 2, "$999.99"},
		{1000, 2, "$1,000.00"},
		{1234567.891, 2, "$1,234,567.89"},
		{-1234.5, 2, "-$1,234.50"},
		{8500, 0, "$8,500"},
	}
	for _, c := range cases {
		if got := USD(c.v, c.decimals); got != c.want {
			t.Errorf("USD(%v, %d) = %q, want %q", c.v, c.decimals, got, c.want)
		}
	}
}

func TestDollarsCommas(t *testing.T) {
	if got := Dollars(1_234_560_000); got != "$1,234.56" {
		t.Errorf("Dollars = %q, want $1,234.56", got)
	}
	if got := Dollars(4_000); got != "<$0.01" {
		t.Errorf("Dollars small = %q, want <$0.01", got)
	}
}
