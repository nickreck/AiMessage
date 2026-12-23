//go:build integration

package daemon

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/agents"
	"github.com/nickreck/guild/internal/chat"
	"github.com/nickreck/guild/internal/events"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
)

// roleProfile is a profile a test installs: it only applies to manager sessions.
func roleProfile(rec store.Session) agents.Profile {
	if rec.Role != sessions.RoleManager {
		return agents.Profile{}
	}
	return agents.Profile{
		PermissionMode:     "dontAsk",
		AllowedTools:       []string{"mcp__x__*"},
		DisallowedTools:    []string{"Edit", "Write"},
		AppendSystemPrompt: "ROLEPROMPT",
		AddDirs:            []string{"/tmp/extra-dir"},
		Env:                []string{"ROLE_ENV=1"},
	}
}

func (h *harness) launches() []string {
	var out []string
	for _, l := range strings.Split(strings.TrimSpace(h.argvLog()), "\n") {
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}

func (h *harness) waitLaunches(n int) []string {
	h.t.Helper()
	var got []string
	waitFor(h.t, "launches logged", func() bool { got = h.launches(); return len(got) >= n })
	return got
}

func wantProfile(t *testing.T, label, argv string) {
	t.Helper()
	for _, w := range []string{"--permission-mode dontAsk", "--allowedTools mcp__x__*", "--disallowedTools Edit,Write", "--append-system-prompt ROLEPROMPT", "--add-dir /tmp/extra-dir"} {
		if !strings.Contains(argv, w) {
			t.Errorf("%s: argv %q lacks %q", label, argv, w)
		}
	}
	if strings.Contains(argv, "--permission-mode auto") {
		t.Errorf("%s: auto mode must not be passed with a profile: %q", label, argv)
	}
}

func TestProfileAppliesOnCreateRestoreRetryAndFallback(t *testing.T) {
	h := newHarness(t)
	useChatAgent(t, h)
	h.srv.sess.Profile = roleProfile
	h.want(200, "POST", "/v1/settings", SettingRequest{Key: "claude_fallback", Value: "haiku"}, nil)
	h.want(200, "POST", "/v1/settings", SettingRequest{Key: "claude_args", Value: `["--permission-mode","bypassPermissions","--dangerously-skip-permissions","--verbose"]`}, nil)

	row := h.create(sessions.CreateRequest{NoRepo: true, Tool: "claude", Model: "opus", Name: "m", Mode: "chat", Role: "manager"})
	if row.Role != "manager" {
		t.Fatalf("role %q", row.Role)
	}
	wantProfile(t, "create", h.waitLaunches(1)[0])
	first := h.launches()[0]
	for _, bad := range []string{"bypassPermissions", "dangerously"} {
		if strings.Contains(first, bad) {
			t.Errorf("claude_args %q must be filtered for a manager: %q", bad, first)
		}
	}
	if !strings.Contains(first, "--verbose") {
		t.Errorf("harmless claude_args kept: %q", first)
	}

	// retry, with the fallback model
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/retry", nil, nil)
	got := h.waitLaunches(2)
	wantProfile(t, "retry", got[1])
	if !strings.Contains(got[1], "haiku") {
		t.Errorf("fallback model missing: %q", got[1])
	}

	// restore after a restart
	h.srv.sess.Shutdown()
	if err := os.MkdirAll(filepath.Join(h.home, ".claude", "projects", "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.home, ".claude", "projects", "x", row.ProviderSession+".jsonl"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h.srv.sess = sessions.New(h.srv.store, events.New(), "guild")
	h.srv.sess.Profile = roleProfile
	if err := h.srv.sess.Restore(); err != nil {
		t.Fatal(err)
	}
	got = h.waitLaunches(3)
	wantProfile(t, "restore", got[2])
	if !strings.Contains(got[2], "--resume") {
		t.Errorf("restore should resume: %q", got[2])
	}
}

func TestSessionWithoutARoleLaunchesAsBefore(t *testing.T) {
	h := newHarness(t)
	useChatAgent(t, h)
	h.srv.sess.Profile = roleProfile
	h.want(200, "POST", "/v1/settings", SettingRequest{Key: "claude_args", Value: `["--permission-mode","plan"]`}, nil)
	h.create(sessions.CreateRequest{NoRepo: true, Tool: "claude", Model: "opus", Name: "plain", Mode: "chat"})
	argv := h.waitLaunches(1)[0]
	if !strings.Contains(argv, "--permission-mode auto") || !strings.Contains(argv, "--permission-mode plan") {
		t.Errorf("an ordinary session keeps auto and its claude_args: %q", argv)
	}
	for _, no := range []string{"--allowedTools", "--disallowedTools", "--append-system-prompt", "--add-dir", "--mcp-config"} {
		if strings.Contains(argv, no) {
			t.Errorf("unexpected %s: %q", no, argv)
		}
	}
}

func TestRoleValidationAndLockdown(t *testing.T) {
	h := newHarness(t)
	useChatAgent(t, h)
	if code := h.call("POST", "/v1/sessions", sessions.CreateRequest{NoRepo: true, Tool: "claude", Model: "opus", Mode: "chat", Role: "boss"}, nil); code != 400 {
		t.Fatalf("bad role: %d", code)
	}
	if code := h.call("POST", "/v1/sessions", sessions.CreateRequest{NoRepo: true, Tool: "claude", Model: "opus", Mode: "chat", Policy: "write"}, nil); code != 400 {
		t.Fatalf("bad policy: %d", code)
	}
	// a quick session is ordinary otherwise
	q := h.create(sessions.CreateRequest{NoRepo: true, Tool: "claude", Model: "opus", Mode: "chat", Role: "quick"})
	if q.Role != "quick" {
		t.Fatalf("%+v", q.Session)
	}
	h.setMode(q.ID, "terminal")

	m := h.create(sessions.CreateRequest{NoRepo: true, Tool: "claude", Model: "opus", Role: "manager", Name: "m"})
	if m.Mode != "chat" {
		t.Fatalf("a manager is a chat session, got %q", m.Mode)
	}
	for _, a := range m.Actions {
		if a == "view" {
			t.Errorf("a manager cannot switch views: %v", m.Actions)
		}
	}
	if code := h.call("POST", "/v1/sessions/"+m.ID+"/mode", ModeRequest{Mode: "terminal"}, nil); code != 400 && code != 409 {
		t.Errorf("terminal switch: %d", code)
	}
	if code := h.call("POST", "/v1/sessions/"+m.ID+"/chat/permission-mode", ChatPermissionModeRequest{Mode: "plan"}, nil); code != 409 {
		t.Errorf("permission mode: %d", code)
	}
	if code := h.call("POST", "/v1/sessions/"+m.ID+"/model", map[string]any{"model": "grok-4", "tool": "grok"}, nil); code == 200 {
		t.Errorf("cross-tool model change allowed")
	}
	if code := h.call("POST", "/v1/sessions/"+m.ID+"/chrome", ChromeRequest{On: true}, nil); code == 200 {
		t.Errorf("chrome allowed")
	}
	// a planner may switch model within Claude, on its own conversation
	var switched sessions.Row
	h.want(200, "POST", "/v1/sessions/"+m.ID+"/model", map[string]any{"model": "sonnet"}, &switched)
	if switched.Model != "sonnet" || switched.Tool != "claude" || switched.ProviderSession != m.ProviderSession {
		t.Errorf("a planner keeps its conversation: %+v", switched.Session)
	}
	// a builder's model is the routing's setting: no switching at all
	wk := h.create(sessions.CreateRequest{NoRepo: true, Tool: "claude", Model: "opus", Role: "worker", Name: "w"})
	h.want(409, "POST", "/v1/sessions/"+wk.ID+"/model", map[string]any{"model": "sonnet"}, nil)
	// a read-only policy locks the same way, without a role
	ro := h.create(sessions.CreateRequest{NoRepo: true, Tool: "claude", Model: "opus", Policy: "readonly", Name: "ro"})
	if ro.Policy != "readonly" {
		t.Fatalf("%+v", ro.Session)
	}
	if code := h.call("POST", "/v1/sessions/"+ro.ID+"/chat/permission-mode", ChatPermissionModeRequest{Mode: "plan"}, nil); code != 409 {
		t.Errorf("read-only permission mode: %d", code)
	}
}

func TestSendAsCarriesItsSourceAndStaysQuiet(t *testing.T) {
	h := newHarness(t)
	useChatAgent(t, h)
	sub, unsub := h.srv.bus.Subscribe()
	var mu sync.Mutex
	notified := map[string]bool{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for e := range sub {
			if e.Type == "notify" {
				if d, ok := e.Data.(map[string]string); ok {
					mu.Lock()
					notified[d["id"]] = true
					mu.Unlock()
				}
			}
		}
	}()
	defer func() { unsub(); <-done }()

	mgr := h.create(sessions.CreateRequest{NoRepo: true, Tool: "claude", Model: "opus", Role: "manager", Name: "m"})
	quick := h.create(sessions.CreateRequest{NoRepo: true, Tool: "claude", Model: "opus", Role: "quick", Name: "q", Mode: "chat"})
	before, _ := h.srv.store.GetSession(mgr.ID)

	ch, err := h.srv.sess.Chat(mgr.ID)
	if err != nil {
		t.Fatal(err)
	}
	msgID, err := ch.SendAs("plan is ready", chat.SourceWorker)
	if err != nil || msgID == "" {
		t.Fatalf("SendAs: %q %v", msgID, err)
	}
	if _, err := ch.SendAs("x", "stranger"); err == nil {
		t.Error("unknown source accepted")
	}
	waitFor(t, "answer", func() bool {
		return strings.HasPrefix(lastAssistantText(h.chatSnapshot(mgr.ID)), "pong: [from worker] plan is ready")
	})
	snap := h.chatSnapshot(mgr.ID)
	var found bool
	for _, m := range snap.Messages {
		if m.ID == msgID {
			found = true
			if m.Source != "worker" || m.Parts[0].Text != "[from worker] plan is ready" || m.Role != chat.RoleUser {
				t.Errorf("%+v", m)
			}
			waitFor(t, "delivered", func() bool {
				for _, x := range h.chatSnapshot(mgr.ID).Messages {
					if x.ID == msgID {
						return x.Delivered
					}
				}
				return false
			})
		}
	}
	if !found {
		t.Fatalf("message %s not in snapshot", msgID)
	}
	// the owner's own message has no source
	qc, _ := h.srv.sess.Chat(quick.ID)
	if _, err := qc.SendAs("hi there", chat.SourceOwner); err != nil {
		t.Fatal(err)
	}
	if first := h.chatSnapshot(quick.ID).Messages[0]; first.Source != "" || first.Parts[0].Text != "hi there" {
		t.Errorf("%+v", first)
	}

	// the hook that fires for every prompt must not reorder a manager, but still reorders a quick session
	h.srv.sess.SetClock(func() time.Time { return time.Now().Add(time.Hour) })
	h.want(200, "POST", "/v1/sessions/"+mgr.ID+"/state", map[string]any{"state": "working", "prompted": true}, nil)
	h.want(200, "POST", "/v1/sessions/"+quick.ID+"/state", map[string]any{"state": "working", "prompted": true}, nil)
	after, _ := h.srv.store.GetSession(mgr.ID)
	if !after.LastPromptAt.Equal(before.LastPromptAt) {
		t.Errorf("manager reordered: %v -> %v", before.LastPromptAt, after.LastPromptAt)
	}
	qa, _ := h.srv.store.GetSession(quick.ID)
	if !qa.LastPromptAt.After(before.LastPromptAt.Add(30 * time.Minute)) {
		t.Errorf("quick session should be bumped: %v", qa.LastPromptAt)
	}

	// when both turns have ended and settled, the quick session notifies and the manager does not
	h.srv.sess.SetClock(func() time.Time { return time.Now().Add(2 * time.Hour) })
	waitFor(t, "quick notify", func() bool {
		h.srv.sess.Tick()
		mu.Lock()
		defer mu.Unlock()
		return notified[quick.ID]
	})
	h.srv.sess.Tick()
	mu.Lock()
	defer mu.Unlock()
	if notified[mgr.ID] {
		t.Error("a manager session must not notify")
	}
}

func TestCreateSendsAttachmentsWithTheFirstPrompt(t *testing.T) {
	h := newHarness(t)
	useChatAgent(t, h)
	png := base64.StdEncoding.EncodeToString([]byte("\x89PNG fake"))
	row := h.create(sessions.CreateRequest{NoRepo: true, Tool: "claude", Model: "opus", Mode: "chat", Role: "quick", Prompt: "look at this",
		Attachments: []sessions.CreateAttachment{{Name: "shot.png", MediaType: "image/png", Data: png}}})
	waitFor(t, "answer", func() bool { return lastAssistantText(h.chatSnapshot(row.ID)) != "" })
	snap := h.chatSnapshot(row.ID)
	first := snap.Messages[0]
	var img *chat.Part
	for i := range first.Parts {
		if first.Parts[i].Type == chat.PartImage {
			img = &first.Parts[i]
		}
	}
	if img == nil || img.Name != "shot.png" {
		t.Fatalf("no image on the first message: %+v", first)
	}
	if _, err := os.Stat(img.Path); err != nil {
		t.Errorf("attachment not saved: %v", err)
	}
	if !strings.Contains(img.Path, row.ID) {
		t.Errorf("saved outside the session folder: %s", img.Path)
	}
	// a bad attachment fails the create and leaves no folder
	if code := h.call("POST", "/v1/sessions", sessions.CreateRequest{NoRepo: true, Tool: "claude", Model: "opus", Mode: "chat", Prompt: "x",
		Attachments: []sessions.CreateAttachment{{Name: "a", Data: "!!"}}}, nil); code != 400 {
		t.Errorf("bad attachment: %d", code)
	}
}
