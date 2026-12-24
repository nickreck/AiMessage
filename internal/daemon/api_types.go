package daemon

import (
	"github.com/nickreck/guild/internal/agents"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/github"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/ship"
	"github.com/nickreck/guild/internal/store"
)

// Wire types shared by handlers and the generated OpenAPI document, so the
// published schema is the one the handler decodes or encodes.

// ErrorBody is every non-2xx JSON body.
type ErrorBody struct {
	Error         string `json:"error"`
	BudgetWarning string `json:"budget_warning,omitempty"` // 409 on session create when over budget
}

// QuitRequest is the body of POST /v1/quit. When is "now" (default), "idle"
// (quit once no session is working or waiting for approval) or "cancel"
// (drop a scheduled idle quit).
type QuitRequest struct {
	When string `json:"when,omitempty"`
}

// QuitReply is POST /v1/quit. Pending is true when an idle quit was scheduled
// because Busy sessions are still running.
type QuitReply struct {
	OK      bool `json:"ok"`
	Pending bool `json:"pending"`
	Busy    int  `json:"busy"`
}

// HealthReply is GET /v1/health.
type HealthReply struct {
	OK          bool   `json:"ok"`
	Version     string `json:"version"`
	APIVersion  int    `json:"api_version"`
	QuitPending bool   `json:"quit_pending"`
}

// SettingRequest sets one setting by key (dotted for map entries). Values are
// strings; lists and maps are JSON text.
type SettingRequest struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// SessionList is GET /v1/sessions.
type SessionList struct {
	Sessions []sessions.Row `json:"sessions"`
}

// ModelList is GET /v1/models.
type ModelList struct {
	Models []agents.Model `json:"models"`
}

// RepoList is GET /v1/repos.
type RepoList struct {
	Repos  []config.Repo `json:"repos"`
	Active string        `json:"active"`
}

// RepoPRList is GET /v1/repos/{name}/prs: the repo's open pull requests, newest
// first. Error is set, with prs empty, when GitHub could not be asked.
type RepoPRList struct {
	PRs   []github.OpenPR `json:"prs"`
	Error string          `json:"error,omitempty"`
}

// MemorySearchRequest is POST /v1/memory/search.
type MemorySearchRequest struct {
	Query string `json:"query"`
}

// DefaultModelRequest is POST /v1/models/default.
type DefaultModelRequest struct {
	Model string `json:"model"`
}

// ChangeModelRequest is POST /v1/sessions/{id}/model.
type ChangeModelRequest struct {
	Model   string `json:"model"`
	Tool    string `json:"tool,omitempty"`
	Confirm bool   `json:"confirm,omitempty"`
	Summary string `json:"summary,omitempty"`
}

// ActiveRepoRequest is POST /v1/repos/active; an empty name clears it.
type ActiveRepoRequest struct {
	Name string `json:"name"`
}

// ResizeRequest is POST /v1/sessions/{id}/resize.
type ResizeRequest struct {
	Cols int `json:"cols"`
	Rows int `json:"rows"`
}

// ToolSetRequest is POST /v1/tools/{tool}/set. Field is path, args or fallback.
type ToolSetRequest struct {
	Field string `json:"field"`
	Value string `json:"value"`
}

// TodoChange is POST /v1/todos/{id}; only the fields present change.
type TodoChange struct {
	Title     *string `json:"title,omitempty"`
	Notes     *string `json:"notes,omitempty"`
	Repo      *string `json:"repo,omitempty"`
	Prompt    *string `json:"prompt,omitempty"`
	Priority  *int    `json:"priority,omitempty"`
	SessionID *string `json:"session_id,omitempty"`
	// WorkID links the work item planned from the to-do; "" unlinks it.
	WorkID *string `json:"work_id,omitempty"`
	// Tags replaces the to-do's tags.
	Tags *[]string `json:"tags,omitempty"`
	Done *bool     `json:"done,omitempty"`
}

// TagList is GET /v1/todos/tags: every tag in use, most used first.
type TagList struct {
	Tags []store.TagCount `json:"tags"`
}

// TodoLink is what a todo's linked session has produced so far.
type TodoLink struct {
	SessionID     string `json:"session_id"`
	Name          string `json:"name"`
	Status        string `json:"status"`
	Branch        string `json:"branch,omitempty"`
	PRNumber      int    `json:"pr_number,omitempty"`
	PRURL         string `json:"pr_url,omitempty"`
	PRState       string `json:"pr_state,omitempty"`
	Commit        string `json:"commit,omitempty"`
	CommitSubject string `json:"commit_subject,omitempty"`
}

