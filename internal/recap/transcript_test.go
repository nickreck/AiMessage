package recap

import (
	"strings"
	"testing"
)

func TestPRURLsFromTranscriptOnlyTakesGhPRCreateResults(t *testing.T) {
	lines := []string{
		// A PR link the user pasted: not the session's.
		`{"message":{"content":"look at https://github.com/o/r/pull/1"}}`,
		// gh pr create, result as a string.
		`{"message":{"content":[{"type":"tool_use","id":"a","name":"Bash","input":{"command":"gh pr create --draft --title x"}}]}}`,
		`{"message":{"content":[{"type":"tool_result","tool_use_id":"a","content":"https://github.com/o/r/pull/115\n"}]}}`,
		// gh pr create, result as text blocks, in another repo.
		`{"message":{"content":[{"type":"tool_use","id":"b","name":"Bash","input":{"command":"cd x && git push && gh pr create"}}]}}`,
		`{"message":{"content":[{"type":"tool_result","tool_use_id":"b","content":[{"type":"text","text":"remote: ...\nhttps://github.com/o/other/pull/7"}]}]}}`,
		// A bare gh pr view is the current branch's PR; with a number it is somebody else's.
		`{"message":{"content":[{"type":"tool_use","id":"e","name":"Bash","input":{"command":"gh pr view --json url --jq .url"}}]}}`,
		`{"message":{"content":[{"type":"tool_result","tool_use_id":"e","content":"https://github.com/o/r/pull/120"}]}}`,
		// gh pr view prints a URL too, but with a number it is not the session's.
		`{"message":{"content":[{"type":"tool_use","id":"c","name":"Bash","input":{"command":"gh pr view 99"}}]}}`,
		`{"message":{"content":[{"type":"tool_result","tool_use_id":"c","content":"https://github.com/o/r/pull/99"}]}}`,
		// The same PR printed twice counts once.
		`{"message":{"content":[{"type":"tool_use","id":"d","name":"Bash","input":{"command":"gh pr create"}}]}}`,
		`{"message":{"content":[{"type":"tool_result","tool_use_id":"d","content":"https://github.com/o/r/pull/115"}]}}`,
		`not json`,
	}
	got := prURLsFromTranscript(strings.NewReader(strings.Join(lines, "\n") + "\n"))
	want := []string{"https://github.com/o/r/pull/115", "https://github.com/o/other/pull/7", "https://github.com/o/r/pull/120"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("got %v, want %v", got, want)
	}
}
