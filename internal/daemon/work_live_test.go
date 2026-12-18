package daemon

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/aimessage/internal/events"
	"github.com/nickreck/aimessage/internal/ipc"
	"github.com/nickreck/aimessage/internal/memory"
	"github.com/nickreck/aimessage/internal/paths"
	"github.com/nickreck/aimessage/internal/sessions"
	"github.com/nickreck/aimessage/internal/store"
)

// TestLiveClaudeManagerPostsACheckpoint starts a real Claude (Haiku) as a work item's manager on a tiny
// temp repository and waits for it to call the work server's post_checkpoint tool through the real
// `aimessage work-mcp` process and the daemon's socket. It is opt-in, never run in CI, because it needs a
// signed-in claude and spends a little: AIMESSAGE_LIVE_CLAUDE=1 go test ./internal/daemon -run LiveClaudeManager.
func TestLiveClaudeManagerPostsACheckpoint(t *testing.T) {
	if os.Getenv("AIMESSAGE_LIVE_CLAUDE") != "1" {
		t.Skip("set AIMESSAGE_LIVE_CLAUDE=1 to run the real claude")
	}
	claude, err := exec.LookPath("claude")
	if err != nil {
		t.Skip("claude is not installed")
	}
	realHome, _ := os.UserHomeDir()
	// A short folder: the daemon socket path must fit in 103 bytes. Everything aimessage writes goes here.
	home, err := os.MkdirTemp("/tmp", "aimw")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	t.Setenv("AIMESSAGE_HOME", home)
	t.Setenv("AIMESSAGE_EMBEDDER", "hash")
	t.Setenv("HOME", realHome) // claude needs its sign-in
	if err := paths.Ensure(); err != nil {
		t.Fatal(err)
	}

	_, thisFile, _, _ := runtime.Caller(0)
	root := filepath.Join(filepath.Dir(thisFile), "..", "..")
	exe := filepath.Join(t.TempDir(), "aimessage")
	build := exec.Command("go", "build", "-o", exe, "./cmd/aimessage")
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building aimessage: %v\n%s", err, out)
	}

	st, err := store.Open(paths.DB())
	if err != nil {
		t.Fatal(err)
	}
	mem, err := memory.Open(paths.MemoryDB())
	if err != nil {
		t.Fatal(err)
	}
	cfg, _ := st.LoadConfig()
	cfg.ClaudePath = claude
	cfg.MemoryEnabled = false
	if err := st.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	bus := events.New()
	srv := &Server{store: st, bus: bus, mem: mem, quit: make(chan struct{}), loopDone: make(chan struct{}), stopped: make(chan struct{}),
		sess: sessions.New(st, bus, exe)}
	srv.sess.Profile = srv.profileFor
	mux := http.NewServeMux()
	srv.routes(mux)
	// The real socket, so the work-mcp subprocess can reach the daemon.
	ln, err := ipc.Listen(paths.Socket())
	if err != nil {
		t.Fatal(err)
	}
	hs := &http.Server{Handler: mux}
	go func() { _ = hs.Serve(ln) }()
	api := httptest.NewServer(mux)
	srv.startWork(nil)
	t.Cleanup(func() {
		api.Close()
		stopWork(srv)
		_ = hs.Close()
		_ = ln.Close()
		srv.sess.Shutdown()
		_ = mem.Close()
		_ = st.Close()
	})

	repo := gitRepo(t)
	body, _ := json.Marshal(WorkCreateRequest{Title: "live", Repo: repo, Autonomy: 1, ManagerModel: "haiku",
		Objective: "This is a test of the tooling. Do not investigate. Call the post_checkpoint tool exactly once with kind finding, title hello and body hi, then stop."})
	resp, err := http.Post(api.URL+"/v1/work", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	var d WorkDetail
	_ = json.NewDecoder(resp.Body).Decode(&d)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("create: %d", resp.StatusCode)
	}
	deadline := time.Now().Add(4 * time.Minute)
	for time.Now().Before(deadline) {
		entries, _ := st.ListEntries(d.Work.ID, 0, 0)
		for _, e := range entries {
			if e.Kind == "checkpoint" && e.Title == "hello" {
				t.Logf("the manager posted checkpoint #%d: %s", e.ID, e.Body)
				return
			}
		}
		if ch, err := srv.sess.Chat(d.Work.ManagerSession); err == nil && strings.Contains(ch.Transcript(4000), "Not logged in") {
			t.Skip("claude is not signed in in the environment the daemon gives its sessions (it drops CLAUDE_CODE_* variables)")
		}
		time.Sleep(2 * time.Second)
	}
	if ch, err := srv.sess.Chat(d.Work.ManagerSession); err == nil {
		t.Logf("transcript tail:\n%s", ch.Transcript(4000))
	}
	t.Fatal("the manager never called post_checkpoint")
}
