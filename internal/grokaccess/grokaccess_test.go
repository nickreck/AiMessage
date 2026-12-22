package grokaccess

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/agents"
	"github.com/nickreck/guild/internal/config"
)

type fakeKV struct {
	values  map[string]string
	getErr  error
	setErr  error
	setKeys []string
}

func newKV() *fakeKV { return &fakeKV{values: map[string]string{}} }

func (k *fakeKV) KVGet(key string) (string, bool, error) {
	if k.getErr != nil {
		return "", false, k.getErr
	}
	v, ok := k.values[key]
	return v, ok, nil
}

func (k *fakeKV) KVSet(key, value string) error {
	k.setKeys = append(k.setKeys, key)
	if k.setErr != nil {
		return k.setErr
	}
	k.values[key] = value
	return nil
}

type clock struct{ at time.Time }

func (c *clock) now() time.Time { return c.at }

var t0 = time.Date(2026, 12, 22, 9, 30, 0, 0, time.UTC)

func TestTrackerWindow(t *testing.T) {
	kv := newKV()
	c := &clock{at: t0}
	tr := New(kv, c.now)
	if tr.Refused() || !tr.RetryAt().IsZero() {
		t.Fatalf("nothing recorded: refused=%v retry=%v", tr.Refused(), tr.RetryAt())
	}
	if err := tr.RecordRefusal(); err != nil {
		t.Fatal(err)
	}
	if got := kv.values[refusedKey]; got != "2026-12-22T09:30:00Z" {
		t.Fatalf("stored %q", got)
	}
	if !tr.Refused() {
		t.Fatal("refused at t")
	}
	if want := t0.Add(24 * time.Hour); !tr.RetryAt().Equal(want) {
		t.Fatalf("retry at %v, want %v", tr.RetryAt(), want)
	}
	c.at = t0.Add(23*time.Hour + 59*time.Minute)
	if !tr.Refused() {
		t.Fatal("still refused at t+23h59m")
	}
	c.at = t0.Add(24 * time.Hour)
	if tr.Refused() {
		t.Fatal("Grok Build is tried again at t+24h")
	}
	c.at = t0.Add(30 * time.Hour)
	if err := tr.RecordRefusal(); err != nil {
		t.Fatal(err)
	}
	if !tr.Refused() || !tr.RetryAt().Equal(t0.Add(54*time.Hour)) {
		t.Fatalf("a new refusal starts the day over: refused=%v retry=%v", tr.Refused(), tr.RetryAt())
	}
}

func TestTrackerGarbledValueIsNotRefused(t *testing.T) {
	kv := newKV()
	kv.values[refusedKey] = "yesterday-ish"
	tr := New(kv, (&clock{at: t0}).now)
	if tr.Refused() || !tr.RetryAt().IsZero() {
		t.Fatalf("garbled: refused=%v retry=%v", tr.Refused(), tr.RetryAt())
	}
}

func TestTrackerKVErrors(t *testing.T) {
	kv := newKV()
	kv.getErr = errors.New("disk gone")
	kv.setErr = errors.New("read-only database")
	tr := New(kv, (&clock{at: t0}).now)
	if tr.Refused() || !tr.RetryAt().IsZero() {
		t.Fatal("an unreadable value counts as not refused")
	}
	err := tr.RecordRefusal()
	if err == nil || !errors.Is(err, kv.setErr) {
		t.Fatalf("RecordRefusal = %v, want the KV error wrapped", err)
	}
}

const refusal = "Invalid params: Permission Denied: Grok Build isn't available for this account yet."

const cursorModels = "Available models\n\nauto - Auto (default)\ncomposer-2.5 - Composer 2.5\n"

// askEnv is a fake Grok Build at grok and a fake Cursor Agent, each logging the
// arguments of a `-p` run to its own file. grokReply is the shell that answers it.
type askEnv struct {
	grok, cursor       string
	grokLog, cursorLog string
}

