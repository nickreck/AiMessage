package grok

import (
	"context"
	"os/exec"
	"strings"

	"github.com/nickreck/agentctl/internal/provider"
)

func (p Provider) Auth(ctx context.Context) (provider.AuthResult, error) {
	login := []string{p.bin(), "login"}
	if p.Runner == nil {
		if _, err := exec.LookPath(p.bin()); err != nil {
			return provider.AuthResult{Status: provider.AuthMissing, Detail: "not installed", Login: login}, nil
		}
	}
	out, err := p.run(ctx, p.bin(), "models")
	return parseGrokAuth(out, err, login), nil
}

func parseGrokAuth(out string, err error, login []string) provider.AuthResult {
	text := strings.TrimSpace(out)
	lower := strings.ToLower(text)
	switch {
	case strings.Contains(lower, "not authenticated"), strings.Contains(lower, "not logged in"):
		return provider.AuthResult{Status: provider.AuthLoggedOut, Detail: firstLine(text), Login: login}
	case err != nil:
		detail := firstLine(text)
		if detail == "" {
			detail = firstLine(err.Error())
		}
		return provider.AuthResult{Status: provider.AuthUnknown, Detail: detail, Login: login}
	case text == "":
		return provider.AuthResult{Status: provider.AuthUnknown, Detail: "grok models returned nothing", Login: login}
	default:
		return provider.AuthResult{Status: provider.AuthLoggedIn, Detail: firstLine(text), Login: login}
	}
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return s
}
