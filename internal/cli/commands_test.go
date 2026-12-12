package cli

import (
	"errors"
	"strings"
	"testing"
)

func TestConfirmShip(t *testing.T) {
	asked := false
	ask := func(v bool) func() bool { return func() bool { asked = true; return v } }
	if err := confirmShip(true, false, ask(false)); err != nil || asked {
		t.Fatalf("--yes must pass without asking: %v %v", err, asked)
	}
	if err := confirmShip(false, false, ask(true)); err == nil || !strings.Contains(err.Error(), "--yes") || asked {
		t.Fatalf("no tty must error naming the flags: %v", err)
	}
	if err := confirmShip(false, true, ask(false)); !errors.Is(err, errShipDeclined) || !asked {
		t.Fatalf("declined: %v", err)
	}
	if err := confirmShip(false, true, ask(true)); err != nil {
		t.Fatal(err)
	}
}