func newAskEnv(t *testing.T, grokReply, cursorReply string) askEnv {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	t.Setenv("GUILD_GROK_BIN", "")
	t.Setenv("GUILD_CLAUDE_BIN", "")
	agents.ForgetCached()
	t.Cleanup(agents.ForgetCached)
	e := askEnv{
		grok: filepath.Join(dir, "grok"), cursor: filepath.Join(dir, "cursor-agent"),
		grokLog: filepath.Join(dir, "grok.log"), cursorLog: filepath.Join(dir, "cursor.log"),
	}
	writeScript(t, e.grok, `case "$1" in
--version) echo 'grok 9.9';;
models) printf 'Available models:\n  * grok-4.7 (default)\n';;
-p) printf '%s\n' "$@" > '`+e.grokLog+`'; `+grokReply+`;;
esac
`)
	writeScript(t, e.cursor, `case "$1" in
models) printf '`+strings.ReplaceAll(cursorModels, "\n", `\n`)+`';;
-p) printf '%s\n' "$@" >> '`+e.cursorLog+`'; `+cursorReply+`;;
esac
`)
	t.Setenv("GUILD_CURSOR_BIN", e.cursor)
	return e
}

func writeScript(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
}

func readLog(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const (
	grokOK      = "echo 'from grok'"
	grokRefuses = "echo \"" + refusal + "\" >&2; exit 1"
	cursorOK    = "echo 'from cursor'"
)

func ask(t *testing.T, e askEnv, tr *Tracker, model string) (string, error) {
	t.Helper()
	return Ask(context.Background(), tr, e.grok, model, "hello", 15*time.Second)
}

func TestAskGrokBuildAnswers(t *testing.T) {
	e := newAskEnv(t, grokOK, cursorOK)
	kv := newKV()
	out, err := ask(t, e, New(kv, (&clock{at: t0}).now), "grok-4.7")
	if err != nil || out != "from grok" {
		t.Fatalf("%q %v", out, err)
	}
	if got := readLog(t, e.grokLog); got != "-p\nhello\n--model\ngrok-4.7\n" {
		t.Fatalf("grok argv %q", got)
	}
	if got := readLog(t, e.cursorLog); got != "" {
		t.Fatalf("cursor ran: %q", got)
	}
	if len(kv.setKeys) != 0 {
		t.Fatalf("nothing to record, wrote %v", kv.setKeys)
	}
}

func TestAskGrokBuildRefusedRetriesOnCursorWithItsDefault(t *testing.T) {
	e := newAskEnv(t, grokRefuses, cursorOK)
	kv := newKV()
	tr := New(kv, (&clock{at: t0}).now)
	out, err := ask(t, e, tr, "grok-4.7")
	if err != nil || out != "from cursor" {
		t.Fatalf("%q %v", out, err)
	}
	if !tr.Refused() || kv.values[refusedKey] != "2026-12-22T09:30:00Z" {
		t.Fatalf("refusal not recorded: %v", kv.values)
	}
	if got := readLog(t, e.cursorLog); got != "-p\nhello\n--trust\n" {
		t.Fatalf("cursor argv %q, want grok-4.7 dropped for Cursor's default", got)
	}
}

func TestAskRefusedWithoutDistinctCursorReturnsTheRefusal(t *testing.T) {
	e := newAskEnv(t, grokRefuses, cursorOK)
	same := filepath.Join(t.TempDir(), "cursor-agent")
	if err := os.Symlink(e.grok, same); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GUILD_CURSOR_BIN", same)
	kv := newKV()
	tr := New(kv, (&clock{at: t0}).now)
	out, err := ask(t, e, tr, "")
	if err == nil || !agents.GrokRefused(err.Error()) || out != "" {
		t.Fatalf("want the refusal, got %q %v", out, err)
	}
	if !tr.Refused() {
		t.Fatal("the refusal is still recorded")
	}
	if got := readLog(t, e.cursorLog); got != "" {
		t.Fatalf("cursor ran: %q", got)
	}
}

func TestAskWhileRefusedSkipsGrokBuild(t *testing.T) {
	e := newAskEnv(t, grokOK, cursorOK)
	kv := newKV()
	c := &clock{at: t0}
	tr := New(kv, c.now)
	if err := tr.RecordRefusal(); err != nil {
		t.Fatal(err)
	}
	c.at = t0.Add(time.Hour)
	out, err := ask(t, e, tr, "composer-2.5")
	if err != nil || out != "from cursor" {
		t.Fatalf("%q %v", out, err)
	}
	if got := readLog(t, e.grokLog); got != "" {
		t.Fatalf("Grok Build ran while refused: %q", got)
	}
	if got := readLog(t, e.cursorLog); got != "-p\nhello\n--trust\n--model\ncomposer-2.5\n" {
		t.Fatalf("cursor argv %q, want the listed model kept", got)
	}
	c.at = t0.Add(RetryAfter)
	if out, err := ask(t, e, tr, ""); err != nil || out != "from grok" {
		t.Fatalf("after a day Grok Build is tried again: %q %v", out, err)
	}
}

func TestAskOtherGrokErrorIsNotARefusal(t *testing.T) {
	e := newAskEnv(t, "echo 'rate limited' >&2; exit 1", cursorOK)
	kv := newKV()
	out, err := ask(t, e, New(kv, (&clock{at: t0}).now), "")
	if err == nil || !strings.Contains(err.Error(), "rate limited") || out != "" {
		t.Fatalf("%q %v", out, err)
	}
	if len(kv.setKeys) != 0 || readLog(t, e.cursorLog) != "" {
		t.Fatalf("a non-refusal must not fall back: kv %v, cursor %q", kv.setKeys, readLog(t, e.cursorLog))
	}
}

func TestAskCursorFailureAfterRefusalIsReturnedOnce(t *testing.T) {
	e := newAskEnv(t, grokRefuses, "echo 'cursor broke' >&2; exit 1")
	kv := newKV()
	out, err := ask(t, e, New(kv, (&clock{at: t0}).now), "")
	if err == nil || !strings.Contains(err.Error(), "cursor broke") || out != "" {
		t.Fatalf("%q %v", out, err)
	}
	if got := readLog(t, e.cursorLog); got != "-p\nhello\n--trust\n" {
		t.Fatalf("cursor should run exactly once, log %q", got)
	}
}

func TestAskRefusalNotSavedStillFallsBack(t *testing.T) {
	e := newAskEnv(t, grokRefuses, cursorOK)
	kv := newKV()
	kv.setErr = errors.New("read-only database")
	out, err := ask(t, e, New(kv, (&clock{at: t0}).now), "")
	if err != nil || out != "from cursor" {
		t.Fatalf("%q %v", out, err)
	}
	if len(kv.setKeys) != 1 {
		t.Fatalf("one save attempted, got %v", kv.setKeys)
	}
}

func TestNilTrackerNeverRefuses(t *testing.T) {
	var tr *Tracker
	if tr.Refused() {
		t.Fatal("a nil Tracker refused")
	}
	if Paths(nil, config.Config{}).Cursor {
		t.Fatal("Paths of a nil Tracker route to Cursor Agent")
	}
}

func TestPathsFollowTheRefusal(t *testing.T) {
	cfg := config.Config{ClaudePath: "/x/claude", GrokPath: "/x/grok"}
	tr := New(newKV(), (&clock{at: t0}).now)
	want := cfg.AgentPaths()
	if got := Paths(tr, cfg); got != want {
		t.Fatalf("not refused: %+v, want %+v", got, want)
	}
	if err := tr.RecordRefusal(); err != nil {
		t.Fatal(err)
	}
	want.Cursor = true
	if got := Paths(tr, cfg); got != want {
		t.Fatalf("refused: %+v, want %+v", got, want)
	}
}

func TestAskTool(t *testing.T) {
	e := newAskEnv(t, grokOK, cursorOK)
	claude := filepath.Join(t.TempDir(), "claude")
	writeScript(t, claude, `case "$1" in
--version) echo '2.0 (Claude Code)';;
-p) echo 'from claude';;
esac
`)
	cfg := config.Config{ClaudePath: claude, GrokPath: e.grok}
	refused := New(newKV(), (&clock{at: t0}).now)
	if err := refused.RecordRefusal(); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, tool string
		tr         *Tracker
		want       string
	}{
		{"grok, nil tracker", agents.Grok, nil, "from grok"},
		{"grok, not refused", agents.Grok, New(newKV(), (&clock{at: t0}).now), "from grok"},
		{"grok, refused", agents.Grok, refused, "from cursor"},
		{"claude, refused", agents.Claude, refused, "from claude"},
		{"claude, nil tracker", agents.Claude, nil, "from claude"},
	} {
		out, err := AskTool(context.Background(), c.tr, cfg, c.tool, "hello", 15*time.Second)
		if err != nil || out != c.want {
			t.Fatalf("%s: %q %v, want %q", c.name, out, err, c.want)
		}
	}
}

func TestAskToolWithoutTheToolSaysWhichIsMissing(t *testing.T) {
	newAskEnv(t, grokOK, cursorOK)
	missing := filepath.Join(t.TempDir(), "claude")
	_, err := AskTool(context.Background(), nil, config.Config{ClaudePath: missing}, agents.Claude, "hello", 15*time.Second)
	if err == nil || !strings.Contains(err.Error(), "finding claude") {
		t.Fatalf("err = %v", err)
	}
}
