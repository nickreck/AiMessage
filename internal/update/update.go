// Package update reports whether Homebrew has a newer build and how to get it.
// Homebrew's tap is refreshed first (brew update): brew info and brew upgrade
// read the local tap clone and would otherwise miss releases made since it was
// last fetched.
package update

import (
	"context"
	"encoding/json"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nickreck/guild/internal/version"
)

const (
	// caskRef is the cask in the Guild tap.
	caskRef = "nickreck/guild/guild"

	// cacheTTL is how long an answer is kept: Homebrew is slow.
	cacheTTL = time.Hour
	// retryTTL is how long an answer is kept when the refresh failed, so the
	// next check tries again soon.
	retryTTL = 5 * time.Minute
	// refreshTimeout bounds brew update, which fetches every tap.
	refreshTimeout = 90 * time.Second
)

// Info is what GET /v1/update returns.
type Info struct {
	Version   string `json:"version"`
	Latest    string `json:"latest,omitempty"`
	Available bool   `json:"available"`
	Command   string `json:"command"`
	Installed string `json:"installed"`
	Message   string `json:"message"`
	// State is "" (idle), "installing", "ready" (the new build is on disk and
	// needs an app restart) or "failed".
	State string `json:"state,omitempty"`
	Error string `json:"error,omitempty"`
}

var (
	mu        sync.Mutex
	cached    Info
	cachedAt  time.Time
	cachedTTL time.Duration // how long cached stays good

	// state and stateErr describe the background install; guarded by mu.
	state    string
	stateErr string
)

// runUpgrade runs the upgrade command; tests replace it.
var runUpgrade = func(ctx context.Context, argv []string) ([]byte, error) {
	return exec.CommandContext(ctx, argv[0], argv[1:]...).CombinedOutput()
}

// brewUpdate refreshes Homebrew's taps; tests replace it.
var brewUpdate = func(ctx context.Context) ([]byte, error) {
	return exec.CommandContext(ctx, "brew", "update", "--quiet").CombinedOutput()
}

// lookBrew fails when Homebrew is not installed; tests replace it.
var lookBrew = func() error {
	_, err := exec.LookPath("brew")
	return err
}

// now is the clock; tests replace it.
var now = time.Now

// Reset forgets the cache and the install state. Tests call it.
func Reset() {
	mu.Lock()
	defer mu.Unlock()
	cached, cachedAt, cachedTTL, state, stateErr = Info{}, time.Time{}, 0, "", ""
}

// refresh fetches the latest Homebrew taps, so the cask version read next is
// current.
func refresh() ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), refreshTimeout)
	defer cancel()
	return brewUpdate(ctx)
}

// updateBusy reports whether brew update refused to run because another
// Homebrew update is in progress.
func updateBusy(out []byte) bool {
	return strings.Contains(string(out), "Another active Homebrew update process")
}

// Install refreshes Homebrew, then upgrades the cask, in the background and
// returns at once. Without the refresh brew can skip its own and upgrade to
// nothing. Progress shows in Check's State: installing, then ready (restart the
// app to load the build) or failed. It does nothing while an install runs or
// after one is ready.
func Install() Info {
	mu.Lock()
	if state == "installing" || state == "ready" {
		mu.Unlock()
		return Check()
	}
	state, stateErr = "installing", ""
	mu.Unlock()
	go func() {
		// Another brew update in progress (a check) is already fetching the
		// taps, so it is no reason to give up: upgrade on what it leaves.
		if out, err := refresh(); err != nil && !updateBusy(out) {
			mu.Lock()
			defer mu.Unlock()
			state, stateErr = "failed", failure(out, err)
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		defer cancel()
		out, err := runUpgrade(ctx, Argv())
		mu.Lock()
		defer mu.Unlock()
		if err != nil {
			state, stateErr = "failed", failure(out, err)
			return
		}
		state = "ready"
	}()
	return Check()
}

// failure keeps the last lines of brew's output, which say what went wrong.
func failure(out []byte, err error) string {
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) > 6 {
		lines = lines[len(lines)-6:]
	}
	if msg := strings.TrimSpace(strings.Join(lines, "\n")); msg != "" {
		return msg
	}
	return err.Error()
}

// Check compares the running version with the tap, after refreshing Homebrew.
// Homebrew is slow, so the answer is cached for an hour (five minutes when the
// refresh failed).
func Check() Info { return check(false) }

// CheckNow is Check without the cache, for someone who asked for a fresh answer.
func CheckNow() Info { return check(true) }

func check(force bool) Info {
	mu.Lock()
	defer mu.Unlock()
	if force || cachedAt.IsZero() || now().Sub(cachedAt) >= cachedTTL {
		cached, cachedTTL = lookup()
		cachedAt = now()
	}
	info := cached
	info.State, info.Error = state, stateErr
	return info
}

// lookup asks Homebrew for the latest version, and says how long the answer
// stays good.
func lookup() (Info, time.Duration) {
	info := Info{Version: version.Version}
	if lookBrew() != nil {
		info.Message = "Homebrew is not installed."
		return info, cacheTTL
	}
	info.Installed = "cask"
	info.Command = strings.Join(Argv(), " ")
	refreshOut, refreshErr := refresh()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, err := brewOutput(ctx, "info", "--json=v2", "--cask", cask())
	if err == nil {
		var body struct {
			Casks []struct {
				Version string `json:"version"`
			} `json:"casks"`
		}
		if json.Unmarshal(out, &body) == nil && len(body.Casks) > 0 {
			info.Latest = body.Casks[0].Version
		}
	}
	info.Available = info.Latest != "" && newer(info.Latest, info.Version)
	switch {
	case info.Available:
		info.Message = "guild " + info.Latest + " is available."
	case refreshErr != nil && updateBusy(refreshOut):
		// Unlike Install, which can upgrade on what the other update leaves, a
		// check cannot trust a tap that may be mid-fetch: it is a failed refresh
		// (no "up to date", retried soon), just worded as busy, not unreachable.
		info.Message = "Homebrew is busy updating; try again in a moment."
	case refreshErr != nil:
		// The tap may be stale: never say "up to date" from it.
		info.Message = "Could not reach Homebrew to check for updates."
	case info.Latest != "":
		info.Message = "guild is up to date."
	default:
		info.Message = "Could not read the latest version from Homebrew."
	}
	if refreshErr != nil {
		return info, retryTTL
	}
	return info, cacheTTL
}

// brewOutput runs brew; tests replace it.
var brewOutput = func(ctx context.Context, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, "brew", args...).Output()
}

// cask is the cask to read and upgrade.
func cask() string { return caskRef }

// Argv is the upgrade command. Guild ships as the cask only: the Mac app
// bundle carries the command line (guild-cli, linked as "guild").
func Argv() []string {
	return []string{"brew", "upgrade", "--cask", cask()}
}

func newer(a, b string) bool {
	pa, pb := parts(a), parts(b)
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		if x != y {
			return x > y
		}
	}
	return false
}

func parts(v string) []int {
	v = strings.TrimPrefix(v, "v")
	if i := strings.IndexAny(v, "-+_ "); i >= 0 {
		v = v[:i]
	}
	var out []int
	for _, p := range strings.Split(v, ".") {
		n, _ := strconv.Atoi(p)
		out = append(out, n)
	}
	return out
}
