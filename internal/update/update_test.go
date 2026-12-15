package update

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"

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

func TestArgvIsCaskUpgrade(t *testing.T) {
	if got := strings.Join(Argv(), " "); got != "brew upgrade --cask nickreck/aimessage/aimessage" {
		t.Fatal(got)
	}
}

func TestCheckReadsCaskVersion(t *testing.T) {
	if _, err := exec.LookPath("brew"); err != nil {
		t.Skip("brew not installed")
	}
	old := brewOutput
	t.Cleanup(func() { brewOutput = old })
	brewOutput = func(_ context.Context, args ...string) ([]byte, error) {
		if strings.Join(args, " ") != "info --json=v2 --cask nickreck/aimessage/aimessage" {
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
