package daemon

import (
	"github.com/nickreck/agentctl/internal/agents"
	"github.com/nickreck/agentctl/internal/config"
	"github.com/nickreck/agentctl/internal/sessions"
)

// Wire types shared by handlers and the generated OpenAPI document, so the
// published schema is the one the handler decodes or encodes.

// ErrorBody is every non-2xx JSON body.
type ErrorBody struct {
	Error         string `json:"error"`
	BudgetWarning string `json:"budget_warning,omitempty"` // 409 on session create when over budget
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

// MemorySearchRequest is POST /v1/memory/search.
type MemorySearchRequest struct {
	Query string `json:"query"`
}

// DefaultModelRequest is POST /v1/models/default.
type DefaultModelRequest struct {
	Model string `json:"model"`
	Tool  string `json:"tool,omitempty"`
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
	Title *string `json:"title,omitempty"`
	Notes *string `json:"notes,omitempty"`
	Repo  *string `json:"repo,omitempty"`
	Done  *bool   `json:"done,omitempty"`
}

// RepoAddRequest is POST /v1/repos: a local path, or a URL to clone.
type RepoAddRequest struct {
	Name string `json:"name,omitempty"`
	Path string `json:"path,omitempty"`
	URL  string `json:"url,omitempty"`
}

// RepoAddReply is the repo that was added (or already existed).
type RepoAddReply struct {
	Name string `json:"name"`
	Path string `json:"path"`
}
