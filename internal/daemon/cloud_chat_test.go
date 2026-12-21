package daemon

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/chat"
	"github.com/nickreck/guild/internal/cloud/wire"
	"github.com/nickreck/guild/internal/cloudsync"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
)

// newRepoChat starts a chat session in d's synced repo app, running the fake chat agent, and waits
// for its answer to the first prompt. Start it before another daemon of the test: that one's
// harness points PATH at its own fake agents.
func (d *cloudDaemon) newRepoChat(prompt string) sessions.Row {
	d.t.Helper()
	useChatAgent(d.t, d.harness)
	var row sessions.Row
	d.want(http.StatusOK, "POST", "/v1/sessions", sessions.CreateRequest{Repo: "app", NoWorktree: true, Tool: "claude", Model: "opus",
		Prompt: prompt, Name: "chat", Mode: "chat"}, &row)
	waitFor(d.t, "the chat's first answer", func() bool { return len(d.chatSnapshot(row.ID).Messages) == 2 })
	return row
}

// chatOf is the chat records of a session that d mirrors, by index.
func (d *cloudDaemon) chatOf(session string) map[int]cloudsync.ChatBody {
	d.t.Helper()
	out := map[int]cloudsync.ChatBody{}
	for _, r := range d.records("acme/app", wire.KindChat) {
		var b cloudsync.ChatBody
		if json.Unmarshal(r.Body, &b) == nil && b.SessionID == session {
			out[b.Index] = b
		}
	}
	return out
}

// textOf joins the text parts of a chat body.
func textOf(b cloudsync.ChatBody) string {
	var parts []string
	for _, p := range b.Parts {
		parts = append(parts, p.Text)
	}
	return strings.Join(parts, " ")
}

// sessionCommand sends a command on a session of alice's through bob's daemon.
func sessionCommand(b *cloudDaemon, session, action, args string) wire.Command {
	b.t.Helper()
	return b.command(CloudCommandRequest{Repo: "acme/app", CommandPost: wire.CommandPost{Kind: wire.KindSession, ID: session,
		Action: action, Args: json.RawMessage(args)}})
}

func TestCloudChatSyncsAndTakesCommands(t *testing.T) {
	w := newCloudWorld(t)
	a := w.newCloudDaemon("alice")
	token := "ghp_" + strings.Repeat("a1B2", 9)
	row := a.newRepoChat("deploy with " + token + " from " + a.app + "/deploy.sh")
	b := w.newCloudDaemon("bob")

	// Alice's thread reaches bob, redacted and naming no folder of hers.
	waitFor(t, "alice's chat on bob's daemon", func() bool { return len(b.chatOf(row.ID)) == 2 })
	thread := b.chatOf(row.ID)
	if thread[0].Role != chat.RoleUser || thread[1].Role != chat.RoleAssistant ||
		textOf(thread[0]) != "deploy with [REDACTED:github_token] from [repo]/deploy.sh" ||
		!strings.HasPrefix(textOf(thread[1]), "pong: deploy with [REDACTED:github_token]") {
		t.Fatalf("alice's chat as bob sees it: %+v", thread)
	}
	for _, r := range w.cloud.Records("tok-bob", "acme/app") {
		for _, leak := range []string{token, a.app, a.home} {
			if strings.Contains(string(r.Body), leak) {
				t.Errorf("%s %s holds %s: %s", r.Kind, r.ID, leak, r.Body)
			}
		}
	}

	// chat.send from bob reaches alice's session, and its answer comes back to bob.
	if cmd := sessionCommand(b, row.ID, wire.ActionChatSend, `{"text":"again"}`); cmd.Status != wire.StatusDone {
		t.Fatalf("chat.send: %+v", cmd)
	}
	waitFor(t, "the answer on alice's daemon", func() bool { return lastAssistantText(a.chatSnapshot(row.ID)) == "pong: again" })
	waitFor(t, "the answer on bob's daemon", func() bool {
		th := b.chatOf(row.ID)
		return len(th) == 4 && textOf(th[2]) == "again" && textOf(th[3]) == "pong: again"
	})

	// chat.permission from bob answers the agent's request on alice's session.
	if cmd := sessionCommand(b, row.ID, wire.ActionChatSend, `{"text":"ASK first"}`); cmd.Status != wire.StatusDone {
		t.Fatalf("chat.send: %+v", cmd)
	}
	waitFor(t, "the permission request", func() bool { return len(a.chatSnapshot(row.ID).Permissions) == 1 })
	if cmd := sessionCommand(b, row.ID, wire.ActionChatPermission, `{"id":"p1","allow":true}`); cmd.Status != wire.StatusDone {
		t.Fatalf("chat.permission: %+v", cmd)
	}
	waitFor(t, "the allowed tool's answer", func() bool { return lastAssistantText(a.chatSnapshot(row.ID)) == "pong: ASK first allowed" })
	// The request is answered: a second answer is the session refusing it.
	if cmd := sessionCommand(b, row.ID, wire.ActionChatPermission, `{"id":"p1","allow":false}`); cmd.Status != wire.StatusRejected {
		t.Errorf("a second chat.permission: %+v", cmd)
	}
}

