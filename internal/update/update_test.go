package update

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/aimessage/internal/version"
)

func TestNewer(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"1.0.1", "1.0.0", true},
		{"1.0.0", "1.0.0", false},
		{"v1.2", "1.1.9", true},
		{"1.0.0", "1.0.1", false},
		{"2.0.0-rc1", "1.9.9", true},
	} {
		if got := newer(tc.a, tc.b); got != tc.want {
			t.Errorf("newer(%q,%q)=%v", tc.a, tc.b, got)
		}
	}
}

// tapList makes brew report the given taps and fail any other call.
func tapList(t *testing.T, taps string) {
	t.Helper()
	old := brewOutput
	t.Cleanup(func() { brewOutput = old })
	brewOutput = func(_ context.Context, args ...string) ([]byte, error) {
		if strings.Join(args, " ") != "tap" {
			t.Errorf("unexpected brew call %v", args)
		}
		return []byte(taps), nil
	}
}

func TestArgvIsCaskUpgrade(t *testing.T) {
	for _, tc := range []struct{ name, taps, want string }{
		{"guild tap", "homebrew/cask\nnickreck/guild\n", "brew upgrade --cask nickreck/guild/guild"},
		{"no tap yet", "homebrew/cask\n", "brew upgrade --cask nickreck/guild/guild"},
		{"legacy tap only", "homebrew/cask\nnickreck/aimessage\n", "brew upgrade --cask nickreck/aimessage/guild"},
		{"both taps", "nickreck/aimessage\nnickreck/guild\n", "brew upgrade --cask nickreck/guild/guild"},
	} {
		tapList(t, tc.taps)
		if got := strings.Join(Argv(), " "); got != tc.want {
			t.Errorf("%s: %s", tc.name, got)
		}
	}
	old := brewOutput
	t.Cleanup(func() { brewOutput = old })
	brewOutput = func(context.Context, ...string) ([]byte, error) { return nil, errors.New("offline") }
	if got := strings.Join(Argv(), " "); got != "brew upgrade --cask nickreck/guild/guild" {
		t.Errorf("brew failing: %s", got)
	}
}

func TestCheckReadsCaskVersion(t *testing.T) {
	if _, err := exec.LookPath("brew"); err != nil {
		t.Skip("brew not installed")
	}
	old := brewOutput
	t.Cleanup(func() { brewOutput = old })
	brewOutput = func(_ context.Context, args ...string) ([]byte, error) {
		if strings.Join(args, " ") == "tap" {
			return []byte("nickreck/guild\n"), nil
		}
		if strings.Join(args, " ") != "info --json=v2 --cask nickreck/guild/guild" {
			t.Errorf("unexpected brew call %v", args)
		}
		return []byte(`{"casks":[{"version":"99.0.0"}]}`), nil
	}
	info := check()
	if info.Latest != "99.0.0" || !info.Available || info.Version != version.Version {
		t.Fatalf("%+v", info)
	}
	brewOutput = func(context.Context, ...string) ([]byte, error) { return nil, errors.New("offline") }
	if info := check(); info.Available || info.Latest != "" {
		t.Fatalf("%+v", info)
	}
}

func TestInstallRunsInBackgroundThenReady(t *testing.T) {
	Reset()
	oldBrew, oldRun := brewOutput, runUpgrade
	t.Cleanup(func() { brewOutput, runUpgrade = oldBrew, oldRun; Reset() })
	brewOutput = func(context.Context, ...string) ([]byte, error) { return nil, errors.New("offline") }
	release := make(chan struct{})
	runUpgrade = func(_ context.Context, argv []string) ([]byte, error) {
		if strings.Join(argv, " ") != strings.Join(Argv(), " ") {
			t.Errorf("unexpected argv %v", argv)
		}
		<-release
		return nil, nil
	}
	if info := Install(); info.State != "installing" {
		t.Fatalf("state %q", info.State)
	}
	close(release)
	deadline := time.Now().Add(15 * time.Second)
	for Check().State != "ready" {
		if time.Now().After(deadline) {
			t.Fatalf("never ready: %+v", Check())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestInstallFailureKeepsBrewOutput(t *testing.T) {
	Reset()
	oldBrew, oldRun := brewOutput, runUpgrade
	t.Cleanup(func() { brewOutput, runUpgrade = oldBrew, oldRun; Reset() })
	brewOutput = func(context.Context, ...string) ([]byte, error) { return nil, errors.New("offline") }
	runUpgrade = func(context.Context, []string) ([]byte, error) {
		return []byte("Error: app is in use"), errors.New("exit 1")
	}
	Install()
	deadline := time.Now().Add(15 * time.Second)
	for Check().State != "failed" {
		if time.Now().After(deadline) {
			t.Fatalf("never failed: %+v", Check())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := Check().Error; got != "Error: app is in use" {
		t.Fatal(got)
	}
}
