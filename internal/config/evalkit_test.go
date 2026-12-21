package config

import (
	"slices"
	"testing"
)

func TestEvalkitCommandIsSplitIntoWords(t *testing.T) {
	for _, tc := range []struct {
		setting string
		want    []string
	}{
		{"", nil},
		{"   ", nil},
		{"evalkit", []string{"evalkit"}},
		{"  /opt/venv/bin/python3  -m   evalkit ", []string{"/opt/venv/bin/python3", "-m", "evalkit"}},
	} {
		c := Default()
		c.EvalkitCommand = tc.setting
		if got := c.EvalkitArgs(); !slices.Equal(got, tc.want) {
			t.Errorf("EvalkitArgs() of %q = %q, want %q", tc.setting, got, tc.want)
		}
	}
}

func TestEvalkitCommandIsASetting(t *testing.T) {
	c := Default()
	if c.EvalkitCommand != "" {
		t.Fatalf("default evalkit_command = %q, want empty (the built-in copy)", c.EvalkitCommand)
	}
	if err := SetKey(&c, "evalkit_command", "/opt/venv/bin/evalkit"); err != nil {
		t.Fatal(err)
	}
	if c.EvalkitCommand != "/opt/venv/bin/evalkit" {
		t.Fatalf("evalkit_command = %q after setting it", c.EvalkitCommand)
	}
}
