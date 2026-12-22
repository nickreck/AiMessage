package cli

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/nickreck/guild/internal/daemon"
	"github.com/nickreck/guild/internal/ipc"
	"github.com/nickreck/guild/internal/paths"
	"github.com/nickreck/guild/internal/store"
)

// linkDaemon answers the link routes with a canned link and returns the calls it got, each as
// "METHOD path body".
func linkDaemon(t *testing.T) func() []string {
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
	view := daemon.LinkView{
		ItemLink: store.ItemLink{ID: "l1", Kind: store.LinkBuildsOn, FromID: "e1", ToID: "w1", State: store.LinkSuggested},
		From:     daemon.LinkItem{Kind: "errand", ID: "e1", Title: "Faster search"},
		To:       daemon.LinkItem{Kind: "commission", ID: "w1", Title: "Search"},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		raw, _ := json.Marshal(body)
		mu.Lock()
		calls = append(calls, strings.TrimSpace(r.Method+" "+r.URL.RequestURI()+" "+string(raw)))
		mu.Unlock()
		switch {
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(daemon.LinkList{Links: []daemon.LinkView{view}})
		default:
			_ = json.NewEncoder(w).Encode(view)
		}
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

func TestLinkFormsCallTheRightRoute(t *testing.T) {
	calls := linkDaemon(t)
	for _, tc := range []struct {
		args []string
		call string
	}{
		{[]string{"ls", "w1"}, "GET /v1/links?item=w1 null"},
		{[]string{"ls", "w1", "--json"}, "GET /v1/links?item=w1 null"},
		{[]string{"add", "e1", "builds-on", "w1"}, `POST /v1/links {"from":"e1","kind":"builds_on","to":"w1"}`},
		{[]string{"add", "e1", "related-to", "w1"}, `POST /v1/links {"from":"e1","kind":"related_to","to":"w1"}`},
		{[]string{"keep", "l1"}, "POST /v1/links/l1/confirm null"},
		{[]string{"rm", "l1"}, "DELETE /v1/links/l1 null"},
	} {
		if _, err := stdoutOf(t, func() error { return linkCmd(tc.args) }); err != nil {
			t.Fatalf("%v: %v", tc.args, err)
		}
		got := calls()
		if last := got[len(got)-1]; last != tc.call {
			t.Errorf("%v: called %q, want %q", tc.args, last, tc.call)
		}
	}
}

func TestLinkLsPrintsTheLinkFromEachEnd(t *testing.T) {
	linkDaemon(t)
	for item, want := range map[string]string{
		"e1": "suggested builds on   commission Search (w1)  l1",
		"w1": "suggested built on by errand     Faster search (e1)  l1",
	} {
		out, err := stdoutOf(t, func() error { return linkCmd([]string{"ls", item}) })
		if err != nil || strings.Join(strings.Fields(out), " ") != strings.Join(strings.Fields(want), " ") {
			t.Errorf("%s: %q %v, want %q", item, out, err, want)
		}
	}
}

func TestLinkUnknownFormsPrintUsage(t *testing.T) {
	calls := linkDaemon(t)
	for _, args := range [][]string{nil, {"ls"}, {"ls", "w1", "--wide"}, {"add", "e1", "builds-on"}, {"add", "e1", "likes", "w1"},
		{"add", "e1", "builds_on", "w1"}, {"keep"}, {"keep", "l1", "l2"}, {"rm"}, {"mend", "l1"}} {
		if err := linkCmd(args); err != errUsage {
			t.Errorf("%v: %v, want a usage error", args, err)
		}
	}
	if got := calls(); len(got) != 0 {
		t.Fatalf("a usage error calls nothing: %q", got)
	}
}

func TestLinkIsACommandWithHelp(t *testing.T) {
	if !isCommand("link") {
		t.Error("link is not routed")
	}
	for _, form := range []string{"link ls ITEM [--json]", "link add ITEM builds-on|related-to OTHER", "link keep LINK", "link rm LINK"} {
		if !strings.Contains(helpText, "guild "+form) {
			t.Errorf("--help lacks %q", form)
		}
	}
}
