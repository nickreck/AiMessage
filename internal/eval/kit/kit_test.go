package kit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/evalkit"
	"github.com/nickreck/guild/internal/eval"
)

// goldenDir is evalkit's forecast bundle fixture, shared with the export's test.
var goldenDir = filepath.Join("..", "..", "..", "evalkit", "tests", "fixtures", "forecast_bundle")

func goldenBundle(t *testing.T) eval.Bundle {
	t.Helper()
	read := func(name string) []byte {
		data, err := os.ReadFile(filepath.Join(goldenDir, name))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	return eval.Bundle{Suite: read(eval.SuiteFile), Tasks: read(eval.TasksFile), Trials: read(eval.TrialsFile), References: read(eval.ReferencesFile)}
}

// isolate points GUILD_HOME at a temporary folder, so nothing is unpacked into the real one.
func isolate(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("GUILD_HOME", home)
	t.Setenv("HOME", home)
	return home
}

// script writes an executable shell script into dir and returns its path.
func script(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// needPython skips the test when the machine has no Python 3.9 or newer, which the built-in copy of
// evalkit needs; CI has one.
func needPython(t *testing.T) {
	t.Helper()
	if _, err := (Runner{}).Check(); err != nil {
		t.Skipf("no python3 3.9 or newer on this machine (%v)", err)
	}
}

func TestTheBuiltInEvalkitScoresTheGoldenBundle(t *testing.T) {
	needPython(t)
	isolate(t)
	res, err := Runner{}.Run(goldenBundle(t))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(goldenDir, "expected_report.json"))
	if err != nil {
		t.Fatal(err)
	}
	var want Report
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(res.Report, want) {
		got, _ := json.MarshalIndent(res.Report, "", " ")
		exp, _ := json.MarshalIndent(want, "", " ")
		t.Fatalf("report differs from the golden one:\n got %s\nwant %s", got, exp)
	}
	// Trial 12 predicted 25200 s at P50 and the request took 57600 s: 32400 s too low.
	if got := res.Scores["12"]["error"]; got != -32400 {
		t.Errorf("score error of trial 12 = %v, want -32400", got)
	}
	if got := res.Scores["12"]["abs_error"]; got != 32400 {
		t.Errorf("score abs_error of trial 12 = %v, want 32400", got)
	}
}

func TestTheBuiltInCopyIsUnpackedOnceForEachVersion(t *testing.T) {
	home := isolate(t)
	dir, err := unpack()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, "eval", "evalkit", evalkit.Version); dir != want {
		t.Fatalf("unpacked into %s, want %s", dir, want)
	}
	for _, name := range []string{"__main__.py", "cli.py", filepath.Join("schemas", "task.json")} {
		if _, err := os.Stat(filepath.Join(dir, "evalkit", name)); err != nil {
			t.Errorf("the unpacked copy lacks %s: %v", name, err)
		}
	}
	marker := filepath.Join(dir, "marker")
	if err := os.WriteFile(marker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	again, err := unpack()
	if err != nil || again != dir {
		t.Fatalf("second unpack = %q, %v; want %q", again, err, dir)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Error("the second unpack rewrote a folder that was already complete")
	}
	left, err := filepath.Glob(filepath.Join(filepath.Dir(dir), ".unpack-*"))
	if err != nil || len(left) != 0 {
		t.Errorf("unpacking left temporary folders behind: %v %v", left, err)
	}
}

func TestUnpackingFailsPlainlyWhenTheFolderCannotBeMade(t *testing.T) {
	home := isolate(t)
	if err := os.WriteFile(filepath.Join(home, "eval"), []byte("a file, not a folder"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := unpack(); err == nil {
		t.Fatal("unpack succeeded where the eval folder is a file")
	}
	_, err := Runner{}.Run(goldenBundle(t))
	if err == nil || !IsUnavailable(err) {
		t.Fatalf("Run = %v, want an unavailable error", err)
	}
}

// fakeEngine is an evalkit command that makes the report and scores it is told to and logs how it
// was called: its arguments and the files it found next to the suite.
func fakeEngine(t *testing.T, report, scores string) (command, log string) {
	t.Helper()
	dir := t.TempDir()
	log = filepath.Join(dir, "log")
	command = script(t, dir, "evalkit", `
echo "$@" > "`+log+`"
ls "$(dirname "$2")" >> "`+log+`"
mkdir -p "$4"
cat > "$4/report.json" <<'JSON'
`+report+`
JSON
cat > "$4/scores.jsonl" <<'JSON'
`+scores+`
JSON
`)
	return command, log
}

const minimalReport = `{"schema_version":1,"suite":"s","run_id":"r","variants":[],"comparisons":[],"notes":["a note"]}`

func TestAnOwnersCommandRunsInPlaceOfTheBuiltInCopy(t *testing.T) {
	home := isolate(t)
	command, log := fakeEngine(t, minimalReport, `{"trial_id":"7","name":"error","value":-3.5}
{"trial_id":"7","name":"label_only","value":null}

{"trial_id":"8","name":"abs_error","value":2}`)
	res, err := Runner{Command: []string{command}}.Run(goldenBundle(t))
	if err != nil {
		t.Fatal(err)
	}
	if res.Report.RunID != "r" || res.Report.Notes[0] != "a note" {
		t.Errorf("report = %+v", res.Report)
	}
	wantScores := Scores{"7": {"error": -3.5}, "8": {"abs_error": 2}}
	if !reflect.DeepEqual(res.Scores, wantScores) {
		t.Errorf("scores = %v, want %v (a null value and a blank line are skipped)", res.Scores, wantScores)
	}
	got, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Fields(string(got))
	if lines[0] != "eval" || !strings.HasSuffix(lines[1], "/suite.json") || lines[2] != "--out" {
		t.Errorf("the command was called with %q, want: eval SUITE --out DIR", lines[:4])
	}
	for _, name := range []string{"suite.json", "tasks.jsonl", "trials.jsonl", "references.jsonl"} {
		if !strings.Contains(string(got), name) {
			t.Errorf("the bundle's %s was not next to the suite; the command saw:\n%s", name, got)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "eval", "evalkit")); err == nil {
		t.Error("the built-in copy was unpacked although the owner's command was used")
	}
}

func TestARunRemovesItsTemporaryFolder(t *testing.T) {
	isolate(t)
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	command, _ := fakeEngine(t, minimalReport, "")
	if _, err := (Runner{Command: []string{command}}).Run(goldenBundle(t)); err != nil {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(tmp); len(left) != 0 {
		t.Errorf("the run left %d entries in the temporary folder", len(left))
	}
}

func TestFailuresAreUnavailableWithAPlainSentence(t *testing.T) {
	dir := t.TempDir()
	failing := script(t, dir, "fails", "echo 'starting' >&2\necho 'trials.jsonl:3: attempt: expected integer' >&2\nexit 2\n")
	silent := script(t, dir, "silent", "exit 1\n")
	garbage, _ := fakeEngine(t, "not json at all", "")
	otherFormat, _ := fakeEngine(t, `{"schema_version":2,"suite":"s"}`, "")
	noVersion, _ := fakeEngine(t, `{}`, "")
	badScores, _ := fakeEngine(t, minimalReport, "not json either")
	noScores := script(t, dir, "noscores", `mkdir -p "$4"; echo '`+minimalReport+`' > "$4/report.json"`+"\n")
	noReport := script(t, dir, "noreport", `mkdir -p "$4"`+"\n")
	hangs := script(t, dir, "hangs", "exec sleep 30\n")
	for _, tc := range []struct {
		name   string
		runner Runner
		want   string
	}{
		{"a non-zero exit names the last line it printed", Runner{Command: []string{failing}}, "trials.jsonl:3: attempt: expected integer"},
		{"a non-zero exit with nothing printed names the exit", Runner{Command: []string{silent}}, "exit status 1"},
		{"a program that does not exist", Runner{Command: []string{filepath.Join(dir, "missing")}}, "could not be made"},
		{"a report that is not JSON", Runner{Command: []string{garbage}}, "could not be read"},
		{"a report in another format", Runner{Command: []string{otherFormat}}, "report format 2"},
		{"a report with no format", Runner{Command: []string{noVersion}}, "report format 0"},
		{"scores that are not JSON", Runner{Command: []string{badScores}}, "scores.jsonl line 1"},
		{"no scores file", Runner{Command: []string{noScores}}, "could not be read"},
		{"no report file", Runner{Command: []string{noReport}}, "could not be read"},
		{"a run that takes too long", Runner{Command: []string{hangs}, Timeout: 300 * time.Millisecond}, "longer than 300ms"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolate(t)
			start := time.Now()
			_, err := tc.runner.Run(goldenBundle(t))
			if err == nil {
				t.Fatal("Run succeeded")
			}
			if !IsUnavailable(err) {
				t.Errorf("%v is not an unavailable error", err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %q, want it to say %q", err, tc.want)
			}
			if took := time.Since(start); took > 10*time.Second {
				t.Errorf("took %s: a stopped run must not hang", took)
			}
		})
	}
}

func TestWithoutUsablePythonTheBuiltInCopyIsUnavailable(t *testing.T) {
	old := t.TempDir()
	script(t, old, "python3", "echo 3.8.10\nexit 1\n")
	for name, path := range map[string]string{"no python3": t.TempDir(), "python3 older than 3.9": old} {
		t.Run(name, func(t *testing.T) {
			isolate(t)
			t.Setenv("PATH", path)
			_, err := Runner{}.Run(goldenBundle(t))
			if err == nil || !IsUnavailable(err) || !strings.Contains(err.Error(), "Python 3.9 or newer") {
				t.Fatalf("Run = %v, want the plain Python 3.9 sentence", err)
			}
			if _, checkErr := (Runner{}).Check(); checkErr == nil || checkErr.Error() != err.Error() {
				t.Errorf("Check = %v, want the same sentence as Run (%v)", checkErr, err)
			}
		})
	}
}

func TestCheckSaysWhatWouldRun(t *testing.T) {
	needPython(t)
	detail, err := Runner{}.Check()
	if err != nil || !strings.Contains(detail, "python3") {
		t.Errorf("Check = %q, %v", detail, err)
	}
	command, _ := fakeEngine(t, minimalReport, "")
	detail, err = Runner{Command: []string{command}}.Check()
	if err != nil || !strings.Contains(detail, command) || !strings.Contains(detail, "evalkit_command") {
		t.Errorf("Check of an owner's command = %q, %v", detail, err)
	}
	if _, err := (Runner{Command: []string{"no-such-evalkit-program"}}).Check(); err == nil || !IsUnavailable(err) {
		t.Errorf("Check of a missing command = %v, want an unavailable error", err)
	}
}
