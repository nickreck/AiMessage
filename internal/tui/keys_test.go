package tui

import "testing"

func TestPresetsHaveNoConflicts(t *testing.T) {
	for _, preset := range []string{"standard", "simple"} {
		if conflicts := NewKeyMap(preset).Conflicts(); len(conflicts) != 0 {
			t.Fatalf("%s conflicts: %v", preset, conflicts)
		}
	}
}

func TestOverrideConflictAndReset(t *testing.T) {
	km := NewKeyMap("standard")
	if err := km.Set("open", []string{"n"}); err != nil {
		t.Fatal(err)
	}
	conflicts := km.Conflicts()
	if len(conflicts) == 0 {
		t.Fatal("expected n to conflict on the dashboard")
	}
	found := false
	for _, conflict := range conflicts {
		if conflict.Scope == "Dashboard" && conflict.Key == "n" {
			found = true
		}
	}
	if !found {
		t.Fatalf("conflicts = %v", conflicts)
	}
	over := km.Overrides()
	if len(over["open"]) != 1 || over["open"][0] != "n" {
		t.Fatalf("overrides = %+v", over)
	}
	km.Reset("open")
	if keys := km.Current("open"); len(keys) != 1 || keys[0] != "enter" {
		t.Fatalf("reset keys = %v", keys)
	}
	if km.Overrides() != nil {
		t.Fatalf("overrides remain: %+v", km.Overrides())
	}
}

func TestHelpAndQuitStayBound(t *testing.T) {
	km := NewKeyMap("simple")
	if err := km.Set("help", nil); err == nil {
		t.Fatal("unbound help")
	}
	if err := km.Set("quit", nil); err == nil {
		t.Fatal("unbound quit")
	}
	if err := km.Set("delete", nil); err != nil {
		t.Fatal(err)
	}
	if km.Current("delete") != nil {
		t.Fatalf("delete = %v", km.Current("delete"))
	}
	fresh := NewKeyMap("simple")
	fresh.ApplyOverrides(km.Overrides())
	if fresh.Current("delete") != nil {
		t.Fatal("override did not unbind delete")
	}
}
