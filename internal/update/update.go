// Package update reports whether Homebrew has a newer build and how to get it.
package update

import (
	"context"
	"encoding/json"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nickreck/aimessage/internal/version"
)

const (
	// caskRef is the cask in the Guild tap.
	caskRef = "nickreck/guild/guild"
	// legacyCaskRef is the same cask reached through the tap named before the
	// rename (nickreck/aimessage), which installs made then still have.
	legacyCaskRef = "nickreck/aimessage/guild"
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
	mu       sync.Mutex
	cached   Info
	cachedAt time.Time

	// state and stateErr describe the background install; guarded by mu.
	state    string
	stateErr string
)

// runUpgrade runs the upgrade command; tests replace it.
var runUpgrade = func(ctx context.Context, argv []string) ([]byte, error) {
	return exec.CommandContext(ctx, argv[0], argv[1:]...).CombinedOutput()
}

// Reset forgets the cache and the install state. Tests call it.
func Reset() {
	mu.Lock()
	defer mu.Unlock()
	cached, cachedAt, state, stateErr = Info{}, time.Time{}, "", ""
}

// Install upgrades the cask in the background and returns at once. Progress
// shows in Check's State: installing, then ready (restart the app to load the
// build) or failed. It does nothing while an install runs or after one is ready.
func Install() Info {
	mu.Lock()
	if state == "installing" || state == "ready" {
		mu.Unlock()
		return Check()
	}
	state, stateErr = "installing", ""
	mu.Unlock()
	go func() {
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

// Check compares the running version with the tap. Homebrew is slow, so the
// answer is cached for an hour.
func Check() Info {
	mu.Lock()
	defer mu.Unlock()
	if cachedAt.IsZero() || time.Since(cachedAt) >= time.Hour {
		cached = check()
		cachedAt = time.Now()
	}
	info := cached
	info.State, info.Error = state, stateErr
	return info
}

func check() Info {
	info := Info{Version: version.Version}
	if _, err := exec.LookPath("brew"); err != nil {
		info.Message = "Homebrew is not installed."
		return info
	}
	info.Installed = "cask"
	info.Command = strings.Join(Argv(), " ")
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
		info.Message = "aimessage " + info.Latest + " is available."
	case info.Latest != "":
		info.Message = "aimessage is up to date."
	default:
		info.Message = "Could not read the latest version from Homebrew."
	}
	return info
}

// brewOutput runs brew; tests replace it.
var brewOutput = func(ctx context.Context, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, "brew", args...).Output()
}

// cask is the cask to read and upgrade. Installs made before the tap was
// renamed only have nickreck/aimessage tapped, so they keep using that name
// until they tap the new one.
func cask() string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := brewOutput(ctx, "tap")
	if err != nil {
		return caskRef
	}
	var legacy bool
	for _, t := range strings.Fields(string(out)) {
		switch strings.ToLower(t) {
		case "nickreck/guild":
			return caskRef
		case "nickreck/aimessage":
			legacy = true
		}
	}
	if legacy {
		return legacyCaskRef
	}
	return caskRef
}

// Argv is the upgrade command. Guild ships as the cask only: the Mac app
// bundle carries the command line (aimessage-cli, linked as "aimessage").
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
