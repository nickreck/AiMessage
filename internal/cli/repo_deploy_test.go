package cli

import (
	"encoding/json"
	"net/http"
	"os"
	"sync"
	"testing"

	"github.com/nickreck/guild/internal/ipc"
	"github.com/nickreck/guild/internal/paths"
)

// deployDaemon serves the health check and PATCH /v1/repos/{name}/deploy on a fresh GUILD_HOME and returns the calls it
// got, each as "name workflow".
func deployDaemon(t *testing.T) func() []string {
	t.Helper()
	home, err := os.MkdirTemp("", "g") // short: a socket path has a length limit
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	t.Setenv("GUILD_HOME", home)
	if err := paths.Ensure(); err != nil {
		t.Fatal(err)
	}
	ln, err := ipc.Listen(paths.Socket())
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var calls []string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/health", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]bool{"ok": true})
	})
	mux.HandleFunc("PATCH /v1/repos/{name}/deploy", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		calls = append(calls, r.PathValue("name")+" "+body["workflow"])
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]string{"name": r.PathValue("name"), "deploy_workflow": body["workflow"]})
	})
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), calls...)
	}
}

func TestRepoDeploySetsAndClearsTheWorkflow(t *testing.T) {
	if !isRepoVerb("deploy") {
		t.Fatal("deploy must be a repo verb, not a repo name")
	}
	calls := deployDaemon(t)
	for _, args := range [][]string{{"deploy", "shop", "Deploy", "to", "production"}, {"deploy", "shop", "--clear"}} {
		if _, err := stdoutOf(t, func() error { return repoCmd(args) }); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	if got := calls(); len(got) != 2 || got[0] != "shop Deploy to production" || got[1] != "shop " {
		t.Fatalf("calls = %q", got)
	}
}

func TestRepoDeployNeedsAWorkflow(t *testing.T) {
	calls := deployDaemon(t)
	for _, args := range [][]string{{"deploy"}, {"deploy", "shop"}, {"deploy", "shop", "deploy.yml", "--clear"},
		{"deploy", "shop", "--clear", "deploy.yml"}, {"deploy", "shop", "--json"}, {"deploy", "shop", "Deploy", "--to", "prod"}} {
		if err := repoCmd(args); err == nil {
			t.Fatalf("%v must be a usage error", args)
		}
	}
	if got := calls(); len(got) != 0 {
		t.Fatalf("a usage error called the daemon: %q", got)
	}
}
