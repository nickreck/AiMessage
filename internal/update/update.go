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

const tap = "nickreck/aimessage/aimessage"

// Info is what GET /v1/update returns.
type Info struct {
	Version   string `json:"version"`
	Latest    string `json:"latest,omitempty"`
	Available bool   `json:"available"`
	Command   string `json:"command"`
	Installed string `json:"installed"`
	Message   string `json:"message"`
}

var (
	mu       sync.Mutex
	cached   Info
	cachedAt time.Time
)

// Check compares the running version with the tap. Homebrew is slow, so the
// answer is cached for an hour.
func Check() Info {
	mu.Lock()
	defer mu.Unlock()
	if !cachedAt.IsZero() && time.Since(cachedAt) < time.Hour {
		return cached
	}
	cached = check()
	cachedAt = time.Now()
	return cached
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
	out, err := brewOutput(ctx, "info", "--json=v2", "--cask", tap)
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

// Argv is the upgrade command. aimessage ships as the cask only: the Mac app
// bundle carries the command line (aimessage-cli, linked as "aimessage").
func Argv() []string {
	return []string{"brew", "upgrade", "--cask", tap}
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
