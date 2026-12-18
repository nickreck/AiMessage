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

// TestLiveClaudeWorkerConsultRoundTrip starts a real Claude (Haiku) as a work item's worker and plays
// the manager itself: it writes the plan, waits for the worker's consult_manager call (through the real
// `aimessage work-mcp` process and the daemon's socket), answers it with answer_worker and waits for the
// worker's report_done to carry the answer. Opt-in, never run in CI, because it needs a signed-in claude
// and spends a little: AIMESSAGE_LIVE_CLAUDE=1 go test ./internal/daemon -run LiveClaudeWorker.
func TestLiveClaudeWorkerConsultRoundTrip(t *testing.T) {
	if os.Getenv("AIMESSAGE_LIVE_CLAUDE") != "1" {
		t.Skip("set AIMESSAGE_LIVE_CLAUDE=1 to run the real claude")
	}
	claude, err := exec.LookPath("claude")
	if err != nil {
		t.Skip("claude is not installed")
	}
	realHome, _ := os.UserHomeDir()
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
	cfg.WorkWorkerModel = "haiku"
	if err := st.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	bus := events.New()
	srv := &Server{store: st, bus: bus, mem: mem, quit: make(chan struct{}), loopDone: make(chan struct{}), stopped: make(chan struct{}),
		sess: sessions.New(st, bus, exe)}
	srv.sess.Profile = srv.profileFor
	mux := http.NewServeMux()
	srv.routes(mux)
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
		Objective: "This is a test of the tooling. Do nothing at all and call no tools; just end your turn."})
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
	id := d.Work.ID
	// The test is the manager: it writes the plan and hands it off (Free rein), which starts the real worker.
	svc := srv.workSvc()
	if _, err := svc.Call(id, "manager", "update_plan", map[string]any{"body": "This is a test of the tooling, not a coding task. " +
		"Step 1: call the consult_manager tool exactly once with kind ambiguity, question \"Which color?\" and context \"test\". " +
		"Step 2: call report_done with summary set to exactly the answer you were given, and verification \"none\". Then stop. Do not read or edit any file.",
		"change_note": "live"}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Call(id, "manager", "submit_plan", nil, ""); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Minute)
	answered := false
	for time.Now().Before(deadline) {
		if cs, _ := st.OpenConsults(id); len(cs) > 0 && !answered {
			if _, err := svc.Call(id, "manager", "answer_worker", map[string]any{"consult_id": float64(cs[0].ID), "answer": "PURPLE", "class": "none", "facts": noFacts()}, ""); err != nil {
				t.Fatal(err)
			}
			answered = true
			t.Logf("the worker consulted: %q; answered", cs[0].Body)
		}
		entries, _ := st.ListEntries(id, 0, 0)
		for _, e := range entries {
			if e.Kind == "progress" && e.Data["done"] == true {
				if !strings.Contains(strings.ToUpper(e.Body), "PURPLE") {
					t.Fatalf("the worker's report does not carry the answer: %s", e.Body)
				}
				t.Logf("the worker reported done with the answer: %s", e.Body)
				return
			}
		}
		w, _ := st.GetWork(id)
		if w.WorkerSession != "" {
			if ch, err := srv.sess.Chat(w.WorkerSession); err == nil && strings.Contains(ch.Transcript(4000), "Not logged in") {
				t.Skip("claude is not signed in in the environment the daemon gives its sessions (it drops CLAUDE_CODE_* variables)")
			}
		}
		time.Sleep(2 * time.Second)
	}
	w, _ := st.GetWork(id)
	if ch, err := srv.sess.Chat(w.WorkerSession); err == nil {
		t.Logf("worker transcript tail:\n%s", ch.Transcript(4000))
	}
	t.Fatal("the consult round trip did not complete")
}
