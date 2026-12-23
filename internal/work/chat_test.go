//go:build integration

package work

import (
	"fmt"
	"strings"
	"testing"
)

func TestReplyOwnerWritesAnOwnerOnlyEntryIdempotently(t *testing.T) {
	f := newSvc(t, 5)
	msg, err := f.SendMessage("w1", "use sqlite instead")
	if err != nil {
		t.Fatal(err)
	}
	args := map[string]any{"text": "  Sounds good, switching the plan.  ", "reply_to": float64(msg.ID)}
	if r := f.call(t, "reply_owner", args, "r1"); r["status"] != "sent" || r["entry"] == nil {
		t.Fatalf("%v", r)
	}
	if again := f.call(t, "reply_owner", args, "r1"); again["status"] != "sent" {
		t.Fatalf("%v", again)
	}
	es, _ := f.st.EntriesOfKind("w1", KindPlannerReply)
	if len(es) != 1 {
		t.Fatalf("idempotent: %d entries", len(es))
	}
	got := es[0]
	if got.FromRole != RoleManager || got.ToRole != RoleOwner || got.ReplyTo != msg.ID || got.Body != "Sounds good, switching the plan." || got.Title == "" {
		t.Fatalf("%+v", got)
	}
	if f.Deliverable(got) {
		t.Fatal("a planner reply is for the owner only")
	}
	if _, err := f.Call("w1", RoleManager, "reply_owner", map[string]any{"text": " "}, ""); err == nil {
		t.Fatal("empty text is refused")
	}
	if _, err := f.Call("w1", RoleManager, "reply_owner", map[string]any{"text": "x", "reply_to": float64(99999)}, ""); err == nil {
		t.Fatal("an unknown reply_to is refused")
	}
}

func TestReplyOwnerRefusedForWorkerAndReviewer(t *testing.T) {
	f := newSvc(t, 5)
	for _, role := range []string{RoleWorker, RoleReviewer} {
		if _, err := f.Call("w1", role, "reply_owner", map[string]any{"text": "hi"}, ""); err == nil {
			t.Fatalf("%s may not reply to the owner", role)
		}
	}
	if es, _ := f.st.EntriesOfKind("w1", KindPlannerReply); len(es) != 0 {
		t.Fatalf("%d", len(es))
	}
}

func TestOwnerMessageTextAsksForAReplyWithItsId(t *testing.T) {
	f := newSvc(t, 5)
	msg, _ := f.SendMessage("w1", "add dark mode")
	text := EntryText(msg)
	if !strings.Contains(text, "add dark mode") || !strings.Contains(text, fmt.Sprintf("reply_to=%d", msg.ID)) || !strings.Contains(text, "(ledger #") {
		t.Fatal(text)
	}
	if p := ManagerPrompt(f.work(t), Resolve(5)); !strings.Contains(p, "reply_owner") || !strings.Contains(p, "update_plan") {
		t.Fatal("the manager prompt does not explain reply_owner")
	}
}

func TestChatMapsAndOrdersTheConversation(t *testing.T) {
	f := newSvc(t, 5)
	m1, _ := f.SendMessage("w1", "change of plan")
	f.call(t, "reply_owner", map[string]any{"text": "ok", "reply_to": float64(m1.ID)}, "r")
	f.call(t, "post_checkpoint", map[string]any{"kind": "finding", "title": "Found it", "body": "details"}, "c")
	q := f.call(t, "ask_owner", map[string]any{"questions": []any{"Redis?", map[string]any{"question": "Or memory?"}}, "context": "ctx"}, "q")
	qid := q["question"].(int64)
	f.call(t, "update_plan", map[string]any{"body": "plan", "change_note": "n"}, "p") // not part of the chat

	v, err := f.Chat("w1")
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for i, it := range v.Messages {
		kinds = append(kinds, it.From+"/"+it.Kind)
		if i > 0 && it.ID <= v.Messages[i-1].ID {
			t.Fatalf("not oldest first: %+v", v.Messages)
		}
	}
	if want := "you/message planner/reply planner/update planner/question"; strings.Join(kinds, " ") != want {
		t.Fatalf("%v", kinds)
	}
	if r := v.Messages[1]; r.ReplyTo != m1.ID || r.Text != "ok" {
		t.Fatalf("%+v", r)
	}
	if u := v.Messages[2]; u.Title != "Found it" || u.Text != "details" {
		t.Fatalf("%+v", u)
	}
	qi := v.Messages[3]
	if qi.QuestionID != qid || !qi.Open || qi.Text != "Redis?\nOr memory?" || qi.Questions == nil {
		t.Fatalf("%+v", qi)
	}
	if v.Unread != 3 || v.LastRead != 0 {
		t.Fatalf("%+v", v)
	}

	if _, err := f.AnswerQuestion("w1", qid, Answer{Text: "memory"}); err != nil {
		t.Fatal(err)
	}
	v, _ = f.Chat("w1")
	if q := v.Messages[3]; q.Open {
		t.Fatalf("answered: %+v", q)
	}
	if a := v.Messages[len(v.Messages)-1]; a.From != "you" || a.Kind != "answer" || a.ReplyTo != qid {
		t.Fatalf("%+v", a)
	}
}

func TestChatReadMarkerOnlyMovesForward(t *testing.T) {
	f := newSvc(t, 5)
	f.call(t, "reply_owner", map[string]any{"text": "one"}, "a")
	f.call(t, "reply_owner", map[string]any{"text": "two"}, "b")
	v, _ := f.Chat("w1")
	if v.Unread != 2 {
		t.Fatalf("%+v", v)
	}
	first, second := v.Messages[0].ID, v.Messages[1].ID
	v, err := f.MarkChatRead("w1", first)
	if err != nil || v.Unread != 1 || v.LastRead != first {
		t.Fatalf("%+v %v", v, err)
	}
	if v, _ = f.MarkChatRead("w1", 0); v.LastRead != first || v.Unread != 1 {
		t.Fatalf("moved back: %+v", v)
	}
	if v, _ = f.MarkChatRead("w1", second); v.Unread != 0 || v.LastRead != second {
		t.Fatalf("%+v", v)
	}
	f.call(t, "reply_owner", map[string]any{"text": "three"}, "c")
	if n := f.ChatUnread("w1"); n != 1 {
		t.Fatalf("%d", n)
	}
	if _, err := f.MarkChatRead("nope", 1); err == nil {
		t.Fatal("unknown work item")
	}
}
