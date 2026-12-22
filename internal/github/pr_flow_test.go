package github

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func TestViewDetailRefParsesBodyMergeStateAndHead(t *testing.T) {
	listJSON(t, pr(7, `"isDraft":true,"body":"Why and how","mergeStateStatus":"BLOCKED","headRefOid":"abc123"`))
	d, err := ViewDetailRef(t.TempDir(), "7")
	if err != nil {
		t.Fatal(err)
	}
	if d.Body != "Why and how" || d.MergeState != "BLOCKED" || d.HeadSHA != "abc123" || !d.Draft {
		t.Errorf("detail = %+v", d)
	}
}

func TestViewDetailRefAsksForNewFields(t *testing.T) {
	log := listJSON(t, pr(7, ""))
	if _, err := ViewDetailRef(t.TempDir(), "7"); err != nil {
		t.Fatal(err)
	}
	args, _ := os.ReadFile(log)
	for _, f := range []string{"body", "mergeStateStatus", "headRefOid"} {
		if !strings.Contains(string(args), f) {
			t.Errorf("gh not asked for %q: %s", f, args)
		}
	}
}

func TestViewDetailRefMissingNewFieldsAreEmpty(t *testing.T) {
	listJSON(t, pr(7, ""))
	d, err := ViewDetailRef(t.TempDir(), "7")
	if err != nil {
		t.Fatal(err)
	}
	if d.Body != "" || d.MergeState != "" || d.HeadSHA != "" {
		t.Errorf("detail = %+v", d)
	}
}

func TestReadyRunsPRReady(t *testing.T) {
	log := stubGH(t, "")
	if err := Ready(t.TempDir(), 12); err != nil {
		t.Fatal(err)
	}
	args, _ := os.ReadFile(log)
	if strings.TrimSpace(string(args)) != "pr ready 12" {
		t.Errorf("args = %q", args)
	}
}

func TestReadyReturnsGHError(t *testing.T) {
	stubGH(t, "echo nope >&2; exit 1")
	if err := Ready(t.TempDir(), 12); err == nil || !strings.Contains(err.Error(), "nope") {
		t.Errorf("err = %v", err)
	}
}

func TestAddLabelsOneCall(t *testing.T) {
	log := stubGH(t, "")
	if err := AddLabels(t.TempDir(), 5, []string{"minor", "backend"}); err != nil {
		t.Fatal(err)
	}
	args, _ := os.ReadFile(log)
	if strings.TrimSpace(string(args)) != "pr edit 5 --add-label minor,backend" {
		t.Errorf("args = %q", args)
	}
	if n := strings.Count(string(args), "\n"); n != 1 {
		t.Errorf("%d gh calls, want 1", n)
	}
}

func TestAddLabelsEmptyMakesNoCall(t *testing.T) {
	log := stubGH(t, "")
	if err := AddLabels(t.TempDir(), 5, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(log); err == nil {
		t.Error("gh was called for an empty list")
	}
}

func TestAddLabelsReturnsGHError(t *testing.T) {
	stubGH(t, "echo no such label >&2; exit 1")
	if err := AddLabels(t.TempDir(), 5, []string{"x"}); err == nil || !strings.Contains(err.Error(), "no such label") {
		t.Errorf("err = %v", err)
	}
}

func TestMergeMethodsPreference(t *testing.T) {
	cases := []struct {
		json, want string
	}{
		{`{"squashMergeAllowed":true,"mergeCommitAllowed":true,"rebaseMergeAllowed":true}`, "squash"},
		{`{"squashMergeAllowed":false,"mergeCommitAllowed":true,"rebaseMergeAllowed":true}`, "merge"},
		{`{"squashMergeAllowed":false,"mergeCommitAllowed":false,"rebaseMergeAllowed":true}`, "rebase"},
	}
	for _, c := range cases {
		log := listJSON(t, c.json)
		got, err := MergeMethods(t.TempDir())
		if err != nil || got != c.want {
			t.Errorf("%s: got %q, %v; want %q", c.json, got, err, c.want)
		}
		args, _ := os.ReadFile(log)
		if !strings.Contains(string(args), "repo view") || !strings.Contains(string(args), "squashMergeAllowed") {
			t.Errorf("args = %q", args)
		}
	}
}

func TestMergeMethodsNoneAllowed(t *testing.T) {
	listJSON(t, `{"squashMergeAllowed":false,"mergeCommitAllowed":false,"rebaseMergeAllowed":false}`)
	if _, err := MergeMethods(t.TempDir()); err == nil {
		t.Error("want an error when no method is allowed")
	}
}

func TestMergeMethodsGHAndJSONErrors(t *testing.T) {
	stubGH(t, "echo boom >&2; exit 1")
	if _, err := MergeMethods(t.TempDir()); err == nil {
		t.Error("want gh error")
	}
	listJSON(t, "not json")
	if _, err := MergeMethods(t.TempDir()); err == nil {
		t.Error("want parse error")
	}
}

func TestReadyAndAddLabelsRejectNoNumber(t *testing.T) {
	log := stubGH(t, "")
	if err := Ready(t.TempDir(), 0); err == nil {
		t.Error("Ready: want an error for number 0")
	}
	if err := AddLabels(t.TempDir(), -1, []string{"x"}); err == nil {
		t.Error("AddLabels: want an error for a negative number")
	}
	if _, err := os.Stat(log); err == nil {
		t.Error("gh was invoked")
	}
}

func TestEditBodyReplacesTheDescription(t *testing.T) {
	log := stubGH(t, "")
	if err := EditBody(t.TempDir(), 9, "New description"); err != nil {
		t.Fatal(err)
	}
	args, _ := os.ReadFile(log)
	if strings.TrimSpace(string(args)) != "pr edit 9 --body New description" {
		t.Errorf("args = %q", args)
	}
}

func TestEditBodyNeedsANumberAndReturnsGHErrors(t *testing.T) {
	stubGH(t, "echo 'not found' >&2; exit 1")
	if err := EditBody(t.TempDir(), 0, "x"); !errors.Is(err, errNoPRNumber) {
		t.Errorf("no number: %v", err)
	}
	if err := EditBody(t.TempDir(), 9, "x"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("gh error: %v", err)
	}
}
