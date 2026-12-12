package schemes

import "testing"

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
