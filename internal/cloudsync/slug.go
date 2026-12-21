package cloudsync

import (
	"errors"
	"fmt"
	"strings"

	"github.com/nickreck/guild/internal/cloud/wire"
	"github.com/nickreck/guild/internal/gitx"
	"github.com/nickreck/guild/internal/memory"
)

// ErrNoOrigin is a repo with no origin remote: there is nothing to sync it under.
var ErrNoOrigin = errors.New("the repo has no origin remote")

// SlugOf returns the sync key of a git origin URL: "owner/repo" lowercased, for a github.com origin
// in any of git's forms (https, ssh, scp-style, with or without .git). Any other origin cannot sync.
// Errors never quote the origin, which can hold a password.
func SlugOf(origin string) (string, error) {
	if strings.TrimSpace(origin) == "" {
		return "", ErrNoOrigin
	}
	rest, ok := strings.CutPrefix(memory.NormalizeRemote(origin), "github.com/")
	if !ok {
		return "", errors.New("the origin is not on github.com; only GitHub repos sync")
	}
	slug, err := wire.ParseSlug(rest)
	if err != nil {
		return "", fmt.Errorf("the origin is not a GitHub repo: %w", err)
	}
	return slug, nil
}

// RepoSlug returns the sync key of the checkout at dir, from its origin remote.
func RepoSlug(dir string) (string, error) { return SlugOf(gitx.RemoteOrigin(dir)) }
