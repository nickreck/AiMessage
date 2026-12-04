package claude

import (
	"context"
	"encoding/json"
	"os/exec"
	"strings"

	"github.com/nickreck/agentctl/internal/provider"
)

func (p Provider) Auth(ctx context.Context) (provider.AuthResult, error) {
	login := []string{p.bin(), "auth", "login"}
	if p.Runner == nil {
		if _, err := exec.LookPath(p.bin()); err != nil {
			return provider.AuthResult{Status: provider.AuthMissing, Detail: "not installed", Login: login}, nil
		}
	}
	out, err := p.run(ctx, p.bin(), "auth", "status", "--json")
	status, detail, ok := parseClaudeAuth(out)
	if !ok {
		if err != nil {
			return provider.AuthResult{Status: provider.AuthUnknown, Detail: firstLine(err.Error()), Login: login}, nil
		}
		return provider.AuthResult{Status: provider.AuthUnknown, Detail: "could not read claude auth status", Login: login}, nil
	}
	return provider.AuthResult{Status: status, Detail: detail, Login: login}, nil
}

func parseClaudeAuth(out []byte) (provider.AuthStatus, string, bool) {
	var raw struct {
		LoggedIn   bool   `json:"loggedIn"`
		AuthMethod string `json:"authMethod"`
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return provider.AuthUnknown, "", false
	}
	detail := raw.AuthMethod
	if detail == "" {
		detail = "claude auth status"
	}
	if raw.LoggedIn {
		return provider.AuthLoggedIn, detail, true
	}
	return provider.AuthLoggedOut, detail, true
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return s
}
