package github

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// stubGH points ghBin at a script that writes its argv to args.log in its own
// temp dir, then runs body. It returns the args log path.
func stubGH(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "args.log")
	script := "#!/bin/sh\necho \"$@\" >> '" + log + "'\n" + body + "\n"
	bin := filepath.Join(dir, "gh")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	old := ghBin
	ghBin = bin
	t.Cleanup(func() { ghBin = old })
	return log
}

// listJSON makes the stub print the given JSON array for gh pr list.
func listJSON(t *testing.T, js string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "list.json")
	if err := os.WriteFile(file, []byte(js), 0o644); err != nil {
		t.Fatal(err)
	}
	return stubGH(t, "cat '"+file+"'")
}

const (
	passRun = `{"__typename":"CheckRun","name":"build","workflowName":"CI","status":"COMPLETED","conclusion":"SUCCESS","startedAt":"2026-01-01T10:00:00Z"}`
	failRun = `{"__typename":"CheckRun","name":"test","workflowName":"CI","status":"COMPLETED","conclusion":"FAILURE","startedAt":"2026-01-01T10:00:00Z"}`
	busyRun = `{"__typename":"CheckRun","name":"lint","workflowName":"CI","status":"IN_PROGRESS","conclusion":"","startedAt":"2026-01-01T10:00:00Z"}`
)

func pr(number int, rest string) string {
	out := fmt.Sprintf(`{"number":%[1]d,"url":"https://github.com/o/r/pull/%[1]d","state":"OPEN","title":"PR %[1]d","baseRefName":"main","headRefName":"b%[1]d"`, number)
	if rest != "" {
		out += "," + rest
	}
	return out + "}"
}

func TestListOpenAsksForCIReviewAndDraft(t *testing.T) {
	log := listJSON(t, "[]")
	if _, err := ListOpen(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	args, _ := os.ReadFile(log)
	for _, field := range []string{"statusCheckRollup", "reviewDecision", "isDraft", "--state open"} {
		if !strings.Contains(string(args), field) {
			t.Errorf("gh was not asked for %q: %s", field, args)
		}
	}
}

func TestListOpenCIStates(t *testing.T) {
	list := "[" + strings.Join([]string{
		pr(1, `"statusCheckRollup":[`+passRun+`,`+failRun+`]`),
		pr(2, `"statusCheckRollup":[`+passRun+`,`+busyRun+`]`),
		pr(3, `"statusCheckRollup":[`+passRun+`]`),
		pr(4, `"statusCheckRollup":[]`),
		pr(5, ``), // a gh that omits the field
		pr(6, `"statusCheckRollup":[{"__typename":"StatusContext","context":"lint","state":"FAILURE","targetUrl":"u"}]`),
	}, ",") + "]"
	listJSON(t, list)
	got, err := ListOpen(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	want := map[int]string{1: "failing", 2: "pending", 3: "passing", 4: "none", 5: "none", 6: "failing"}
	if len(got) != len(want) {
		t.Fatalf("got %d prs, want %d", len(got), len(want))
	}
	for _, p := range got {
		if p.CI != want[p.Number] {
			t.Errorf("PR %d ci = %q, want %q", p.Number, p.CI, want[p.Number])
		}
	}
}

func TestListOpenNewestRerunWins(t *testing.T) {
	oldFail := `{"__typename":"CheckRun","name":"test","workflowName":"CI","status":"COMPLETED","conclusion":"FAILURE","startedAt":"2026-01-01T10:00:00Z"}`
	newPass := `{"__typename":"CheckRun","name":"test","workflowName":"CI","status":"COMPLETED","conclusion":"SUCCESS","startedAt":"2026-01-01T11:00:00Z"}`
	otherFail := `{"__typename":"CheckRun","name":"test","workflowName":"Other","status":"COMPLETED","conclusion":"FAILURE","startedAt":"2026-01-01T09:00:00Z"}`
	// The newer passing run is listed first, so the order of the entries
	// must not decide the result.
	listJSON(t, "["+
		pr(1, `"statusCheckRollup":[`+oldFail+`,`+newPass+`]`)+","+
		pr(2, `"statusCheckRollup":[`+newPass+`,`+oldFail+`]`)+","+
		pr(3, `"statusCheckRollup":[`+newPass+`,`+otherFail+`]`)+"]")
	got, err := ListOpen(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	want := map[int]string{1: "passing", 2: "passing", 3: "failing"}
	for _, p := range got {
		if p.CI != want[p.Number] {
			t.Errorf("PR %d ci = %q, want %q (another workflow's failure still counts)", p.Number, p.CI, want[p.Number])
		}
	}
}

func TestListOpenPassesReviewAndDraftThrough(t *testing.T) {
	listJSON(t, "["+
		pr(1, `"reviewDecision":"CHANGES_REQUESTED","isDraft":false`)+","+
		pr(2, `"reviewDecision":"APPROVED","isDraft":true`)+","+
		pr(3, `"reviewDecision":"","isDraft":false`)+","+
		pr(4, `"reviewDecision":"REVIEW_REQUIRED"`)+"]")
	got, err := ListOpen(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	type state struct {
		review string
		draft  bool
	}
	want := map[int]state{1: {"CHANGES_REQUESTED", false}, 2: {"APPROVED", true}, 3: {"", false}, 4: {"REVIEW_REQUIRED", false}}
	for _, p := range got {
		if (state{p.Review, p.Draft}) != want[p.Number] {
			t.Errorf("PR %d = review %q draft %v, want %+v", p.Number, p.Review, p.Draft, want[p.Number])
		}
	}
}

func TestListOpenKeepsPRFieldsAndSortsNewestFirst(t *testing.T) {
	listJSON(t, "["+pr(3, ``)+","+pr(12, ``)+","+pr(7, ``)+"]")
	got, err := ListOpen(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].Number != 12 || got[1].Number != 7 || got[2].Number != 3 {
		t.Fatalf("order = %+v", got)
	}
	first := got[0]
	if first.Title != "PR 12" || first.Base != "main" || first.Head != "b12" || first.State != "OPEN" ||
		first.URL != "https://github.com/o/r/pull/12" {
		t.Errorf("PR fields lost: %+v", first.PR)
	}
}

func TestListOpenEmpty(t *testing.T) {
	listJSON(t, "[]")
	got, err := ListOpen(t.TempDir())
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("got %v, %v; want an empty, non-nil list", got, err)
	}
}

func TestListOpenGHFailureIsAnError(t *testing.T) {
	stubGH(t, "echo 'gh: not logged in' >&2; exit 4")
	got, err := ListOpen(t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "not logged in") {
		t.Fatalf("err = %v, want gh's reason", err)
	}
	if got != nil {
		t.Errorf("got %v with an error", got)
	}
}

func TestListOpenMalformedJSONIsAnError(t *testing.T) {
	for name, out := range map[string]string{"garbage": "not json", "truncated": `[{"number":1`, "object": `{"number":1}`, "empty": ""} {
		listJSON(t, out)
		if got, err := ListOpen(t.TempDir()); err == nil {
			t.Errorf("%s: want an error, got %v", name, got)
		}
	}
}
