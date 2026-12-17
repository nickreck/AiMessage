package chat

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// askAgent asks `n` questions one after another and reports, in one word, how each was answered:
// "a" for an answer, "d" for a denial. It stops asking at the first denial.
func askAgent(t *testing.T) []string {
	return fakeAgent(t, `
read -r first
out=""
for i in 1 2 3; do
  echo '{"type":"control_request","request_id":"q'$i'","request":{"subtype":"can_use_tool","tool_name":"AskUserQuestion","input":{"questions":[{"question":"Q'$i'?","options":[{"label":"Red"},{"label":"Blue"}]}]}}}'
  read -r answer
  case "$answer" in
    *'"behavior":"allow"'*) out="${out}a";;
    *'Decide yourself'*) out="${out}d";;
    *) out="${out}?";;
  esac
done
echo '{"type":"assistant","message":{"id":"m1","content":[{"type":"text","text":"'"$out"'"}]}}'
echo '{"type":"result","is_error":false}'
`)
}

func TestQuestionCapDeniesTheThirdQuestionWithoutBotheringTheUser(t *testing.T) {
	ch := start(t, askAgent(t), Options{QuestionCap: 2, QuestionDenied: "Decide yourself and state the assumption."})
	if err := ch.Send("go"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"q1", "q2"} {
		waitFor(t, "question "+id, func() bool {
			p := ch.Snapshot().Permissions
			return len(p) == 1 && p[0].ID == id
		})
		q := ch.Snapshot().Permissions[0].Questions[0].Question
		if err := ch.Answer(id, map[string]string{q: "Blue"}); err != nil {
			t.Fatal(err)
		}
	}
	// the third never reaches the user: the agent is told no, and the turn ends
	waitFor(t, "the agent saw two answers and a denial", func() bool { return lastText(ch) == "aad" })
	if len(ch.Snapshot().Permissions) != 0 || ch.Waiting() {
		t.Errorf("a denied question must not be pending: %+v", ch.Snapshot().Permissions)
	}
}

func TestWithoutACapEveryQuestionReachesTheUser(t *testing.T) {
	ch := start(t, askAgent(t), Options{})
	_ = ch.Send("go")
	for _, id := range []string{"q1", "q2", "q3"} {
		waitFor(t, "question "+id, func() bool {
			p := ch.Snapshot().Permissions
			return len(p) == 1 && p[0].ID == id
		})
		q := ch.Snapshot().Permissions[0].Questions[0].Question
		if err := ch.Answer(id, map[string]string{q: "Red"}); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, "all answered", func() bool { return lastText(ch) == "aaa" })
}

func TestQuestionsAlreadyAskedBeforeARestartCount(t *testing.T) {
	// the saved thread holds two earlier AskUserQuestion calls, so the next one is the third
	hist := filepath.Join(t.TempDir(), "chat.json")
	ask := Part{Type: PartTool, ToolID: "t", Tool: askTool, Done: true}
	SaveHistory(hist, []Message{
		{ID: "a", Role: RoleAssistant, Parts: []Part{ask}},
		{ID: "b", Role: RoleAssistant, Parts: []Part{{Type: PartText, Text: "ok"}, ask}},
	}, Totals{})
	if _, err := os.Stat(hist); err != nil {
		t.Fatal(err)
	}
	if n := countAsked([]Message{{Parts: []Part{ask, ask}}, {Parts: []Part{ask}}}); n != 3 {
		t.Fatalf("countAsked %d", n)
	}
	agent := fakeAgent(t, `
read -r first
echo '{"type":"control_request","request_id":"q9","request":{"subtype":"can_use_tool","tool_name":"AskUserQuestion","input":{"questions":[{"question":"More?","options":[{"label":"Yes"}]}]}}}'
read -r answer
case "$answer" in *'"behavior":"deny"'*) w=denied;; *) w=allowed;; esac
echo '{"type":"assistant","message":{"id":"m1","content":[{"type":"text","text":"'$w'"}]}}'
echo '{"type":"result","is_error":false}'
`)
	ch := start(t, agent, Options{HistoryPath: hist, QuestionCap: 2})
	if err := ch.Send("go"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "denied", func() bool { return strings.HasSuffix(lastText(ch), "denied") })
	if ch.Waiting() {
		t.Error("the owner must not be asked")
	}
}
