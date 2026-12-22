package update

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/version"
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
	if got := strings.Join(Argv(), " "); got != "brew upgrade --cask nickreck/guild/guild" {
		t.Errorf("argv: %s", got)
	}
}

// brewFake records the brew calls of a test, in order, and answers them.
type brewFake struct {
	mu        sync.Mutex
	calls     []string
	updateOut string
	updateErr error
	info      string // the JSON brew info prints
	infoErr   error
	upgradeFn func() ([]byte, error)
}

func (f *brewFake) record(call string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call)
}

func (f *brewFake) seen() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

// fakeBrew replaces every brew call and the clock, and restores them (and the
// package state) when the test ends. The clock is the returned func's result.
func fakeBrew(t *testing.T, f *brewFake) *time.Time {
	t.Helper()
	Reset()
	oldLook, oldInfo, oldUpdate, oldRun, oldNow := lookBrew, brewOutput, brewUpdate, runUpgrade, now
	t.Cleanup(func() {
		lookBrew, brewOutput, brewUpdate, runUpgrade, now = oldLook, oldInfo, oldUpdate, oldRun, oldNow
		Reset()
	})
	clock := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	now = func() time.Time { return clock }
	lookBrew = func() error { return nil }
	brewUpdate = func(context.Context) ([]byte, error) {
		f.record("update")
		return []byte(f.updateOut), f.updateErr
	}
	brewOutput = func(_ context.Context, args ...string) ([]byte, error) {
		f.record(strings.Join(args, " "))
		return []byte(f.info), f.infoErr
	}
	runUpgrade = func(context.Context, []string) ([]byte, error) {
		f.record("upgrade")
		if f.upgradeFn != nil {
			return f.upgradeFn()
		}
		return nil, nil
	}
	return &clock
}

const infoCmd = "info --json=v2 --cask nickreck/guild/guild"

func caskJSON(v string) string { return `{"casks":[{"version":"` + v + `"}]}` }

func TestCheckRefreshesHomebrewBeforeReadingTheCask(t *testing.T) {
	f := &brewFake{info: caskJSON("99.0.0")}
	fakeBrew(t, f)
	info := Check()
	if info.Latest != "99.0.0" || !info.Available || info.Version != version.Version {
		t.Fatalf("%+v", info)
	}
	if got := strings.Join(f.seen(), "|"); got != "update|"+infoCmd {
		t.Fatalf("brew calls: %s", got)
	}
}

func TestCheckWithoutHomebrewRunsNothing(t *testing.T) {
	f := &brewFake{}
	fakeBrew(t, f)
	lookBrew = func() error { return errors.New("not found") }
	info := Check()
	if info.Message != "Homebrew is not installed." || info.Available || len(f.seen()) != 0 {
		t.Fatalf("%+v %v", info, f.seen())
	}
}

func TestCheckReportsUpToDate(t *testing.T) {
	f := &brewFake{info: caskJSON(version.Version)}
	fakeBrew(t, f)
	if info := Check(); info.Available || info.Message != "guild is up to date." {
		t.Fatalf("%+v", info)
	}
}

func TestFailedRefreshNeverSaysUpToDate(t *testing.T) {
	f := &brewFake{updateErr: errors.New("offline"), info: caskJSON(version.Version)}
	fakeBrew(t, f)
	info := Check()
	if info.Available || info.Latest != version.Version {
		t.Fatalf("%+v", info)
	}
	if info.Message != "Could not reach Homebrew to check for updates." {
		t.Fatalf("message %q", info.Message)
	}
}

func TestFailedRefreshWithUnreadableCaskNeverSaysUpToDate(t *testing.T) {
	f := &brewFake{updateErr: errors.New("offline"), infoErr: errors.New("offline")}
	fakeBrew(t, f)
	info := Check()
	if info.Available || info.Latest != "" || info.Message != "Could not reach Homebrew to check for updates." {
		t.Fatalf("%+v", info)
	}
}

func TestBusyRefreshSaysBusyAndRetriesSoon(t *testing.T) {
	f := &brewFake{
		updateOut: "Error: Another active Homebrew update process is already in progress.",
		updateErr: errors.New("exit 1"),
		info:      caskJSON(version.Version),
	}
	clock := fakeBrew(t, f)
	info := Check()
	if info.Available || info.Message != "Homebrew is busy updating; try again in a moment." {
		t.Fatalf("%+v", info)
	}
	*clock = clock.Add(retryTTL)
	Check()
	if got := len(f.seen()); got != 4 {
		t.Fatalf("a busy check was kept past %v: %v", retryTTL, f.seen())
	}
}

func TestBusyRefreshStillReportsANewerRelease(t *testing.T) {
	f := &brewFake{
		updateOut: "Error: Another active Homebrew update process is already in progress.",
		updateErr: errors.New("exit 1"),
		info:      caskJSON("99.0.0"),
	}
	fakeBrew(t, f)
	if info := Check(); !info.Available || info.Message != "guild 99.0.0 is available." {
		t.Fatalf("%+v", info)
	}
}

