package cli

import (
	"strings"
	"testing"
	"time"
)

func TestWorkMCPWorkerListsOnlyWorkerToolsAndRepeatsAConsultWithTheSameKey(t *testing.T) {
	f := &fakeDaemon{reply: map[string]any{"status": "pending"}}
	call := `{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"consult_manager","arguments":{"kind":"ambiguity","question":"Which?","context":"c"}}}`
	srv := workMCPServer("worker", workForward("S2", "tok", f.do, 1, time.Millisecond), nil)
	var out strings.Builder
	in := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}` + "\n" +
		strings.Replace(call, "%d", "2", 1) + "\n" + strings.Replace(call, "%d", "3", 1) + "\n"
	if err := srv.Serve(strings.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	for _, name := range []string{"get_plan", "consult_manager", "report_progress", "report_done"} {
		if !strings.Contains(lines[0], `"`+name+`"`) {
			t.Errorf("worker tool %s missing: %s", name, lines[0])
		}
	}
	for _, name := range []string{"ask_owner", "answer_worker", "complete_work", "submit_plan"} {
		if strings.Contains(lines[0], `"`+name+`"`) {
			t.Errorf("the worker must not be offered %s", name)
		}
	}
	if len(f.calls) != 2 || f.calls[0]["idem_key"] == "" || f.calls[0]["idem_key"] != f.calls[1]["idem_key"] {
		t.Fatalf("the same consult repeated must carry the same key: %v", f.calls)
	}
	// A different question is a different consult; other tools get fresh keys.
	if idemFor("consult_manager", map[string]any{"question": "A"}) == idemFor("consult_manager", map[string]any{"question": "B"}) {
		t.Fatal("different consults share a key")
	}
	if idemFor("report_done", nil) == idemFor("report_done", nil) {
		t.Fatal("other calls get a fresh key each time")
	}
}
