//go:build integration

package daemon

import (
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/work"
)

// The owner writes to the planner, the planner answers with reply_owner, and the chat, the
// unread badge and the read marker follow.
func TestWorkChatRoundTripWithThePlanner(t *testing.T) {
	w := newWorkHarness(t)
	d := w.createWork()
	id, mgr := d.Work.ID, d.Work.ManagerSession

	var chat work.ChatView
	w.want(200, "GET", "/v1/work/"+id+"/chat", nil, &chat)
	if chat.Unread != 0 || chat.Messages == nil {
		t.Fatalf("%+v", chat)
	}

	w.want(200, "POST", "/v1/work/"+id+"/message", WorkMessageRequest{Text: "make it use sqlite"}, nil)
	w.pump("the planner got the message", func() bool { return w.delivered("make it use sqlite") >= 1 })
	w.want(200, "GET", "/v1/work/"+id+"/chat", nil, &chat)
	if len(chat.Messages) == 0 {
		t.Fatalf("%+v", chat)
	}
	m := chat.Messages[len(chat.Messages)-1]
	msgID := m.ID
	if m.From != "you" || m.Kind != "message" || m.Text != "make it use sqlite" {
		t.Fatalf("%+v", m)
	}
	if lines := w.logLines("msgs.log"); !strings.Contains(strings.Join(lines, "\n"), "reply_owner") {
		t.Fatal("the planner is not told to answer with reply_owner")
	}

	w.mustTool(mgr, "reply_owner", map[string]any{"text": "Done: sqlite it is.", "reply_to": float64(msgID)}, "reply-1")
	w.mustTool(mgr, "reply_owner", map[string]any{"text": "Done: sqlite it is.", "reply_to": float64(msgID)}, "reply-1")
	w.want(200, "GET", "/v1/work/"+id+"/chat", nil, &chat)
	if len(chat.Messages) != 2 || chat.Unread != 1 {
		t.Fatalf("%+v", chat)
	}
	r := chat.Messages[1]
	if r.From != "planner" || r.Kind != "reply" || r.ReplyTo != msgID || r.Text != "Done: sqlite it is." {
		t.Fatalf("%+v", r)
	}
	if got := w.detail(id).ChatUnread; got != 1 {
		t.Fatalf("detail chat_unread %d", got)
	}
	var list WorkList
	w.want(200, "GET", "/v1/work", nil, &list)
	if len(list.Work) != 1 || list.Work[0].ChatUnread != 1 {
		t.Fatalf("%+v", list)
	}
	// The reply is for the owner only: it is never sent to a session.
	w.pump("settle", func() bool { return true })
	if n := w.delivered("sqlite it is"); n != 0 {
		t.Fatalf("the reply reached a session %d times", n)
	}

	w.want(200, "POST", "/v1/work/"+id+"/chat/read", WorkChatReadRequest{UpTo: r.ID}, &chat)
	if chat.Unread != 0 || chat.LastRead != r.ID {
		t.Fatalf("%+v", chat)
	}
	w.want(200, "POST", "/v1/work/"+id+"/chat/read", WorkChatReadRequest{UpTo: 1}, &chat)
	if chat.LastRead != r.ID {
		t.Fatalf("the marker moved back: %+v", chat)
	}
	if got := w.detail(id).ChatUnread; got != 0 {
		t.Fatalf("%d", got)
	}
	w.want(404, "GET", "/v1/work/nope/chat", nil, nil)
	w.want(404, "POST", "/v1/work/nope/chat/read", WorkChatReadRequest{UpTo: 1}, nil)
	w.want(400, "POST", "/v1/work/"+id+"/chat/read", WorkChatReadRequest{UpTo: -1}, nil)
}
