package chat

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// toolCall is a complete assistant line holding one tool call.
func toolCall(msgID, toolID, name, input string) string {
	return fmt.Sprintf(`{"type":"assistant","message":{"id":%q,"role":"assistant","content":[{"type":"tool_use","id":%q,"name":%q,"input":%s}]}}`,
		msgID, toolID, name, input)
}

// toolResult is the user line answering a tool call.
func toolResult(toolID, text string, isError bool) string {
	return fmt.Sprintf(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":%q,"content":%q,"is_error":%t}]}}`,
		toolID, text, isError)
}

func taskCreateInput(subject, activeForm string) string {
	return fmt.Sprintf(`{"subject":%q,"description":"d","activeForm":%q}`, subject, activeForm)
}

func taskUpdateInput(id, status string) string {
	return fmt.Sprintf(`{"taskId":%q,"status":%q}`, id, status)
}

// threeTasks creates three tasks, numbered by Claude in their results, and starts the second.
var threeTasks = []string{
	toolCall("m1", "c1", "TaskCreate", taskCreateInput("Read the code", "Reading the code")),
	toolResult("c1", "Task #1 created successfully: Read the code", false),
	toolCall("m2", "c2", "TaskCreate", taskCreateInput("Write tests", "Writing tests")),
	toolResult("c2", "Task #2 created successfully: Write tests", false),
	toolCall("m3", "c3", "TaskCreate", taskCreateInput("Ship it", "Shipping it")),
	toolResult("c3", "Task #3 created successfully: Ship it", false),
	toolCall("m4", "u1", "TaskUpdate", taskUpdateInput("2", "in_progress")),
	toolResult("u1", "Updated task #2 status", false),
	toolCall("m5", "u2", "TaskUpdate", taskUpdateInput("1", "completed")),
	toolResult("u2", "Updated task #1 status", false),
}

func progressEvents(evs []Event) []Event {
	var out []Event
	for _, e := range evs {
		if e.Type == EventProgress {
			out = append(out, e)
		}
	}
	return out
}

func wantProgress(t *testing.T, got *Progress, want Progress) {
	t.Helper()
	if got == nil || *got != want {
		t.Fatalf("progress = %+v, want %+v", got, want)
	}
}

func TestTaskCreateAndUpdateGiveProgress(t *testing.T) {
	c := newConvo()
	evs := progressEvents(feed(c, threeTasks...))
	wantProgress(t, c.tasks.progress(), Progress{Done: 1, Total: 3, Current: "Writing tests"})
	if len(evs) != 5 {
		t.Fatalf("want one progress event per change (5), got %d: %+v", len(evs), evs)
	}
	wantProgress(t, evs[len(evs)-1].Progress, Progress{Done: 1, Total: 3, Current: "Writing tests"})
}

func TestTaskShowsOnlyOnceClaudeHasAnsweredTheCall(t *testing.T) {
	c := newConvo()
	if evs := progressEvents(feed(c, toolCall("m1", "c1", "TaskCreate", taskCreateInput("Read", "Reading")))); len(evs) != 0 {
		t.Fatalf("a call without its result changed progress: %+v", evs)
	}
	if c.tasks.progress() != nil {
		t.Fatalf("progress = %+v before the result", c.tasks.progress())
	}
}

func TestTaskUpdateDeletedLowersTotal(t *testing.T) {
	c := newConvo()
	feed(c, threeTasks...)
	feed(c, toolCall("m6", "u3", "TaskUpdate", taskUpdateInput("3", "deleted")), toolResult("u3", "Updated task #3 deleted", false))
	wantProgress(t, c.tasks.progress(), Progress{Done: 1, Total: 2, Current: "Writing tests"})
}

