//go:build integration

package store

import (
	"strings"
	"testing"
	"time"
)

func TestToolCallsRoundTripFilterAndDeleteWork(t *testing.T) {
	s := workStore(t)
	if err := s.SaveWork(Work{ID: "w2", Title: "t", Repo: "r", Objective: "o", Autonomy: 3, Phase: "planning", ManagerSession: "m2"}); err != nil {
		t.Fatal(err)
	}
	base := time.UnixMilli(1_700_000_000_000)
	calls := []WorkToolCall{
		{WorkID: "w1", SessionID: "b1", Role: "worker", PieceID: "p1", Name: "report_done", At: base.Add(2 * time.Second), DurationMS: 40, OK: true, ArgsBytes: 120, IdemKey: "k1"},
		{WorkID: "w1", SessionID: "m1", Role: "manager", Name: "report_done", At: base, DurationMS: 1, OK: false, Error: strings.Repeat("x", 900)},
		{WorkID: "w2", SessionID: "m2", Role: "manager", Name: "get_plan", At: base.Add(time.Second), DurationMS: 3, OK: true},
	}
	for _, c := range calls {
		if _, err := s.AddToolCall(c); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.ListToolCalls("w1", time.Time{})
	if err != nil || len(got) != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	if got[0].Role != "manager" || got[0].OK || len([]rune(got[0].Error)) != ToolCallErrorMax || !got[0].At.Equal(base) {
		t.Fatalf("oldest first, refused, error cut: %+v", got[0])
	}
	if g := got[1]; !g.OK || g.PieceID != "p1" || g.SessionID != "b1" || g.DurationMS != 40 || g.ArgsBytes != 120 || g.IdemKey != "k1" || g.Name != "report_done" {
		t.Fatalf("%+v", g)
	}
	all, _ := s.ListToolCalls("", base.Add(time.Second))
	if len(all) != 2 || all[0].WorkID != "w2" || all[1].WorkID != "w1" {
		t.Fatalf("every job since a time, in time order: %+v", all)
	}
	if err := s.DeleteWork("w1"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ListToolCalls("w1", time.Time{}); len(got) != 0 {
		t.Fatalf("DeleteWork leaves tool calls: %+v", got)
	}
	if got, _ := s.ListToolCalls("w2", time.Time{}); len(got) != 1 {
		t.Fatalf("another job's tool calls are kept: %+v", got)
	}
}
