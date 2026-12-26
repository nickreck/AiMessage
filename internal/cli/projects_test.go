package cli

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/daemon"
	"github.com/nickreck/guild/internal/ipc"
	"github.com/nickreck/guild/internal/paths"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
)

// projectsDaemon serves the session list, the history and one work item, each holding the given
// sessions or work item, on a fresh GUILD_HOME.
func projectsDaemon(t *testing.T, sess []store.Session, w store.Work) {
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
	rows := make([]sessions.Row, len(sess))
	for i, s := range sess {
		rows[i] = sessions.Row{Session: s}
	}
	reply := func(body any) http.HandlerFunc {
		return func(rw http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(rw).Encode(body) }
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/health", reply(map[string]bool{"ok": true}))
	mux.HandleFunc("GET /v1/sessions", reply(map[string]any{"sessions": rows}))
	mux.HandleFunc("GET /v1/history", reply(map[string]any{"sessions": sess}))
	mux.HandleFunc("GET /v1/work", reply(daemon.WorkList{Work: []daemon.WorkSummary{{Work: w}}}))
	mux.HandleFunc("GET /v1/work/{id}", reply(daemon.WorkDetail{Work: w}))
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
}

func oneProjectSession() store.Session {
	return store.Session{ID: "11111111-aaaa", Name: "fix-login", Repo: "app", Tool: "claude", Model: "opus", Status: "working",
		StartedAt: time.Date(2026, 12, 1, 9, 30, 0, 0, time.Local)}
}

func twoProjectSession() store.Session {
	s := oneProjectSession()
	s.ExtraWorktrees = []store.SessionWorktree{{Repo: "mobile"}}
	return s
}

// lsOut runs guild ls with args and returns what it printed.
func lsOut(t *testing.T, args ...string) string {
	t.Helper()
	out, err := stdoutOf(t, func() error {
		if code := ls(args); code != 0 {
			return errors.New("ls failed")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestLsOfOneProjectSessionIsUnchanged(t *testing.T) {
	projectsDaemon(t, []store.Session{oneProjectSession()}, store.Work{})
	want := "● 11111111  fix-login  app  claude opus  working  \n"
	if got := lsOut(t); got != want {
		t.Fatalf("ls printed %q, want %q", got, want)
	}
}

func TestLsNamesEveryProjectOfASession(t *testing.T) {
	projectsDaemon(t, []store.Session{twoProjectSession()}, store.Work{})
	want := "● 11111111  fix-login  app + mobile  claude opus  working  \n"
	if got := lsOut(t); got != want {
		t.Fatalf("ls printed %q, want %q", got, want)
	}
}

func TestHistoryOfOneProjectSessionIsUnchanged(t *testing.T) {
	projectsDaemon(t, []store.Session{oneProjectSession()}, store.Work{})
	want := "11111111  fix-login  app  claude  Dec 1 09:30\n"
	if got := lsOut(t, "-a"); got != want {
		t.Fatalf("ls -a printed %q, want %q", got, want)
	}
}

func TestHistoryNamesEveryProjectOfASession(t *testing.T) {
	projectsDaemon(t, []store.Session{twoProjectSession()}, store.Work{})
	want := "11111111  fix-login  app + mobile  claude  Dec 1 09:30\n"
	if got := lsOut(t, "-a"); got != want {
		t.Fatalf("ls -a printed %q, want %q", got, want)
	}
}

func TestHistoryQueryMatchesAnExtraProject(t *testing.T) {
	for _, tc := range []struct {
		name  string
		sess  store.Session
		query string
		want  string
	}{
		{"extra project", twoProjectSession(), "mobile", "11111111  fix-login  app + mobile  claude  Dec 1 09:30\n"},
		{"primary project", twoProjectSession(), "app", "11111111  fix-login  app + mobile  claude  Dec 1 09:30\n"},
		{"project it lacks", oneProjectSession(), "mobile", "No closed sessions.\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			projectsDaemon(t, []store.Session{tc.sess}, store.Work{})
			got, err := stdoutOf(t, func() error { return historyCmd([]string{tc.query}) })
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("history %s printed %q, want %q", tc.query, got, tc.want)
			}
		})
	}
}

func TestWorkShowHeadline(t *testing.T) {
	for _, tc := range []struct {
		name   string
		extras []store.WorkRepo
		want   string
	}{
		{"one project", nil, "Search  app\n"},
		{"two projects", []store.WorkRepo{{Repo: "mobile", Base: "main"}}, "Search  app + mobile\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			projectsDaemon(t, nil, store.Work{ID: "w1", Title: "Search", Repo: "app", Phase: "planning", ExtraRepos: tc.extras})
			got, err := stdoutOf(t, func() error { return workCmd([]string{"show", "w1"}) })
			if err != nil {
				t.Fatal(err)
			}
			if first, _, _ := strings.Cut(got, "\n"); first+"\n" != tc.want {
				t.Fatalf("work show headline %q, want %q", first, tc.want)
			}
		})
	}
}
