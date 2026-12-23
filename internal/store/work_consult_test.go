//go:build integration

package store

import "testing"

func TestRecentConsultsAcrossWorkNewestFirst(t *testing.T) {
	s := workStore(t)
	if err := s.SaveWork(Work{ID: "w2", Title: "t2", Repo: "r", Objective: "o", Autonomy: 3, Phase: "planning", ManagerSession: "m2"}); err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for i, w := range []string{"w1", "w2", "w1"} {
		e, _, err := s.AppendEntry(WorkEntry{WorkID: w, Kind: "consult", IdemKey: "c" + string(rune('a'+i))})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, e.ID)
	}
	if _, _, err := s.AppendEntry(WorkEntry{WorkID: "w1", Kind: "consult_answer", ReplyTo: ids[0]}); err != nil {
		t.Fatal(err)
	}
	got, err := s.RecentConsults(0)
	if err != nil || len(got) != 3 || got[0].ID != ids[2] || got[1].ID != ids[1] || got[2].ID != ids[0] {
		t.Fatalf("%v %+v", err, got)
	}
	got, err = s.RecentConsults(2)
	if err != nil || len(got) != 2 || got[0].ID != ids[2] {
		t.Fatalf("%v %+v", err, got)
	}
}

func TestAnswerOfIgnoresAHeldAnswer(t *testing.T) {
	s := workStore(t)
	c, _, _ := s.AppendEntry(WorkEntry{WorkID: "w1", Kind: "consult", IdemKey: "c"})
	if _, _, err := s.AppendEntry(WorkEntry{WorkID: "w1", Kind: "consult_held", ReplyTo: c.ID, IdemKey: "h"}); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.AnswerOf(c.ID); ok {
		t.Fatal("a held answer is not an answer: a waiting builder must not wake for it")
	}
	if open, _ := s.OpenConsults("w1"); len(open) != 1 {
		t.Fatalf("%+v", open)
	}
}