func TestTaskUpdateOfAnUnknownTaskChangesNothing(t *testing.T) {
	c := newConvo()
	feed(c, threeTasks...)
	evs := progressEvents(feed(c, toolCall("m6", "u3", "TaskUpdate", taskUpdateInput("9", "completed")), toolResult("u3", "Task not found", false)))
	if len(evs) != 0 {
		t.Fatalf("an unknown task changed progress: %+v", evs)
	}
	wantProgress(t, c.tasks.progress(), Progress{Done: 1, Total: 3, Current: "Writing tests"})
}

func TestTaskCreateWithoutANumberTakesTheNextOne(t *testing.T) {
	c := newConvo()
	feed(c,
		toolCall("m1", "c1", "TaskCreate", taskCreateInput("Read", "Reading")),
		toolResult("c1", "created", false),
		toolCall("m2", "c2", "TaskCreate", taskCreateInput("Write", "Writing")),
		toolResult("c2", "created", false),
		toolCall("m3", "u1", "TaskUpdate", taskUpdateInput("2", "in_progress")),
		toolResult("u1", "ok", false),
	)
	wantProgress(t, c.tasks.progress(), Progress{Total: 2, Current: "Writing"})
}

func TestTaskCreatedTwiceUnderOneIDIsReplacedInPlace(t *testing.T) {
	c := newConvo()
	feed(c,
		toolCall("m1", "c1", "TaskCreate", taskCreateInput("Read", "Reading")),
		toolResult("c1", "Task #1 created successfully: Read", false),
		toolCall("m2", "c2", "TaskCreate", taskCreateInput("Write", "Writing")),
		toolResult("c2", "Task #2 created successfully: Write", false),
		toolCall("m3", "c3", "TaskCreate", taskCreateInput("Write again", "Writing again")),
		toolResult("c3", "Task #2 created successfully: Write again", false),
		toolCall("m4", "u1", "TaskUpdate", taskUpdateInput("2", "completed")),
		toolResult("u1", "ok", false),
	)
	wantProgress(t, c.tasks.progress(), Progress{Done: 1, Total: 2})
	if got := c.tasks.tasks[1]; got.id != "2" || got.title != "Write again" {
		t.Fatalf("second task = %+v, want the replacement in place", got)
	}
}

func TestTaskWithoutActiveFormShowsItsSubject(t *testing.T) {
	c := newConvo()
	feed(c,
		toolCall("m1", "c1", "TaskCreate", `{"subject":"Write tests","description":"d"}`),
		toolResult("c1", "Task #1 created successfully: Write tests", false),
		toolCall("m2", "u1", "TaskUpdate", taskUpdateInput("1", "in_progress")),
		toolResult("u1", "ok", false),
	)
	wantProgress(t, c.tasks.progress(), Progress{Total: 1, Current: "Write tests"})
}

func TestFailedTaskCallChangesNothing(t *testing.T) {
	c := newConvo()
	evs := progressEvents(feed(c,
		toolCall("m1", "c1", "TaskCreate", taskCreateInput("Read", "Reading")),
		toolResult("c1", "Error: the task list is closed", true),
	))
	if len(evs) != 0 || c.tasks.progress() != nil {
		t.Fatalf("a failed call changed progress: %+v, %+v", evs, c.tasks.progress())
	}
}

// Claude streams a tool call and then sends it again as a complete assistant line.
func TestStreamedAndCompleteCopiesOfACallCountOnce(t *testing.T) {
	c := newConvo()
	input := taskCreateInput("Read", "Reading")
	feed(c,
		`{"type":"stream_event","event":{"type":"message_start","message":{"id":"m1","role":"assistant","content":[]}}}`,
		`{"type":"stream_event","event":{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"c1","name":"TaskCreate","input":{}}}}`,
		fmt.Sprintf(`{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":%q}}}`, input),
		`{"type":"stream_event","event":{"type":"content_block_stop","index":0}}`,
		toolCall("m1", "c1", "TaskCreate", input),
		toolResult("c1", "Task #1 created successfully: Read", false),
	)
	wantProgress(t, c.tasks.progress(), Progress{Total: 1})
}

