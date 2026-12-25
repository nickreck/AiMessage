package chat

import (
	"encoding/json"
	"regexp"
	"strconv"
)

// Progress is how far an agent is through its own task list.
type Progress struct {
	Done  int `json:"done"`
	Total int `json:"total"`
	// Current is what the agent says it is doing now: the task in progress, in its own words.
	Current string `json:"current,omitempty"`
}

// Task statuses, as Claude and ACP both name them.
const (
	taskPending    = "pending"
	taskInProgress = "in_progress"
	taskCompleted  = "completed"
	taskDeleted    = "deleted"
)

type task struct {
	id, title, activeForm, status string
}

// taskList is an agent's own list of steps. Each wire turns its format into these calls.
type taskList struct {
	tasks []task
	// created counts the tasks created one by one, which is how Claude numbers them.
	created int
}

func (l *taskList) replace(tasks []task) { l.tasks = tasks }

// create adds a task, or replaces the one with the same id where it stands. An empty id takes
// the next number, as Claude would give it.
func (l *taskList) create(id, title, activeForm string) {
	l.created++
	if n, err := strconv.Atoi(id); err == nil && n > l.created {
		l.created = n
	}
	if id == "" {
		id = strconv.Itoa(l.created)
	}
	t := task{id: id, title: title, activeForm: activeForm, status: taskPending}
	if i := l.indexOf(id); i >= 0 {
		l.tasks[i] = t
		return
	}
	l.tasks = append(l.tasks, t)
}

// update changes the task with that id; empty fields are left as they are.
func (l *taskList) update(id, status, title, activeForm string) {
	i := l.indexOf(id)
	if i < 0 {
		return
	}
	if status == taskDeleted {
		l.tasks = append(l.tasks[:i], l.tasks[i+1:]...)
		return
	}
	t := &l.tasks[i]
	t.status = firstNonEmpty(status, t.status)
	t.title = firstNonEmpty(title, t.title)
	t.activeForm = firstNonEmpty(activeForm, t.activeForm)
}

func (l *taskList) indexOf(id string) int {
	for i, t := range l.tasks {
		if t.id == id {
			return i
		}
	}
	return -1
}

// progress is nil when there is no list.
func (l *taskList) progress() *Progress {
	if len(l.tasks) == 0 {
		return nil
	}
	p := &Progress{Total: len(l.tasks)}
	for _, t := range l.tasks {
		switch t.status {
		case taskCompleted:
			p.Done++
		case taskInProgress:
			if p.Current == "" {
				p.Current = firstNonEmpty(t.activeForm, t.title)
			}
		}
	}
	return p
}

func sameProgress(a, b *Progress) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// changeTasks applies change to the task list and says so when the progress it shows changed.
func (c *convo) changeTasks(change func(*taskList)) []Event {
	before := c.tasks.progress()
	change(&c.tasks)
	after := c.tasks.progress()
	if sameProgress(before, after) {
		return nil
	}
	return []Event{{Type: EventProgress, Progress: after}}
}

// ---------------------------------------------------------------- Claude

// claudeTaskTool applies one finished call of a Claude task tool, given its input and its result.
type claudeTaskTool func(l *taskList, input json.RawMessage, result string)

type pendingTaskCall struct {
	name  string
	input json.RawMessage
}

var claudeTaskTools = map[string]claudeTaskTool{
	"TodoWrite":  todoWrite,
	"TaskCreate": taskCreate,
	"TaskUpdate": taskUpdate,
}

// todoWrite is the older tool: every call is the whole list.
func todoWrite(l *taskList, input json.RawMessage, _ string) {
	var in struct {
		Todos []struct {
			Content    string `json:"content"`
			Status     string `json:"status"`
			ActiveForm string `json:"activeForm"`
		} `json:"todos"`
	}
	if json.Unmarshal(input, &in) != nil {
		return
	}
	tasks := make([]task, 0, len(in.Todos))
	for i, t := range in.Todos {
		tasks = append(tasks, task{id: strconv.Itoa(i + 1), title: t.Content, activeForm: t.ActiveForm, status: t.Status})
	}
	l.replace(tasks)
}

// createdID finds the new task's number in TaskCreate's result, "Task #3 created successfully: …".
var createdID = regexp.MustCompile(`#(\d+)`)

func taskCreate(l *taskList, input json.RawMessage, result string) {
	var in struct {
		Subject    string `json:"subject"`
		ActiveForm string `json:"activeForm"`
	}
	if json.Unmarshal(input, &in) != nil {
		return
	}
	id := ""
	if m := createdID.FindStringSubmatch(result); m != nil {
		id = m[1]
	}
	l.create(id, in.Subject, in.ActiveForm)
}

func taskUpdate(l *taskList, input json.RawMessage, _ string) {
	var in struct {
		TaskID     string `json:"taskId"`
		Status     string `json:"status"`
		Subject    string `json:"subject"`
		ActiveForm string `json:"activeForm"`
	}
	if json.Unmarshal(input, &in) != nil {
		return
	}
	l.update(in.TaskID, in.Status, in.Subject, in.ActiveForm)
}

// watchTaskTool keeps the full input of the agent's own task tool calls until their result
// arrives: a task is only created once Claude has numbered it, and a failed call changes nothing.
// Keyed by the call's id, so the streamed and the complete copy of one call count once.
func (c *convo) watchTaskTool(toolID, name string, input json.RawMessage, parent string) {
	if parent != "" || toolID == "" || claudeTaskTools[name] == nil || !json.Valid(input) {
		return
	}
	c.taskCalls[toolID] = pendingTaskCall{name: name, input: append(json.RawMessage(nil), input...)}
}

// taskToolResult applies a watched task tool call now that its result is in.
func (c *convo) taskToolResult(toolID, result string, isError bool) []Event {
	call, ok := c.taskCalls[toolID]
	if !ok {
		return nil
	}
	delete(c.taskCalls, toolID)
	if isError {
		return nil
	}
	return c.changeTasks(func(l *taskList) { claudeTaskTools[call.name](l, call.input, result) })
}

// replayTasks rebuilds the task list from a restored thread. An input clipped on saving is no
// longer valid JSON and is skipped.
func (c *convo) replayTasks(msgs []Message) {
	for _, m := range msgs {
		for _, p := range m.Parts {
			apply := claudeTaskTools[p.Tool]
			if p.Type != PartTool || apply == nil || !p.Done || p.IsError || !json.Valid([]byte(p.Input)) {
				continue
			}
			apply(&c.tasks, json.RawMessage(p.Input), p.Result)
		}
	}
}

// ---------------------------------------------------------------- ACP

// acpPlanEntry is one step of an ACP agent's plan; every plan update is the whole list.
type acpPlanEntry struct {
	Content string `json:"content"`
	Status  string `json:"status"`
}

func acpPlan(entries []acpPlanEntry) []task {
	tasks := make([]task, 0, len(entries))
	for i, e := range entries {
		tasks = append(tasks, task{id: strconv.Itoa(i + 1), title: e.Content, status: e.Status})
	}
	return tasks
}
