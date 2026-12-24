package daemon

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/skills"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/store/storetest"
)

// settingsHandlerCase is one request of a handler that changes the settings.
type settingsHandlerCase struct {
	name    string
	handler func(*Server) http.HandlerFunc
	path    map[string]string
	body    any
}

// settingsFixture isolates the files a settings handler may touch and returns settings every case
// accepts: a repo "app", a skill "s1" without a plugin and a scheme "mine" of the owner's.
func settingsFixture(t *testing.T) (config.Config, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GUILD_HOME", home)
	t.Setenv("GUILD_EMBEDDER", "hash")
	origExe := wireExe
	wireExe = func() (string, error) { return "/usr/bin/true", nil }
	t.Cleanup(func() { wireExe = origExe })

	repo := filepath.Join(home, "app")
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	cfg := config.Default()
	cfg.Schemes = config.MergeBuiltinSchemes(nil)
	mine := cfg.Schemes[len(cfg.Schemes)-1]
	mine.Name, mine.Builtin = "mine", false
	cfg.Schemes = append(cfg.Schemes, mine)
	cfg.Repos = []config.Repo{{Name: "app", Path: repo}}
	s1 := config.Skill{ID: "s1", Name: "S1"}
	s1.Normalize()
	cfg.Skills = []config.Skill{s1}
	return cfg, home
}

