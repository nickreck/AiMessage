package agents

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

const cursorModelsOut = "Available models\n\nauto - Auto (default)\ncomposer-2.5 - Composer 2.5\nclaude-opus-5-thinking-high - Claude Opus 5 1M Thinking\ncursor-grok-4.5-high - Grok 4.5\n"

// cursorEnv puts a fake cursor-agent and a fake Grok Build in a temp dir and
// returns their paths. cursor-agent prints cursorModelsOut for `models`.
func cursorEnv(t *testing.T) (grok, cursor string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("PATH", t.TempDir())
	t.Setenv("GUILD_GROK_BIN", "")
	t.Setenv("GUILD_CLAUDE_BIN", "")
	ForgetCached()
	t.Cleanup(ForgetCached)
	grok = fakeGrokCLI(t, dir, "grok", "  * grok-4.7 (default)\\n")
	cursor = filepath.Join(dir, "cursor-agent")
	script := "#!/bin/sh\n[ \"$1\" = models ] && printf '%s' '" + cursorModelsOut + "'\n"
	if err := os.WriteFile(cursor, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GUILD_CURSOR_BIN", cursor)
	return grok, cursor
}

func TestCursorModelsParsesIDDashName(t *testing.T) {
	_, cursor := cursorEnv(t)
	got, err := CursorModels(cursor)
	if err != nil {
		t.Fatal(err)
	}
	want := []Model{
		{ID: "auto", Name: "Auto", Tool: Grok, Default: true, Source: "cursor-agent"},
		{ID: "composer-2.5", Name: "Composer 2.5", Tool: Grok, Source: "cursor-agent"},
		{ID: "claude-opus-5-thinking-high", Name: "Claude Opus 5 1M Thinking", Tool: Grok, Source: "cursor-agent"},
		{ID: "cursor-grok-4.5-high", Name: "Grok 4.5", Tool: Grok, Source: "cursor-agent"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
}

func TestCursorModelsCacheIsForgotten(t *testing.T) {
	grok, cursor := cursorEnv(t)
	if len(CursorModelList(grok)) != 4 {
		t.Fatal("no models listed")
	}
	if err := os.WriteFile(cursor, []byte("#!/bin/sh\necho 'x - X'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if len(CursorModelList(grok)) != 4 {
		t.Fatal("the list should come from the cache")
	}
	ForgetModels()
	if got := CursorModelList(grok); len(got) != 1 || got[0].ID != "x" {
		t.Fatalf("ForgetModels kept the cursor list: %+v", got)
	}
	if err := os.WriteFile(cursor, []byte("#!/bin/sh\necho 'y - Y'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	ForgetCached()
	if got := CursorModelList(grok); len(got) != 1 || got[0].ID != "y" {
		t.Fatalf("ForgetCached kept the cursor list: %+v", got)
	}
}

func TestCursorArgv(t *testing.T) {
	cur := Launch{Bin: "/c", CLI: CursorBin, Model: "composer-2.5", WorkDir: "/w", Prompt: "hi",
		SessionID: "s1", Resume: true, RulesFile: "r", NoMemory: true, Effort: "high", Extra: []string{"--x"}}
	chat, err := ChatCommand(Grok, cur)
	if err != nil || !reflect.DeepEqual(chat, []string{"/c", "acp"}) {
		t.Fatalf("chat %v %v", chat, err)
	}
	term, err := Command(Grok, cur)
	if err != nil || !reflect.DeepEqual(term, []string{"/c", "--model", "composer-2.5", "--resume", "s1", "hi"}) {
		t.Fatalf("terminal %v %v", term, err)
	}
	cur.Resume = false
	term, _ = Command(Grok, cur)
	if !reflect.DeepEqual(term, []string{"/c", "--model", "composer-2.5", "hi"}) {
		t.Fatalf("fresh terminal %v", term)
	}
	print, err := PrintCommand(Info{Tool: Grok, Path: "/c", CLI: CursorBin}, "composer-2.5", "q")
	if err != nil || !reflect.DeepEqual(print, []string{"/c", "-p", "q", "--trust", "--model", "composer-2.5"}) {
		t.Fatalf("print %v %v", print, err)
	}
	print, _ = PrintCommand(Info{Tool: Grok, Path: "/c", CLI: CursorBin}, "", "q")
	if !reflect.DeepEqual(print, []string{"/c", "-p", "q", "--trust"}) {
		t.Fatalf("print without model %v", print)
	}
}

func TestGrokBuildArgvUnchanged(t *testing.T) {
	l := Launch{Bin: "/g", Model: "m", Effort: "low", Prompt: "p"}
	chat, _ := ChatCommand(Grok, l)
	if !reflect.DeepEqual(chat, []string{"/g", "agent", "--model", "m", "--reasoning-effort", "low", "stdio"}) {
		t.Fatalf("chat %v", chat)
	}
	term, _ := Command(Grok, l)
	if !reflect.DeepEqual(term, []string{"/g", "--model", "m", "--reasoning-effort", "low", "--trust", "p"}) {
		t.Fatalf("terminal %v", term)
	}
	g, _ := PrintCommand(Info{Tool: Grok, Path: "/g"}, "m", "q")
	if !reflect.DeepEqual(g, []string{"/g", "-p", "q", "--model", "m"}) {
		t.Fatalf("print %v", g)
	}
	c, _ := PrintCommand(Info{Tool: Claude, Path: "/c"}, "m", "q")
	if !reflect.DeepEqual(c, []string{"/c", "-p", "q", "--output-format", "text", "--model", "m"}) {
		t.Fatalf("claude print %v", c)
	}
	if _, err := PrintCommand(Info{Tool: "gpt", Path: "/x"}, "", "q"); err == nil {
		t.Fatal("unknown tool accepted")
	}
}

func TestGrokCLIForAndCursorFallback(t *testing.T) {
	grok, cursor := cursorEnv(t)

	info, err := GrokCLIFor(grok, true)
	if err != nil || info.CLI != CursorBin || info.Path != cursor || info.Tool != Grok {
		t.Fatalf("distinct cursor: %+v %v", info, err)
	}
	if info, err = GrokCLIFor(grok, false); err != nil || info.CLI != "" || info.Path != grok {
		t.Fatalf("cursor=false: %+v %v", info, err)
	}

	link := filepath.Join(t.TempDir(), "cursor-agent")
	if err := os.Symlink(grok, link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GUILD_CURSOR_BIN", link)
	if got := CursorFallback(grok); got != "" {
		t.Fatalf("symlink to Grok Build is not a fallback: %q", got)
	}
	if info, err = GrokCLIFor(grok, true); err != nil || info.CLI != "" || info.Path != grok {
		t.Fatalf("same program: %+v %v", info, err)
	}
	if CursorModelList(grok) != nil {
		t.Fatal("no fallback, no cursor models")
	}

	t.Setenv("GUILD_CURSOR_BIN", filepath.Join(t.TempDir(), "missing"))
	if got := CursorFallback(grok); got != "" {
		t.Fatalf("missing cursor-agent: %q", got)
	}
	if info, err = GrokCLIFor(grok, true); err != nil || info.CLI != "" {
		t.Fatalf("missing cursor: %+v %v", info, err)
	}
	if got := CursorFallback(filepath.Join(t.TempDir(), "nope")); got != "" {
		t.Fatalf("no Grok Build: %q", got)
	}
}

func TestOwnerOfRoutesCursorModelsOnlyWhileRefused(t *testing.T) {
	grok, _ := cursorEnv(t)
	if got := OwnerOf(Paths{Grok: grok, Cursor: true}, "composer-2.5"); got != Grok {
		t.Fatalf("refused: %q", got)
	}
	if got := OwnerOf(Paths{Grok: grok}, "composer-2.5"); got != "" {
		t.Fatalf("not refused: %q", got)
	}
	if got := OwnerOf(Paths{Grok: grok, Cursor: true}, "grok-4.7"); got != "" {
		t.Fatalf("Grok Build's models are not listed while refused: %q", got)
	}
}

func TestGrokRefused(t *testing.T) {
	for text, want := range map[string]bool{
		"Invalid params: Permission Denied: Grok Build isn't available for this account yet.": true,
		"Grok Build isn’t available for this account":                                         true,
		"GROK BUILD ISN'T AVAILABLE FOR THIS ACCOUNT":                                         true,
		"permission denied: grok build":                                                       true,
		"rate limited":                                                                        false,
		"Permission denied: cannot write /tmp/x":                                              false,
		"":                                                                                    false,
	} {
		if got := GrokRefused(text); got != want {
			t.Errorf("GrokRefused(%q) = %v", text, got)
		}
	}
}
