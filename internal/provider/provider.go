package provider

import (
	"context"
	"strings"
	"time"

	"github.com/nickreck/agentctl/internal/usage"
)

type Command struct {
	Args []string
	Dir  string
}

// Discovery lists the models a provider can run. Manual means the list may be
// incomplete and the user can type another id. Missing means the CLI is absent.
// Labels and Details are optional display names and descriptions by model id.
type Discovery struct {
	Models  []string
	Default string
	Manual  bool
	Missing bool
	Note    string
	Labels  map[string]string
	Details map[string]string
}

// Label is the display name for a model, or its id.
func (d Discovery) Label(model string) string {
	if l := d.Labels[model]; l != "" {
		return l
	}
	return model
}

type Event struct {
	Kind     string
	Text     string
	Status   string
	Activity string
	Session  string
	Usage    *usage.Snapshot
}

type UsageInput struct {
	Worktree         string
	Model            string
	ProviderSession  string
	TranscriptPath   string
	TranscriptOffset int64
	Now              time.Time
}

type UsageResult struct {
	Snapshots        []usage.Snapshot
	TranscriptPath   string
	TranscriptOffset int64
}

type AuthStatus int

const (
	AuthUnknown AuthStatus = iota
	AuthLoggedIn
	AuthLoggedOut
	AuthMissing
)

func (s AuthStatus) String() string {
	switch s {
	case AuthLoggedIn:
		return "logged in"
	case AuthLoggedOut:
		return "logged out"
	case AuthMissing:
		return "not installed"
	default:
		return "unknown"
	}
}

// AuthResult is a provider's login state and the command that starts login.
type AuthResult struct {
	Status AuthStatus
	Detail string
	Login  []string
}

type Provider interface {
	ID() string
	Name() string
	Discover(ctx context.Context) (Discovery, error)
	Auth(ctx context.Context) (AuthResult, error)
	Command(model, worktree, providerSession, name string) (Command, error)
	ParseLine(line, fallbackModel string) []Event
	CollectUsage(ctx context.Context, in UsageInput) (UsageResult, error)
}

type Registry struct {
	order []Provider
	byID  map[string]Provider
}

func NewRegistry(providers ...Provider) *Registry {
	r := &Registry{byID: map[string]Provider{}}
	for _, p := range providers {
		r.order = append(r.order, p)
		r.byID[p.ID()] = p
	}
	return r
}

func (r *Registry) All() []Provider { return r.order }

func (r *Registry) Get(id string) (Provider, bool) {
	p, ok := r.byID[id]
	return p, ok
}

func Display(p Provider, raw, model string) string {
	var b strings.Builder
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		events := p.ParseLine(line, model)
		wrote := false
		for _, ev := range events {
			if ev.Text == "" {
				continue
			}
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(ev.Text)
			wrote = true
		}
		if !wrote && !strings.HasPrefix(strings.TrimSpace(line), "{") {
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(line)
		}
	}
	return b.String()
}