// sessionRecords are the cloud's records of a session and its chat, by kind and id.
func sessionRecords(w *cloudWorld, session string) map[string]wire.Record {
	out := map[string]wire.Record{}
	for _, r := range w.cloud.Records("tok-alice", "acme/app") {
		if r.ID == session || strings.HasPrefix(r.ID, session+"/") {
			out[r.Kind+" "+r.ID] = r
		}
	}
	return out
}

func TestCloudPrivateSessionLeavesTheCloudOnce(t *testing.T) {
	w := newCloudWorld(t)
	a := w.newCloudDaemon("alice")
	row := a.newRepoChat("hello")
	waitFor(t, "the session and its chat in the cloud", func() bool { return len(sessionRecords(w, row.ID)) == 3 })

	var marked sessions.Row
	a.want(http.StatusOK, "POST", "/v1/sessions/"+row.ID+"/private", PrivateRequest{Private: true}, &marked)
	if !marked.Private {
		t.Fatalf("the reply: %+v", marked)
	}
	var got sessions.Row
	a.want(http.StatusOK, "GET", "/v1/sessions/"+row.ID, nil, &got)
	if stored, err := a.srv.store.GetSession(row.ID); err != nil || !stored.Private || !got.Private {
		t.Fatalf("the flag did not persist: %+v %+v %v", got, stored, err)
	}

	// Each record of the session is sent once more, deleted, with nothing in it.
	waitFor(t, "the session's records deleted", func() bool {
		for _, r := range sessionRecords(w, row.ID) {
			if !r.Deleted {
				return false
			}
		}
		return true
	})
	gone := sessionRecords(w, row.ID)
	if len(gone) != 3 {
		t.Fatalf("%d records after the deletion", len(gone))
	}
	for key, r := range gone {
		if string(r.Body) != "null" {
			t.Errorf("%s keeps a body: %s", key, r.Body)
		}
	}

	// The session goes on talking; a later pass (the one that pushes a new todo) sends none of it.
	a.want(http.StatusOK, "POST", "/v1/sessions/"+row.ID+"/chat/send", ChatSendRequest{Text: "secret plans"}, nil)
	waitFor(t, "the private answer", func() bool { return lastAssistantText(a.chatSnapshot(row.ID)) == "pong: secret plans" })
	if err := a.srv.store.SaveTodo(store.Todo{ID: "later", Repo: "app", Title: "After the private turn", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a later pass", func() bool {
		return slices.ContainsFunc(w.cloud.Records("tok-alice", "acme/app"), func(r wire.Record) bool { return r.ID == "later" })
	})
	after := sessionRecords(w, row.ID)
	if len(after) != len(gone) {
		t.Errorf("records of the private session: %d, then %d", len(gone), len(after))
	}
	for key, r := range after {
		if r.Seq != gone[key].Seq || !r.Deleted {
			t.Errorf("%s was written again while private: %+v", key, r)
		}
	}

	// Shared again, the whole thread goes back up.
	a.want(http.StatusOK, "POST", "/v1/sessions/"+row.ID+"/private", PrivateRequest{Private: false}, &marked)
	waitFor(t, "the shared thread back in the cloud", func() bool {
		recs := sessionRecords(w, row.ID)
		live := 0
		for _, r := range recs {
			if !r.Deleted {
				live++
			}
		}
		return live == 5 // the session and its four messages
	})
}

func TestCloudPrivateRouteChecks(t *testing.T) {
	h := newHarness(t)
	h.want(http.StatusNotFound, "POST", "/v1/sessions/nope/private", PrivateRequest{Private: true}, nil)
	row := h.newSession("plain")
	h.want(http.StatusBadRequest, "POST", "/v1/sessions/"+row.ID+"/private", "not an object", nil)
	var got sessions.Row
	h.want(http.StatusOK, "POST", "/v1/sessions/"+row.ID+"/private", PrivateRequest{Private: true}, &got)
	if !got.Private {
		t.Fatalf("%+v", got)
	}
}

// Snapshots never reads the thread of a private session, so nothing of it can reach the cloud.
func TestCloudSnapshotsNeverReadAPrivateThread(t *testing.T) {
	h := newHarness(t)
	now := time.Now()
	for _, s := range []store.Session{
		{ID: "shared", Name: "shared", Repo: "app", Status: "idle", StartedAt: now, StateAt: now},
		{ID: "private", Name: "private", Repo: "app", Status: "idle", StartedAt: now, StateAt: now, Private: true},
		{ID: "elsewhere", Name: "elsewhere", Repo: "site", Status: "idle", StartedAt: now, StateAt: now},
	} {
		if err := h.srv.store.SaveSession(s); err != nil {
			t.Fatal(err)
		}
	}
	var read []string
	l := cloudLocal{s: h.srv, thread: func(id string) []chat.Message {
		read = append(read, id)
		return []chat.Message{{Role: chat.RoleUser, Parts: []chat.Part{{Type: chat.PartText, Text: "hi"}}}}
	}}
	snaps, err := l.Snapshots(cloudsync.Repo{Name: "app", Path: h.home, Slug: "acme/app"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(read, []string{"shared"}) {
		t.Errorf("threads read: %v", read)
	}
	var ids []string
	for _, s := range snaps {
		ids = append(ids, s.Kind+" "+s.ID)
	}
	if !slices.Equal(ids, []string{"session shared", "chat shared/0"}) {
		t.Errorf("snapshots: %v", ids)
	}
}
