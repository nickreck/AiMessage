package work

import (
	"strings"
	"testing"

	"github.com/nickreck/aimessage/internal/store"
)

func TestManagerPromptAudience(t *testing.T) {
	w := store.Work{Title: "T", Objective: "o", Autonomy: 5}
	const eng, dom = "# Who the owner is: an engineer", "# Who the owner is: a domain expert"
	for _, c := range []struct {
		name, prompt string
		want, not    string
	}{
		{"ManagerPrompt", ManagerPrompt(w, Resolve(5)), eng, dom},
		{"ManagerPromptWith", ManagerPromptWith(w, Resolve(5), nil), eng, dom},
		{"empty", ManagerPromptFor(w, Resolve(5), nil, ""), eng, dom},
		{"engineer", ManagerPromptFor(w, Resolve(5), nil, "engineer"), eng, dom},
		{"unknown", ManagerPromptFor(w, Resolve(5), nil, "boss"), eng, dom},
		{"domain_expert", ManagerPromptFor(w, Resolve(5), nil, "domain_expert"), dom, eng},
	} {
		if !strings.Contains(c.prompt, c.want) || strings.Contains(c.prompt, c.not) {
			t.Errorf("%s: want %q and not %q", c.name, c.want, c.not)
		}
		// The rest of the prompt is still there, in order: the audience follows "Investigate before
		// you ask" and the autonomy policy stays last.
		inv, aud, pol := strings.Index(c.prompt, "# Investigate before you ask"), strings.Index(c.prompt, c.want), strings.Index(c.prompt, "# Autonomy policy")
		if inv < 0 || aud < inv || pol < aud {
			t.Errorf("%s: sections out of order (%d %d %d)", c.name, inv, aud, pol)
		}
	}
	dp := ManagerPromptFor(w, Resolve(5), nil, "domain_expert")
	for _, s := range []string{"Ask them only business and domain questions", "Decide every technical matter yourself", "as information and not as a question"} {
		if !strings.Contains(dp, s) {
			t.Errorf("domain expert prompt lacks %q", s)
		}
	}
	ep := ManagerPromptFor(w, Resolve(5), nil, "engineer")
	for _, s := range []string{"architecture, data model, testing strategy, API and design trade-offs"} {
		if !strings.Contains(ep, s) {
			t.Errorf("engineer prompt lacks %q", s)
		}
	}
	// Skills still go just before the autonomy policy.
	sp := ManagerPromptFor(w, Resolve(5), []SkillInfo{{ID: "s1", Name: "Skill one"}}, "domain_expert")
	if i, j := strings.Index(sp, "# Skills"), strings.Index(sp, "# Autonomy policy"); i < 0 || j < i {
		t.Errorf("skills section missing or misplaced (%d %d)", i, j)
	}
}