func TestFailedRefreshStillReportsANewerRelease(t *testing.T) {
	f := &brewFake{updateErr: errors.New("offline"), info: caskJSON("99.0.0")}
	fakeBrew(t, f)
	if info := Check(); !info.Available || info.Latest != "99.0.0" || info.Message != "guild 99.0.0 is available." {
		t.Fatalf("%+v", info)
	}
}

func TestCheckIsCachedAndCheckNowIsNot(t *testing.T) {
	f := &brewFake{info: caskJSON(version.Version)}
	clock := fakeBrew(t, f)
	Check()
	Check()
	if got := len(f.seen()); got != 2 { // one round: update, info
		t.Fatalf("two checks made %d brew calls: %v", got, f.seen())
	}
	f.info = caskJSON("99.0.0")
	if info := CheckNow(); !info.Available {
		t.Fatalf("forced check read the cache: %+v", info)
	}
	if got := len(f.seen()); got != 4 {
		t.Fatalf("forced check made %d brew calls in total: %v", got, f.seen())
	}
	if info := Check(); !info.Available || len(f.seen()) != 4 {
		t.Fatalf("forced check did not refresh the cache: %+v %v", info, f.seen())
	}
	*clock = clock.Add(cacheTTL)
	f.info = caskJSON(version.Version)
	if info := Check(); info.Available || len(f.seen()) != 6 {
		t.Fatalf("an hour old answer was kept: %+v %v", info, f.seen())
	}
}

func TestFailedRefreshIsCachedOnlyBriefly(t *testing.T) {
	f := &brewFake{updateErr: errors.New("offline"), info: caskJSON(version.Version)}
	clock := fakeBrew(t, f)
	Check()
	*clock = clock.Add(retryTTL - time.Second)
	Check()
	if got := len(f.seen()); got != 2 {
		t.Fatalf("a failed check was retried within %v: %v", retryTTL, f.seen())
	}
	*clock = clock.Add(time.Second)
	f.updateErr = nil
	if info := Check(); info.Message != "guild is up to date." || len(f.seen()) != 4 {
		t.Fatalf("a failed check was kept past %v: %+v %v", retryTTL, info, f.seen())
	}
}

// waitState polls until the install reaches state.
func waitState(t *testing.T, want string) Info {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		info := Check()
		if info.State == want {
			return info
		}
		if time.Now().After(deadline) {
			t.Fatalf("state never became %q: %+v", want, info)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestInstallRefreshesHomebrewThenUpgrades(t *testing.T) {
	f := &brewFake{info: caskJSON(version.Version)}
	fakeBrew(t, f)
	Check() // fills the cache, so Install's own Check makes no brew call
	before := len(f.seen())
	release := make(chan struct{})
	f.upgradeFn = func() ([]byte, error) {
		<-release
		return nil, nil
	}
	if info := Install(); info.State != "installing" {
		t.Fatalf("state %q", info.State)
	}
	close(release)
	waitState(t, "ready")
	if got := strings.Join(f.seen()[before:], "|"); got != "update|upgrade" {
		t.Fatalf("brew calls: %s", got)
	}
}

func TestInstallRunsTheUpgradeCommand(t *testing.T) {
	f := &brewFake{info: caskJSON(version.Version)}
	fakeBrew(t, f)
	runUpgrade = func(_ context.Context, argv []string) ([]byte, error) {
		if strings.Join(argv, " ") != strings.Join(Argv(), " ") {
			t.Errorf("unexpected argv %v", argv)
		}
		return nil, nil
	}
	Install()
	waitState(t, "ready")
}

func TestInstallFailureKeepsBrewOutput(t *testing.T) {
	f := &brewFake{info: caskJSON(version.Version), upgradeFn: func() ([]byte, error) {
		return []byte("Error: app is in use"), errors.New("exit 1")
	}}
	fakeBrew(t, f)
	Install()
	if got := waitState(t, "failed").Error; got != "Error: app is in use" {
		t.Fatal(got)
	}
}

func TestInstallStopsWhenTheRefreshFails(t *testing.T) {
	f := &brewFake{info: caskJSON(version.Version), updateOut: "Error: could not resolve host", updateErr: errors.New("exit 1")}
	fakeBrew(t, f)
	Install()
	info := waitState(t, "failed")
	if info.Error != "Error: could not resolve host" {
		t.Fatalf("error %q", info.Error)
	}
	for _, c := range f.seen() {
		if c == "upgrade" {
			t.Fatalf("upgrade ran after a failed refresh: %v", f.seen())
		}
	}
}

func TestInstallGoesOnWhenAnotherUpdateIsRunning(t *testing.T) {
	f := &brewFake{
		info:      caskJSON(version.Version),
		updateOut: "Error: Another active Homebrew update process is already in progress.",
		updateErr: errors.New("exit 1"),
	}
	fakeBrew(t, f)
	Check() // fills the cache, so Install's own Check makes no brew call
	before := len(f.seen())
	Install()
	waitState(t, "ready")
	if got := strings.Join(f.seen()[before:], "|"); got != "update|upgrade" {
		t.Fatalf("brew calls: %s", got)
	}
}