// TodoWorkLink is the work item a to-do was planned as.
type TodoWorkLink struct {
	WorkID string `json:"work_id"`
	Title  string `json:"title"`
	Phase  string `json:"phase"`
	Closed bool   `json:"closed,omitempty"`
}

// TodoView is a todo with its linked session and work item, as GET /v1/todos returns it.
type TodoView struct {
	store.Todo
	Link     *TodoLink     `json:"link,omitempty"`
	WorkLink *TodoWorkLink `json:"work_link,omitempty"`
}

// TodoRunRequest is POST /v1/todos/{id}/run: start a session on the todo.
type TodoRunRequest struct {
	Model         string `json:"model,omitempty"`
	Tool          string `json:"tool,omitempty"`
	Effort        string `json:"effort,omitempty"`
	ConfirmBudget bool   `json:"confirm_budget,omitempty"`
}

// PinRequest is POST /v1/sessions/{id}/pin.
type PinRequest struct {
	Pinned bool `json:"pinned"`
}

// RepoAddRequest is POST /v1/repos: a local path, or a URL to clone.
type RepoAddRequest struct {
	Name string `json:"name,omitempty"`
	Path string `json:"path,omitempty"`
	URL  string `json:"url,omitempty"`
	// Title is an optional display name (1 to 60 characters); empty shows the name.
	Title string `json:"title,omitempty"`
}

// RepoPatchRequest is PATCH /v1/repos/{name}: sets the display name, or clears it when empty.
type RepoPatchRequest struct {
	Title string `json:"title"`
}

// RepoDeployRequest is PATCH /v1/repos/{name}/deploy: the GitHub Actions workflow that deploys the
// repo (its file name, like cloud-deploy.yml, or its name; at most 200 characters), or empty to clear it.
type RepoDeployRequest struct {
	Workflow string `json:"workflow"`
}

// RepoAddReply is the repo that was added (or already existed).
type RepoAddReply struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	Title string `json:"title,omitempty"`
}

// ChromeRequest is POST /v1/sessions/{id}/chrome: whether Claude may use the browser.
type ChromeRequest struct {
	On bool `json:"on"`
}

// ModeRequest is POST /v1/sessions/{id}/mode: how the session is shown, "chat" or "terminal".
type ModeRequest struct {
	Mode string `json:"mode"`
}

// ChatSendRequest is POST /v1/sessions/{id}/chat/send.
type ChatSendRequest struct {
	Text string `json:"text"`
	// Attachments are images and files that go with the message.
	Attachments []ChatAttachment `json:"attachments,omitempty"`
}

// ChatAttachment is one file on a message: its name, its type and its bytes, base64 encoded.
type ChatAttachment struct {
	Name string `json:"name"`
	// MediaType is the MIME type, such as image/png.
	MediaType string `json:"media_type,omitempty"`
	Data      string `json:"data"`
}

// ChatPermissionModeRequest is POST /v1/sessions/{id}/chat/permission-mode: how Claude decides
// whether to ask before a tool runs (default, acceptEdits, plan or auto).
type ChatPermissionModeRequest struct {
	Mode string `json:"mode"`
}

// ChatPermissionRequest is POST /v1/sessions/{id}/chat/permission: allow or deny
// the tool call a permission request in the conversation is asking about, or
// answer the questions an agent put to the user.
type ChatPermissionRequest struct {
	ID     string `json:"id"`
	Allow  bool   `json:"allow"`
	Reason string `json:"reason,omitempty"`
	// Answers replies to a question the agent asked (the request's questions), keyed by the
	// question's text; allow is ignored when it is set.
	Answers map[string]string `json:"answers,omitempty"`
}

// ShipRequest is POST /v1/sessions/{id}/ship: what to ship, and from which of the session's
// projects.
type ShipRequest struct {
	ship.Request
	// Repo names the project to ship from; empty for the session's primary project.
	Repo string `json:"repo,omitempty"`
}

// SessionMergeRequest is POST /v1/sessions/{id}/merge: the pull request to merge (its number,
// else the project's open one) and how.
type SessionMergeRequest struct {
	Method string `json:"method,omitempty"`
	Number int    `json:"number,omitempty"`
	// Repo names the project of the pull request; empty for the session's primary project.
	Repo string `json:"repo,omitempty"`
}

// SessionPRRequest is POST /v1/sessions/{id}/pr: attach the pull request Number, or with Detach
// clear the primary project's one.
type SessionPRRequest struct {
	Number int  `json:"number,omitempty"`
	Detach bool `json:"detach,omitempty"`
	// Repo names the project of the pull request; empty for the session's primary project.
	Repo string `json:"repo,omitempty"`
}