func TestStreamedCallAloneIsApplied(t *testing.T) {
	c := newConvo()
	input := taskCreateInput("Read", "Reading")
	feed(c,
		`{"type":"stream_event","event":{"type":"message_start","message":{"id":"m1","role":"assistant","content":[]}}}`,
		`{"type":"stream_event","event":{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"c1","name":"TaskCreate","input":{}}}}`,
		fmt.Sprintf(`{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":%q}}}`, input),
		`{"type":"stream_event","event":{"type":"content_block_stop","index":0}}`,
		toolResult("c1", "Task #1 created successfully: Read", false),
	)
	wantProgress(t, c.tasks.progress(), Progress{Total: 1})
}

func TestSubagentTaskCallsAreNotTheAgentsOwn(t *testing.T) {
	c := newConvo()
	line := strings.TrimSuffix(toolCall("m1", "c1", "TaskCreate", taskCreateInput("Read", "Reading")), "}") + `,"parent_tool_use_id":"agent-1"}`
	feed(c, line, toolResult("c1", "Task #1 created successfully: Read", false))
	if p := c.tasks.progress(); p != nil {
		t.Fatalf("a subagent's task counted: %+v", p)
	}
}

func todoWriteInput(todos ...[3]string) string {
	items := make([]map[string]string, len(todos))
	for i, td := range todos {
		items[i] = map[string]string{"content": td[0], "status": td[1], "activeForm": td[2]}
	}
	raw, _ := json.Marshal(map[string]any{"todos": items})
	return string(raw)
}

func TestTodoWriteReplacesTheList(t *testing.T) {
	c := newConvo()
	feed(c, threeTasks...)
	feed(c,
		toolCall("m6", "t1", "TodoWrite", todoWriteInput(
			[3]string{"Plan", "completed", "Planning"},
			[3]string{"Build", "in_progress", "Building"},
		)),
		toolResult("t1", "Todos have been modified successfully", false),
	)
	wantProgress(t, c.tasks.progress(), Progress{Done: 1, Total: 2, Current: "Building"})
}

func TestTodoWriteWithAnEmptyListClearsProgress(t *testing.T) {
	c := newConvo()
	feed(c, toolCall("m1", "t1", "TodoWrite", todoWriteInput([3]string{"Plan", "pending", "Planning"})), toolResult("t1", "ok", false))
	evs := progressEvents(feed(c, toolCall("m2", "t2", "TodoWrite", `{"todos":[]}`), toolResult("t2", "ok", false)))
	if len(evs) != 1 || evs[0].Progress != nil || c.tasks.progress() != nil {
		t.Fatalf("want one event saying there is no list, got %+v", evs)
	}
}

func TestIdenticalRepeatSendsNoEvent(t *testing.T) {
	c := newConvo()
	input := todoWriteInput([3]string{"Plan", "in_progress", "Planning"}, [3]string{"Build", "pending", "Building"})
	evs := progressEvents(feed(c,
		toolCall("m1", "t1", "TodoWrite", input), toolResult("t1", "ok", false),
		toolCall("m2", "t2", "TodoWrite", input), toolResult("t2", "ok", false),
	))
	if len(evs) != 1 {
		t.Fatalf("want exactly one progress event, got %d: %+v", len(evs), evs)
	}
}

// The thread keeps only the first 2 KB of a tool's input; the live list reads all of it.
func TestLongTaskInputIsReadInFull(t *testing.T) {
	c := newConvo()
	var todos [][3]string
	for i := 0; i < 40; i++ {
		todos = append(todos, [3]string{fmt.Sprintf("Step %d %s", i, strings.Repeat("x", 60)), "pending", "Doing it"})
	}
	input := todoWriteInput(todos...)
	if len(input) <= maxInputBytes {
		t.Fatalf("input is only %d bytes", len(input))
	}
	feed(c, toolCall("m1", "t1", "TodoWrite", input), toolResult("t1", "ok", false))
	wantProgress(t, c.tasks.progress(), Progress{Total: 40})
}

