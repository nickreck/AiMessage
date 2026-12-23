//go:build integration

package daemon

import (
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/config"
)

func TestSetupFinishSavesTheAudience(t *testing.T) {
	origExe := wireExe
	wireExe = func() (string, error) { return "/usr/bin/true", nil }
	t.Cleanup(func() { wireExe = origExe })
	h := newHarness(t)

	var st SetupStatus
	h.want(200, "GET", "/v1/setup", nil, &st)
	if st.Audience != "" {
		t.Fatalf("a fresh install has no audience yet: %q", st.Audience)
	}
	var cfg config.Config
	h.want(200, "POST", "/v1/setup/finish", SetupFinish{Tools: []string{"claude"}, Audience: "domain_expert"}, &cfg)
	if cfg.Audience != config.AudienceDomainExpert {
		t.Fatalf("finish audience: %q", cfg.Audience)
	}
	h.want(200, "GET", "/v1/settings", nil, &cfg)
	if cfg.Audience != config.AudienceDomainExpert {
		t.Fatalf("saved audience: %q", cfg.Audience)
	}
	h.want(200, "GET", "/v1/setup", nil, &st)
	if st.Audience != config.AudienceDomainExpert {
		t.Fatalf("status audience: %q", st.Audience)
	}
	// Empty leaves it alone; an unknown value is refused and changes nothing.
	h.want(200, "POST", "/v1/setup/finish", SetupFinish{Tools: []string{"claude"}}, &cfg)
	if cfg.Audience != config.AudienceDomainExpert {
		t.Fatalf("empty audience changed it: %q", cfg.Audience)
	}
	h.want(400, "POST", "/v1/setup/finish", SetupFinish{Tools: []string{"claude"}, Audience: "boss"}, nil)
	h.want(200, "POST", "/v1/setup/finish", SetupFinish{Tools: []string{"claude"}, Audience: "engineer"}, &cfg)
	if cfg.Audience != config.AudienceEngineer {
		t.Fatalf("back to engineer: %q", cfg.Audience)
	}
	// Settings take it like any other key, and refuse other values.
	h.want(200, "POST", "/v1/settings", SettingRequest{Key: "audience", Value: "domain_expert"}, &cfg)
	if cfg.Audience != config.AudienceDomainExpert {
		t.Fatalf("settings audience: %q", cfg.Audience)
	}
	h.want(400, "POST", "/v1/settings", SettingRequest{Key: "audience", Value: "boss"}, nil)
}

// The settings document carries key_style and only the overrides; resetting a binding to the
// preset's removes the override.
func TestSettingsKeyStyleAndOverrides(t *testing.T) {
	h := newHarness(t)
	// A fresh struct for every reply: decoding into a used one would merge the keymaps.
	set := func(key, value string) config.Config {
		var cfg config.Config
		h.want(200, "POST", "/v1/settings", SettingRequest{Key: key, Value: value}, &cfg)
		return cfg
	}
	var cfg config.Config
	h.want(200, "GET", "/v1/settings", nil, &cfg)
	if cfg.KeyStyle != "" || len(cfg.Keymap) != 0 {
		t.Fatalf("fresh settings: key_style %q keymap %v", cfg.KeyStyle, cfg.Keymap)
	}
	if cfg = set("keymap.close", `["x"]`); len(cfg.Keymap) != 1 || cfg.EffectiveKeymap()["close"][0] != "x" {
		t.Fatalf("override: %v", cfg.Keymap)
	}
	if cfg = set("keymap.close", `["dd"]`); len(cfg.Keymap) != 0 {
		t.Fatalf("reset to the preset left %v", cfg.Keymap)
	}
	if cfg = set("key_style", "classic"); cfg.KeyStyle != config.KeyStyleClassic || cfg.EffectiveKeymap()["close"][0] != "x" {
		t.Fatalf("classic: %q %v", cfg.KeyStyle, cfg.EffectiveKeymap()["close"])
	}
	h.want(400, "POST", "/v1/settings", SettingRequest{Key: "key_style", Value: "emacs"}, nil)
}

// The manager is told who the owner is, from the audience in force when it launches.
func TestManagerPromptFollowsTheAudience(t *testing.T) {
	for _, c := range []struct{ audience, want, not string }{
		{"", "Who the owner is: an engineer", "Who the owner is: a domain expert"},
		{"domain_expert", "Who the owner is: a domain expert", "Who the owner is: an engineer"},
	} {
		t.Run("audience="+c.audience, func(t *testing.T) {
			w := newWorkHarness(t)
			if c.audience != "" {
				w.want(200, "POST", "/v1/settings", SettingRequest{Key: "audience", Value: c.audience}, nil)
			}
			w.createWork()
			argv := w.waitRoLaunches(1)[0]
			if !strings.Contains(argv, c.want) || strings.Contains(argv, c.not) {
				t.Fatalf("manager prompt: want %q, not %q", c.want, c.not)
			}
		})
	}
}
