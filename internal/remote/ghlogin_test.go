package remote

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// stubGH writes a gh script that runs body and returns its path.
func stubGH(t *testing.T, body string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "gh")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

func TestGHLogin(t *testing.T) {
	bin := stubGH(t, `[ "$*" = "api user --jq .login" ] || exit 2; echo octocat`)
	login, err := GHLogin(context.Background(), bin)
	if err != nil || login != "octocat" {
		t.Fatalf("%q, %v", login, err)
	}
}

func TestGHLoginNotLoggedIn(t *testing.T) {
	for name, body := range map[string]string{
		"gh fails":     `echo "gh_secret_token in message" >&2; echo partial; exit 1`,
		"empty output": `exit 0`,
		"odd output":   `echo "two words"`,
	} {
		_, err := GHLogin(context.Background(), stubGH(t, body))
		if !errors.Is(err, ErrGHNotLoggedIn) {
			t.Errorf("%s: %v", name, err)
		} else if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "partial") {
			t.Errorf("%s: gh's output leaked into the error: %v", name, err)
		}
	}
	if _, err := GHLogin(context.Background(), filepath.Join(t.TempDir(), "missing")); !errors.Is(err, ErrGHNotLoggedIn) {
		t.Errorf("gh missing: %v", err)
	}
}