// settingsHandlerCases is every handler that saves the settings, with a request each accepts.
func settingsHandlerCases(t *testing.T, cfg config.Config, home string) []settingsHandlerCase {
	src := filepath.Join(home, "skill-src")
	if err := os.MkdirAll(src, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "SKILL.md"), []byte("---\ndescription: d\n---\nhello\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	newRepo := filepath.Join(home, "other")
	if out, err := exec.Command("git", "init", "-q", newRepo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	mine := cfg.Schemes[len(cfg.Schemes)-1]
	return []settingsHandlerCase{
		{name: "setSetting", handler: func(s *Server) http.HandlerFunc { return s.setSetting }, body: SettingRequest{Key: "model", Value: "opus"}},
		{name: "saveScheme", handler: func(s *Server) http.HandlerFunc { return s.saveScheme }, body: mine},
		{name: "deleteScheme", handler: func(s *Server) http.HandlerFunc { return s.deleteScheme }, path: map[string]string{"name": "mine"}},
		{name: "useScheme", handler: func(s *Server) http.HandlerFunc { return s.useScheme }, body: map[string]string{"name": "mine"}},
		{name: "addRepo", handler: func(s *Server) http.HandlerFunc { return s.addRepo }, body: RepoAddRequest{Path: newRepo}},
		{name: "patchRepo", handler: func(s *Server) http.HandlerFunc { return s.patchRepo }, path: map[string]string{"name": "app"}, body: RepoPatchRequest{Title: "App"}},
		{name: "setRepoDeploy", handler: func(s *Server) http.HandlerFunc { return s.setRepoDeploy }, path: map[string]string{"name": "app"}, body: RepoDeployRequest{Workflow: "deploy.yml"}},
		{name: "removeRepo", handler: func(s *Server) http.HandlerFunc { return s.removeRepo }, path: map[string]string{"name": "app"}},
		{name: "setActiveRepo", handler: func(s *Server) http.HandlerFunc { return s.setActiveRepo }, body: ActiveRepoRequest{Name: "app"}},
		{name: "setDefaultModel", handler: func(s *Server) http.HandlerFunc { return s.setDefaultModel }, body: DefaultModelRequest{Model: "opus"}},
		{name: "setTool", handler: func(s *Server) http.HandlerFunc { return s.setTool }, path: map[string]string{"tool": "claude"}, body: ToolSetRequest{Field: "args", Value: "--verbose"}},
		{name: "removeTool", handler: func(s *Server) http.HandlerFunc { return s.removeTool }, path: map[string]string{"tool": "grok"}},
		{name: "setupFinish", handler: func(s *Server) http.HandlerFunc { return s.setupFinish }, body: SetupFinish{Tools: []string{"claude"}}},
		{name: "saveRouting", handler: func(s *Server) http.HandlerFunc { return s.saveRouting }, body: RoutingSaveRequest{Reset: []string{"sensitive_paths"}}},
		{name: "createSkill", handler: func(s *Server) http.HandlerFunc { return s.createSkill }, body: config.Skill{ID: "s2", Name: "S2"}},
		{name: "patchSkill", handler: func(s *Server) http.HandlerFunc { return s.patchSkill }, path: map[string]string{"id": "s1"}, body: map[string]string{"name": "Renamed"}},
		{name: "deleteSkill", handler: func(s *Server) http.HandlerFunc { return s.deleteSkill }, path: map[string]string{"id": "s1"}},
		{name: "importSkill", handler: func(s *Server) http.HandlerFunc { return s.importSkill }, body: SkillImportRequest{Path: src, ID: "s3"}},
		{name: "putSkillDoc", handler: func(s *Server) http.HandlerFunc { return s.putSkillDoc }, path: map[string]string{"id": "s1", "name": "intro"}, body: SkillDocWrite{Markdown: "hello"}},
	}
}

// serveSettings answers one request of c and returns the recorder.
func serveSettings(t *testing.T, s *Server, c settingsHandlerCase) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	if c.body != nil {
		if err := json.NewEncoder(&body).Encode(c.body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(http.MethodPost, "/", &body)
	for k, v := range c.path {
		req.SetPathValue(k, v)
	}
	rec := httptest.NewRecorder()
	c.handler(s)(rec, req)
	return rec
}

// A handler that changes the settings answers 500 when they cannot be loaded, and never saves:
// the defaults a failed load leaves would otherwise replace the owner's settings.
func TestSettingsHandlersNeverSaveOverAFailedLoad(t *testing.T) {
	cfg, home := settingsFixture(t)
	for _, c := range settingsHandlerCases(t, cfg, home) {
		t.Run(c.name, func(t *testing.T) {
			m := storetest.New()
			m.LoadConfigFunc = func() (config.Config, error) { return config.Config{}, errors.New("disk on fire") }
			m.SaveConfigFunc = func(config.Config) error {
				t.Fatal("saved the settings after a failed load")
				return nil
			}
			rec := serveSettings(t, &Server{store: m}, c)
			if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "disk on fire") {
				t.Fatalf("got %d %s, want 500 with the load error", rec.Code, rec.Body)
			}
		})
	}
}

// A handler that changes the settings answers 500 when they cannot be saved.
func TestSettingsHandlersAnswer500WhenTheSaveFails(t *testing.T) {
	cfg, home := settingsFixture(t)
	for _, c := range settingsHandlerCases(t, cfg, home) {
		t.Run(c.name, func(t *testing.T) {
			m := storetest.New()
			m.LoadConfigFunc = func() (config.Config, error) { return cfg, nil }
			m.SaveConfigFunc = func(config.Config) error { return errors.New("disk full") }
			rec := serveSettings(t, &Server{store: m}, c)
			if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "saving settings: disk full") {
				t.Fatalf("got %d %s, want 500 with the save error", rec.Code, rec.Body)
			}
			if n := len(m.Calls("SaveConfig")); n != 1 {
				t.Fatalf("SaveConfig called %d times, want 1", n)
			}
		})
	}
	if _, err := os.Stat(skills.SkillDir("s3")); !os.IsNotExist(err) {
		t.Fatalf("the files of an import whose save failed stayed: %v", err)
	}
}

// A change the handler refuses keeps its status and saves nothing.
func TestSettingsUpdateRefusedKeepsItsStatus(t *testing.T) {
	cfg, _ := settingsFixture(t)
	m := storetest.New()
	m.LoadConfigFunc = func() (config.Config, error) { return cfg, nil }
	m.SaveConfigFunc = func(config.Config) error {
		t.Fatal("saved a refused change")
		return nil
	}
	s := &Server{store: m}
	for _, c := range []struct {
		settingsHandlerCase
		want int
	}{
		{settingsHandlerCase{name: "unknown repo", handler: func(s *Server) http.HandlerFunc { return s.patchRepo }, path: map[string]string{"name": "nope"}, body: RepoPatchRequest{Title: "x"}}, http.StatusNotFound},
		{settingsHandlerCase{name: "duplicate skill", handler: func(s *Server) http.HandlerFunc { return s.createSkill }, body: config.Skill{ID: "s1", Name: "S1"}}, http.StatusConflict},
		{settingsHandlerCase{name: "unknown setting", handler: func(s *Server) http.HandlerFunc { return s.setSetting }, body: SettingRequest{Key: "no_such_key", Value: "x"}}, http.StatusBadRequest},
	} {
		if rec := serveSettings(t, s, c.settingsHandlerCase); rec.Code != c.want {
			t.Fatalf("%s: got %d %s, want %d", c.name, rec.Code, rec.Body, c.want)
		}
	}
}

// A skill is not deleted when the open sessions that might use it cannot be listed.
func TestDeleteSkillRefusedWhenSessionsCannotBeListed(t *testing.T) {
	cfg, _ := settingsFixture(t)
	m := storetest.New()
	m.LoadConfigFunc = func() (config.Config, error) { return cfg, nil }
	m.ListSessionsFunc = func(bool) ([]store.Session, error) { return nil, errors.New("database is locked") }
	m.SaveConfigFunc = func(config.Config) error {
		t.Fatal("deleted a skill without knowing whether a session uses it")
		return nil
	}
	c := settingsHandlerCase{handler: func(s *Server) http.HandlerFunc { return s.deleteSkill }, path: map[string]string{"id": "s1"}}
	if rec := serveSettings(t, &Server{store: m}, c); rec.Code != http.StatusInternalServerError {
		t.Fatalf("got %d %s, want 500", rec.Code, rec.Body)
	}
}

// Making a session's model the default saves nothing when the settings cannot be loaded, and
// saves the model when they can.
func TestRememberDefaultModel(t *testing.T) {
	m := storetest.New()
	m.LoadConfigFunc = func() (config.Config, error) { return config.Config{}, errors.New("disk on fire") }
	m.SaveConfigFunc = func(config.Config) error {
		t.Fatal("saved the settings after a failed load")
		return nil
	}
	s := &Server{store: m}
	s.rememberDefaultModel("opus")

	var saved config.Config
	m.LoadConfigFunc = func() (config.Config, error) { return config.Default(), nil }
	m.SaveConfigFunc = func(c config.Config) error { saved = c; return nil }
	s.rememberDefaultModel("opus")
	if saved.Model != "opus" {
		t.Fatalf("saved model %q, want opus", saved.Model)
	}
}

// Two updates of the settings at once both land: the second loads only after the first saved.
func TestUpdateConfigSerializesUpdates(t *testing.T) {
	var mu sync.Mutex
	stored := config.Default()
	loads := make(chan struct{}, 2)
	m := storetest.New()
	m.LoadConfigFunc = func() (config.Config, error) {
		loads <- struct{}{}
		mu.Lock()
		defer mu.Unlock()
		c := stored
		c.Repos = append([]config.Repo(nil), stored.Repos...)
		return c, nil
	}
	m.SaveConfigFunc = func(c config.Config) error {
		mu.Lock()
		defer mu.Unlock()
		stored = c
		return nil
	}
	s := &Server{store: m}

	inFirst := make(chan struct{})
	firstDone := make(chan error, 1)
	go func() {
		_, err := s.updateConfig(func(c *config.Config) error {
			close(inFirst)
			<-loads // this update's own load
			// While this update holds the settings, the second must not load them.
			select {
			case <-loads:
				t.Error("the second update loaded while the first was changing the settings")
			case <-time.After(200 * time.Millisecond):
			}
			c.Repos = append(c.Repos, config.Repo{Name: "first", Path: "/first"})
			return nil
		})
		firstDone <- err
	}()
	<-inFirst
	if _, err := s.updateConfig(func(c *config.Config) error {
		c.Repos = append(c.Repos, config.Repo{Name: "second", Path: "/second"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := <-firstDone; err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	var names []string
	for _, r := range stored.Repos {
		names = append(names, r.Name)
	}
	if strings.Join(names, ",") != "first,second" {
		t.Fatalf("stored repos %v, want first then second", names)
	}
}

// Adding a repo by URL answers 500 when the settings cannot be read, before anything is cloned.
func TestAddRepoClonesNothingWhenTheSettingsCannotBeRead(t *testing.T) {
	cfg, home := settingsFixture(t)
	m := storetest.New()
	m.LoadConfigFunc = func() (config.Config, error) { return config.Config{}, errors.New("disk on fire") }
	m.SaveConfigFunc = func(config.Config) error {
		t.Fatal("saved the settings after a failed load")
		return nil
	}
	c := settingsHandlerCase{handler: func(s *Server) http.HandlerFunc { return s.addRepo }, body: RepoAddRequest{URL: cfg.Repos[0].Path, Name: "cloned"}}
	if rec := serveSettings(t, &Server{store: m}, c); rec.Code != http.StatusInternalServerError {
		t.Fatalf("got %d %s, want 500", rec.Code, rec.Body)
	}
	if _, err := os.Stat(filepath.Join(home, "src", "cloned")); !os.IsNotExist(err) {
		t.Fatalf("the repo was cloned before the 500: %v", err)
	}
}

// A path another add listed while this one was cloning is answered from that entry, not added twice.
func TestAddRepoDoesNotListAPathTwice(t *testing.T) {
	cfg, home := settingsFixture(t)
	path := filepath.Join(home, "other")
	if out, err := exec.Command("git", "init", "-q", path).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	listed := cfg
	listed.Repos = append(append([]config.Repo(nil), cfg.Repos...), config.Repo{Name: "theirs", Path: abs, Title: "Theirs"})
	loads := 0
	var saved *config.Config
	m := storetest.New()
	m.LoadConfigFunc = func() (config.Config, error) {
		loads++
		if loads == 1 { // the read before the clone; the other add saves after it
			return cfg, nil
		}
		return listed, nil
	}
	m.SaveConfigFunc = func(c config.Config) error { saved = &c; return nil }
	s := &Server{store: m}
	c := settingsHandlerCase{handler: func(s *Server) http.HandlerFunc { return s.addRepo }, body: RepoAddRequest{Path: path, Name: "mine"}}
	rec := serveSettings(t, s, c)
	var reply RepoAddReply
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil || rec.Code != http.StatusOK || reply.Name != "theirs" {
		t.Fatalf("got %d %s, want 200 with the entry already listed", rec.Code, rec.Body)
	}
	n := 0
	for _, r := range saved.Repos {
		if r.Path == abs {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("the path is listed %d times, want 1", n)
	}
}

// An invalid choice in the setup wizard answers 400 having changed nothing: memory is not wired
// and Claude's settings are not touched.
func TestSetupFinishInvalidChangesNothing(t *testing.T) {
	cfg, home := settingsFixture(t)
	m := storetest.New()
	m.LoadConfigFunc = func() (config.Config, error) { return cfg, nil }
	m.SaveConfigFunc = func(config.Config) error {
		t.Fatal("saved invalid settings")
		return nil
	}
	on := true
	c := settingsHandlerCase{handler: func(s *Server) http.HandlerFunc { return s.setupFinish },
		body: SetupFinish{Tools: []string{"claude"}, Memory: true, Chrome: &on, UsageMode: "bogus"}}
	if rec := serveSettings(t, &Server{store: m}, c); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "usage_mode") {
		t.Fatalf("got %d %s, want 400 for the usage mode", rec.Code, rec.Body)
	}
	for _, p := range []string{".claude", ".claude.json", ".grok"} {
		if _, err := os.Stat(filepath.Join(home, p)); !os.IsNotExist(err) {
			t.Fatalf("%s was written by a setup that was refused: %v", p, err)
		}
	}
}
