package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/nickreck/agentctl/internal/config"
)

func TestConfigRoundTrip(t *testing.T) {
	s := openTest(t)
	c := config.Default()
	c.Model = "opus"
	c.Tools = []string{"claude"}
	if err := s.SaveConfig(c); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if got.Model != "opus" || len(got.Tools) != 1 {
		t.Fatalf("%+v", got)
	}
}

func TestSessionAndUsage(t *testing.T) {
	s := openTest(t)
	now := time.Now().Truncate(time.Second)
	code := 0
	sess := Session{ID: "abc", Name: "impl", Status: "working", StartedAt: now, StateAt: now, ExitCode: &code}
	if err := s.SaveSession(sess); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetSession("abc")
	if err != nil || got.Name != "impl" || got.ExitCode == nil || *got.ExitCode != 0 {
		t.Fatalf("%+v %v", got, err)
	}
	in := int64(10)
	if err := s.AddUsage(Usage{SessionID: "abc", Tool: "claude", Model: "opus", InputTokens: &in, Classification: "unavailable", DedupeKey: "k", Source: "jsonl"}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddUsage(Usage{SessionID: "abc", Classification: "unavailable", DedupeKey: "k"}); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListUsage("abc", time.Time{})
	if err != nil || len(list) != 1 || list[0].InputTokens == nil || *list[0].InputTokens != 10 {
		t.Fatalf("%+v %v", list, err)
	}
	if list[0].CostMicros != nil {
		t.Fatal("missing cost must stay null")
	}
}

func openTest(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestLoadConfigMergesNewBuiltinSchemes(t *testing.T) {
	s := openTest(t)
	c := config.Default()
	b := config.BuiltinSchemes()
	c.Schemes = []config.Scheme{b[0], b[1], {Name: "custom", Background: "#101010", Foreground: "#FFFFFF"}}
	if err := s.SaveConfig(c); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Schemes) != len(b)+1 || got.Schemes[len(b)].Name != "custom" {
		t.Fatalf("%+v", got.Schemes)
	}
	for i, want := range b {
		if got.Schemes[i].Name != want.Name || !got.Schemes[i].Builtin {
			t.Fatalf("slot %d: %+v", i, got.Schemes[i])
		}
	}
}
