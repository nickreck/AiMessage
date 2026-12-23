//go:build integration

package daemon

import (
	"fmt"
	"testing"

	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/work"
)

func TestQuestionsRoutesPerWorkAndAcrossWork(t *testing.T) {
	w := newWorkHarness(t)
	a := w.createWork()
	b := w.createWork()
	var ids []int64
	for i, wk := range []string{a.Work.ID, a.Work.ID, b.Work.ID} {
		c, _, err := w.srv.store.AppendEntry(store.WorkEntry{WorkID: wk, Kind: work.KindConsult, FromRole: work.RoleWorker, ToRole: work.RoleManager,
			Body: fmt.Sprintf("q%d", i), Data: map[string]any{"kind": "ambiguity", "question": fmt.Sprintf("q%d", i)}, IdemKey: fmt.Sprintf("q%d", i)})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, c.ID)
	}
	if _, _, err := w.srv.store.AppendEntry(store.WorkEntry{WorkID: a.Work.ID, Kind: work.KindConsultAnswer, FromRole: work.RoleManager, ToRole: work.RoleWorker,
		ReplyTo: ids[0], Body: "yes", Data: map[string]any{"class": "none", "disposition": "decide", "held": false}, IdemKey: "a0"}); err != nil {
		t.Fatal(err)
	}

	var one QuestionsReply
	w.want(200, "GET", "/v1/work/"+a.Work.ID+"/questions", nil, &one)
	if len(one.Questions) != 2 || one.Questions[0].ID != ids[0] || one.Questions[1].ID != ids[1] || one.Questions[0].Status != "answered" || one.Questions[0].Answer != "yes" {
		t.Fatalf("oldest first, this work item only: %+v", one.Questions)
	}
	if one.Summary.Asked != 2 || one.Summary.AnsweredAlone != 1 || one.Summary.Waiting != 1 {
		t.Fatalf("%+v", one.Summary)
	}

	var all QuestionsReply
	w.want(200, "GET", "/v1/work/questions", nil, &all)
	if len(all.Questions) != 3 || all.Questions[0].ID != ids[2] || all.Questions[2].ID != ids[0] || all.Summary.Asked != 3 {
		t.Fatalf("newest first, every work item: %+v", all.Questions)
	}
	if all.Questions[0].WorkTitle == "" || all.Questions[0].WorkID != b.Work.ID {
		t.Fatalf("%+v", all.Questions[0])
	}
	var limited QuestionsReply
	w.want(200, "GET", "/v1/work/questions?limit=2", nil, &limited)
	if len(limited.Questions) != 2 || limited.Summary.Asked != 2 {
		t.Fatalf("%+v", limited)
	}
	w.want(400, "GET", "/v1/work/questions?limit=0", nil, nil)
	w.want(400, "GET", "/v1/work/questions?limit=1001", nil, nil)
	w.want(404, "GET", "/v1/work/nope/questions", nil, nil)
}
