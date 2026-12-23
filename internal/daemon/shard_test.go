package daemon

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// The daemon tests cannot run in parallel inside one process: every harness sets GUILD_HOME, HOME
// and PATH, which are process-wide. They run in parallel as processes instead. Run from a plain
// `go test`, the test binary lists its tests, starts itself once per shard with a share of them and
// prints the shards' output one after the other; a shard is told apart by GUILD_TEST_SHARD.
//
// GUILD_TEST_SHARDS sets the number of shards (default: twice the CPU count, at most 8; the tests wait on disk
// and child processes more than they compute); 1 turns this
// off. A run that asks for particular tests, a listing, a benchmark or a profile is not split.

const (
	shardEnv      = "GUILD_TEST_SHARD"  // set in a shard process: its index, or "list"
	shardCountEnv = "GUILD_TEST_SHARDS" // the number of shards the owner wants
	maxShards     = 8
)

// shardCount is how many processes to use, given the CPUs and the owner's setting.
func shardCount(setting string, cpus int) int {
	if setting != "" {
		if n, err := strconv.Atoi(setting); err == nil && n >= 1 {
			return n
		}
	}
	return max(1, min(maxShards, 2*cpus))
}

// shardable reports whether a run with these test-binary flags may be split. A flag that selects
// tests, lists them, or writes a file the whole run produces would give a partial or a clobbered
// result when split.
func shardable(args []string) bool {
	for _, a := range args {
		name, _, _ := strings.Cut(strings.TrimLeft(a, "-"), "=")
		switch name {
		case "test.run", "test.list", "test.bench", "test.fuzz", "test.skip",
			"test.coverprofile", "test.cpuprofile", "test.memprofile", "test.blockprofile",
			"test.mutexprofile", "test.trace", "test.testlogfile", "test.gocoverdir":
			return false
		}
	}
	return true
}

// splitTests deals the tests out to n shards in turn, so neighbouring tests, which tend to share a
// cost, land on different shards.
func splitTests(names []string, n int) [][]string {
	out := make([][]string, n)
	for i, name := range names {
		out[i%n] = append(out[i%n], name)
	}
	return out
}

// runSharded runs this test binary as shards when that applies. It reports the exit code and
// whether it handled the run; false means the caller runs the tests itself.
func runSharded() (int, bool) {
	if os.Getenv(shardEnv) != "" || !shardable(os.Args[1:]) {
		return 0, false
	}
	n := shardCount(os.Getenv(shardCountEnv), runtime.NumCPU())
	if n < 2 {
		return 0, false
	}
	self, err := os.Executable()
	if err != nil {
		return 0, false
	}
	listing := exec.Command(self, append(append([]string{}, os.Args[1:]...), "-test.list=.")...)
	listing.Env = append(os.Environ(), shardEnv+"=list")
	raw, err := listing.Output()
	if err != nil {
		return 0, false // cannot list: run unsplit rather than not at all
	}
	var names []string
	for _, line := range strings.Split(string(raw), "\n") {
		if name := strings.TrimSpace(line); strings.HasPrefix(name, "Test") {
			names = append(names, name)
		}
	}
	if len(names) < n {
		return 0, false
	}

	type result struct {
		out  []byte
		code int
	}
	results := make([]result, n)
	var wg sync.WaitGroup
	for i, group := range splitTests(names, n) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			args := append(append([]string{}, os.Args[1:]...), "-test.run=^("+strings.Join(group, "|")+")$")
			cmd := exec.Command(self, args...)
			cmd.Env = append(os.Environ(), shardEnv+"="+strconv.Itoa(i))
			var buf bytes.Buffer
			cmd.Stdout, cmd.Stderr = &buf, &buf
			code := 0
			if err := cmd.Run(); err != nil {
				code = 1
				if ee, ok := err.(*exec.ExitError); ok {
					code = ee.ExitCode()
				}
			}
			results[i] = result{buf.Bytes(), code}
		}()
	}
	wg.Wait()

	code := 0
	for _, r := range results {
		// Each shard ends with its own PASS or FAIL line; one verdict for the run is printed below.
		lines := strings.Split(strings.TrimRight(string(r.out), "\n"), "\n")
		if last := lines[len(lines)-1]; last == "PASS" || last == "FAIL" {
			lines = lines[:len(lines)-1]
		}
		if len(lines) > 0 {
			fmt.Println(strings.Join(lines, "\n"))
		}
		if r.code != 0 {
			code = r.code
		}
	}
	if code == 0 {
		fmt.Println("PASS")
	} else {
		fmt.Println("FAIL")
	}
	return code, true
}

func TestShardCount(t *testing.T) {
	for _, tc := range []struct {
		setting string
		cpus    int
		want    int
	}{
		{"", 1, 2}, {"", 2, 4}, {"", 4, 8}, {"", 16, maxShards},
		{"1", 16, 1}, {"6", 2, 6}, {"0", 8, maxShards}, {"x", 8, maxShards}, {"-3", 8, maxShards},
	} {
		if got := shardCount(tc.setting, tc.cpus); got != tc.want {
			t.Errorf("shardCount(%q, %d) = %d, want %d", tc.setting, tc.cpus, got, tc.want)
		}
	}
}

func TestShardable(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want bool
	}{
		{nil, true},
		{[]string{"-test.v=true", "-test.count=1", "-test.timeout=10m0s", "-test.paniconexit0", "-test.shuffle=on"}, true},
		{[]string{"-test.run=TestX"}, false},
		{[]string{"-test.run", "TestX"}, false},
		{[]string{"-test.list=."}, false},
		{[]string{"-test.bench=."}, false},
		{[]string{"-test.short"}, true},
		{[]string{"-test.coverprofile=c.out"}, false},
		{[]string{"-test.cpuprofile=cpu.out"}, false},
		{[]string{"-test.v=true", "-test.skip=TestY"}, false},
	} {
		if got := shardable(tc.args); got != tc.want {
			t.Errorf("shardable(%v) = %v, want %v", tc.args, got, tc.want)
		}
	}
}

func TestSplitTestsDealsEveryTestOnce(t *testing.T) {
	names := []string{"TestA", "TestB", "TestC", "TestD", "TestE", "TestF", "TestG"}
	groups := splitTests(names, 3)
	if len(groups) != 3 {
		t.Fatalf("%d groups", len(groups))
	}
	seen := map[string]int{}
	for _, g := range groups {
		if len(g) < 2 || len(g) > 3 {
			t.Errorf("uneven split: %v", groups)
		}
		for _, name := range g {
			seen[name]++
		}
	}
	for _, name := range names {
		if seen[name] != 1 {
			t.Errorf("%s was dealt %d times: %v", name, seen[name], groups)
		}
	}
}
