package setup

import (
	"bytes"
	"strings"
	"testing"

	"github.com/nickreck/aimessage/internal/agents"
	"github.com/nickreck/aimessage/internal/paths"
	"github.com/nickreck/aimessage/internal/store"
)

func run(t *testing.T, input string, opt Options) (string, []string) {
	t.Helper()
	t.Setenv("AIMESSAGE_HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir()) // no claude or grok anywhere
	agents.ForgetCached()         // a cached lookup from an earlier test would still find them
	t.Cleanup(agents.ForgetCached)
	t.Setenv("AIMESSAGE_CLAUDE_BIN", "")
	t.Setenv("AIMESSAGE_GROK_BIN", "")
	if err := paths.Ensure(); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(paths.DB())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var ran []string
	var out bytes.Buffer
	opt.In = strings.NewReader(input)
	opt.Out = &out
	opt.Tools = []string{"claude"}
	opt.Install = func(c string) error { ran = append(ran, c); return nil }
	if err := Run(st, opt); err != nil {
		t.Fatal(err)
	}
	return out.String(), ran
}

func TestSetupOffersToInstallMissingAgent(t *testing.T) {
	out, ran := run(t, "\n\n", Options{})
	if !strings.Contains(out, "claude is not installed. Install it now") {
		t.Fatalf("no offer: %s", out)
	}
	if len(ran) != 1 || !strings.Contains(ran[0], "claude.ai/install.sh") {
		t.Fatalf("installer not run on the default answer: %v", ran)
	}
}

func TestSetupInstallDeclined(t *testing.T) {
	_, ran := run(t, "n\n\n", Options{})
	if len(ran) != 0 {
		t.Fatalf("installed after no: %v", ran)
	}
}

func TestSetupYesInstallsWithoutAsking(t *testing.T) {
	_, ran := run(t, "", Options{Yes: true})
	if len(ran) != 1 {
		t.Fatalf("-y did not install: %v", ran)
	}
}

func TestPickModel(t *testing.T) {
	list := []agents.Model{{ID: "opus", Tool: agents.Claude}, {ID: "grok-4", Tool: agents.Grok}}
	for in, want := range map[string]string{"": "", "2": "grok-4", "1": "opus", "9": "", "sonnet": "sonnet"} {
		if got := pickModel(in, list); got != want {
			t.Errorf("pickModel(%q) = %q, want %q", in, got, want)
		}
	}
}
