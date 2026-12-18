package daemon

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nickreck/aimessage/internal/chat"
	"github.com/nickreck/aimessage/internal/events"
	"github.com/nickreck/aimessage/internal/sessions"
	"github.com/nickreck/aimessage/internal/store"
	"github.com/nickreck/aimessage/internal/work"
)

const quickMarker = "You are working in quick mode"

func TestQuickSessionLaunchesWithTheQuickContractOnCreateAndRestore(t *testing.T) {
	h := newHarness(t)
	useChatAgent(t, h)
	h.srv.sess.Profile = h.srv.profileFor
	if !strings.Contains(work.QuickPrompt(), quickMarker) {
		t.Fatal("marker out of date")
	}

	plain := h.create(sessions.CreateRequest{NoRepo: true, Tool: "claude", Model: "opus", Mode: "chat", Name: "plain"})
	waitFor(t, "plain launch", func() bool { return strings.Contains(h.argvLog(), "--session-id") })
	if strings.Contains(h.argvLog(), quickMarker) {
		t.Fatalf("an ordinary session must not get the quick contract: %q", h.argvLog())
	}

	row := h.create(sessions.CreateRequest{NoRepo: true, Tool: "claude", Model: "opus", Mode: "chat", Role: "quick", Name: "q", Prompt: "fix it"})
	waitFor(t, "quick launch", func() bool { return strings.Count(h.argvLog(), "--append-system-prompt "+quickMarker) == 1 })
	if !strings.Contains(h.argvLog(), "at most two questions") {
		t.Errorf("the contract's question limit is missing: %q", h.argvLog())
	}

	// a restart relaunches it through the same profile
	waitFor(t, "first turn", func() bool { return lastAssistantText(h.chatSnapshot(row.ID)) == "pong: fix it" })
	h.srv.sess.Shutdown()
	dir := filepath.Join(h.home, ".claude", "projects", "x")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{row.ProviderSession, plain.ProviderSession} {
		if err := os.WriteFile(filepath.Join(dir, id+".jsonl"), []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	h.srv.sess = sessions.New(h.srv.store, events.New(), "aimessage")
	h.srv.sess.Profile = h.srv.profileFor
	if err := h.srv.sess.Restore(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "restore launch", func() bool { return strings.Count(h.argvLog(), "--append-system-prompt "+quickMarker) == 2 })
	// Both sessions are restored, but their launches are logged independently: wait for both.
	waitFor(t, "both restored sessions resume", func() bool { return strings.Count(h.argvLog(), "--resume") >= 2 })
}

func TestQuickSessionDeniesTheThirdQuestion(t *testing.T) {
	h := newHarness(t)
	useChatAgent(t, h)
	row := h.create(sessions.CreateRequest{NoRepo: true, Tool: "claude", Model: "opus", Mode: "chat", Role: "quick", Name: "q", Prompt: "hello"})
	waitFor(t, "first answer", func() bool { return lastAssistantText(h.chatSnapshot(row.ID)) == "pong: hello" })

	for i, tag := range []string{"QUIZ", "QUIZ2"} {
		id := []string{"q1", "q2"}[i]
		h.want(200, "POST", "/v1/sessions/"+row.ID+"/chat/send", ChatSendRequest{Text: tag}, nil)
		waitFor(t, "question "+id, func() bool {
			p := h.chatSnapshot(row.ID).Permissions
			return len(p) == 1 && p[0].ID == id
		})
		h.want(200, "POST", "/v1/sessions/"+row.ID+"/chat/permission", ChatPermissionRequest{ID: id, Answers: map[string]string{"Which color?": "Blue"}}, nil)
		waitFor(t, "answer "+tag, func() bool { return lastAssistantText(h.chatSnapshot(row.ID)) == "pong: "+tag+" blue" })
	}
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/chat/send", ChatSendRequest{Text: "QUIZ3"}, nil)
	waitFor(t, "third question denied", func() bool { return lastAssistantText(h.chatSnapshot(row.ID)) == "pong: QUIZ3 decided" })
	if p := h.chatSnapshot(row.ID).Permissions; len(p) != 0 {
		t.Errorf("the owner must not see the denied question: %+v", p)
	}
}

func TestOrdinarySessionsAreNotCappedOnQuestions(t *testing.T) {
	h := newHarness(t)
	useChatAgent(t, h)
	row := h.newChat("hello")
	waitFor(t, "first answer", func() bool { return lastAssistantText(h.chatSnapshot(row.ID)) == "pong: hello" })
	for i, tag := range []string{"QUIZ", "QUIZ2", "QUIZ3"} {
		id := []string{"q1", "q2", "q3"}[i]
		h.want(200, "POST", "/v1/sessions/"+row.ID+"/chat/send", ChatSendRequest{Text: tag}, nil)
		waitFor(t, "question "+id, func() bool { return len(h.chatSnapshot(row.ID).Permissions) == 1 })
		h.want(200, "POST", "/v1/sessions/"+row.ID+"/chat/permission", ChatPermissionRequest{ID: id, Answers: map[string]string{"Which color?": "Blue"}}, nil)
		waitFor(t, "answer "+tag, func() bool { return lastAssistantText(h.chatSnapshot(row.ID)) == "pong: "+tag+" blue" })
	}
}

func TestQuickSessionReceivesItsAttachment(t *testing.T) {
	h := newHarness(t)
	useChatAgent(t, h)
	h.srv.sess.Profile = h.srv.profileFor
	png := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x89}, 3<<20)) // over the 2 MB default body limit
	row := h.create(sessions.CreateRequest{NoRepo: true, Tool: "claude", Model: "opus", Mode: "chat", Role: "quick", Prompt: "the button is broken",
		Attachments: []sessions.CreateAttachment{{Name: "shot.png", MediaType: "image/png", Data: png}}})
	// the fake agent is slow to parse a 4 MB line, so wait for the message, not an answer
	waitFor(t, "first message", func() bool { return len(h.chatSnapshot(row.ID).Messages) > 0 })
	var img *chat.Part
	first := h.chatSnapshot(row.ID).Messages[0]
	for i := range first.Parts {
		if first.Parts[i].Type == chat.PartImage {
			img = &first.Parts[i]
		}
	}
	if img == nil || img.Name != "shot.png" {
		t.Fatalf("the image did not reach the thread: %+v", first)
	}
	if row.Role != "quick" {
		t.Errorf("role %q", row.Role)
	}
}

func TestRunningATodoStartsAQuickSession(t *testing.T) {
	h := newHarness(t)
	useChatAgent(t, h)
	var td store.Todo
	h.want(200, "POST", "/v1/todos", store.Todo{Title: "tidy the readme", Prompt: "tidy the readme"}, &td)
	var row sessions.Row
	h.want(200, "POST", "/v1/todos/"+td.ID+"/run", TodoRunRequest{Model: "opus", Tool: "claude"}, &row)
	if row.Role != "quick" {
		t.Fatalf("a to-do runs as a quick session, got role %q", row.Role)
	}
}