func TestACPPlanReplacesTheList(t *testing.T) {
	w := newACPWire(t.TempDir(), "", nil)
	w.ready, w.sessionID = true, "s1"
	c := newConvo()
	plan := func(entries string) []Event {
		evs, _ := w.apply(c, []byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"plan","entries":`+entries+`}}}`))
		return progressEvents(evs)
	}
	plan(`[{"content":"Read","priority":"high","status":"pending"}]`)
	evs := plan(`[{"content":"Read","priority":"high","status":"completed"},{"content":"Write","priority":"medium","status":"in_progress"},{"content":"Ship","priority":"low","status":"pending"}]`)
	if len(evs) != 1 {
		t.Fatalf("want one progress event, got %+v", evs)
	}
	wantProgress(t, evs[0].Progress, Progress{Done: 1, Total: 3, Current: "Write"})
	wantProgress(t, c.tasks.progress(), Progress{Done: 1, Total: 3, Current: "Write"})
}

func TestLoadRestoresTheTaskListWithoutEvents(t *testing.T) {
	live := newConvo()
	feed(live, threeTasks...)
	saved := live.snapshot().Messages

	c := newConvo()
	c.load(saved, Totals{})
	wantProgress(t, c.tasks.progress(), *live.tasks.progress())

	// A task created after the restart takes the number after the restored ones.
	feed(c,
		toolCall("m9", "c4", "TaskCreate", taskCreateInput("Tidy", "Tidying")), toolResult("c4", "created", false),
		toolCall("m10", "u9", "TaskUpdate", taskUpdateInput("4", "completed")), toolResult("u9", "ok", false),
	)
	wantProgress(t, c.tasks.progress(), Progress{Done: 2, Total: 4, Current: "Writing tests"})
}

func TestLoadSkipsClippedAndUnfinishedCalls(t *testing.T) {
	long := todoWriteInput([3]string{strings.Repeat("y", 3000), "pending", "Doing"})
	msgs := []Message{{ID: "m1", Role: RoleAssistant, Parts: []Part{
		{Type: PartTool, ToolID: "t1", Tool: "TodoWrite", Input: clip(long, maxInputBytes), Done: true},
		{Type: PartTool, ToolID: "c1", Tool: "TaskCreate", Input: taskCreateInput("Read", "Reading"), Result: "Task #1 created successfully", Done: true},
		{Type: PartTool, ToolID: "c2", Tool: "TaskCreate", Input: taskCreateInput("Failed", "Failing"), Result: "error", Done: true, IsError: true},
		{Type: PartTool, ToolID: "c3", Tool: "TaskCreate", Input: taskCreateInput("Cut off", "Cutting"), Done: false},
	}}}
	c := newConvo()
	c.load(msgs, Totals{})
	wantProgress(t, c.tasks.progress(), Progress{Total: 1})
}

func TestChatProgressComesFromSavedHistory(t *testing.T) {
	live := newConvo()
	feed(live, threeTasks...)
	path := filepath.Join(t.TempDir(), "chat.json")
	SaveHistory(path, live.snapshot().Messages, Totals{})

	ch, err := Start(fakeAgent(t, "cat >/dev/null"), t.TempDir(), os.Environ(), Options{HistoryPath: path})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ch.Kill(); <-ch.Done() })
	wantProgress(t, ch.Progress(), *live.tasks.progress())
}

func TestChatWithoutATaskListHasNoProgress(t *testing.T) {
	ch, err := Start(fakeAgent(t, "cat >/dev/null"), t.TempDir(), os.Environ(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ch.Kill(); <-ch.Done() })
	if p := ch.Progress(); p != nil {
		t.Fatalf("progress = %+v", p)
	}
}
