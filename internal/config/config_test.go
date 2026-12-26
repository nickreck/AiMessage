package config

import (
	"encoding/json"
	"math"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/nickreck/guild/cloudapi/ghauth"
)

func TestSetKey(t *testing.T) {
	c := Default()
	if err := SetKey(&c, "model", `"opus"`); err != nil {
		t.Fatal(err)
	}
	if c.Model != "opus" {
		t.Fatalf("model %q", c.Model)
	}
	if err := SetKey(&c, "tools", "claude, grok"); err != nil {
		t.Fatal(err)
	}
	if len(c.Tools) != 2 {
		t.Fatalf("tools %#v", c.Tools)
	}
	if err := SetKey(&c, "tool", `"nope"`); err == nil {
		t.Fatal("expected validation error")
	}
	if _, err := GetKey(c, "missing"); err == nil {
		t.Fatal("expected missing key")
	}
}

func TestSetKeyDeletesMapEntries(t *testing.T) {
	c := Default()
	for _, kv := range [][2]string{{"monthly_budget.claude", "50"}, {"monthly_budget.grok", "20"}, {"monthly_token_budget.claude", "1000"}} {
		if err := SetKey(&c, kv[0], kv[1]); err != nil {
			t.Fatal(err)
		}
	}
	if c.MonthlyBudget["claude"] != 50 || c.MonthlyTokenBudget["claude"] != 1000 {
		t.Fatalf("%+v %+v", c.MonthlyBudget, c.MonthlyTokenBudget)
	}
	for _, v := range []string{"", "null"} {
		c2 := c
		c2.MonthlyBudget = map[string]float64{"claude": 50, "grok": 20}
		if err := SetKey(&c2, "monthly_budget.claude", v); err != nil {
			t.Fatal(err)
		}
		if _, ok := c2.MonthlyBudget["claude"]; ok || c2.MonthlyBudget["grok"] != 20 {
			t.Fatalf("value %q did not clear claude: %+v", v, c2.MonthlyBudget)
		}
	}
	if err := SetKey(&c, "monthly_token_budget.claude", ""); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.MonthlyTokenBudget["claude"]; ok {
		t.Fatalf("%+v", c.MonthlyTokenBudget)
	}
}

func TestMergeBuiltinSchemes(t *testing.T) {
	names := func(l []Scheme) []string {
		var out []string
		for _, s := range l {
			out = append(out, s.Name)
		}
		return out
	}
	builtin := BuiltinSchemes()
	want := names(builtin)

	t.Run("old list gains new built-ins", func(t *testing.T) {
		got := MergeBuiltinSchemes(builtin[:3])
		if strings.Join(names(got), ",") != strings.Join(want, ",") {
			t.Fatalf("%v", names(got))
		}
	})
	t.Run("outdated built-in is replaced", func(t *testing.T) {
		old := []Scheme{{Name: "night", Builtin: true, Background: "#000000"}}
		got := MergeBuiltinSchemes(old)
		for _, s := range got {
			if s.Name == "night" && s.Background != "#16181D" {
				t.Fatalf("night not refreshed: %+v", s)
			}
		}
	})
	t.Run("custom kept after built-ins", func(t *testing.T) {
		got := MergeBuiltinSchemes([]Scheme{{Name: "zed"}, {Name: "alpha"}})
		n := names(got)
		if len(n) != len(want)+2 || n[len(n)-2] != "zed" || n[len(n)-1] != "alpha" {
			t.Fatalf("%v", n)
		}
	})
	t.Run("custom with built-in name kept not duplicated", func(t *testing.T) {
		got := MergeBuiltinSchemes([]Scheme{{Name: "nordic", Background: "#123456"}})
		count := 0
		for _, s := range got {
			if s.Name == "nordic" {
				count++
				if s.Builtin || s.Background != "#123456" {
					t.Fatalf("%+v", s)
				}
			}
		}
		if count != 1 || len(got) != len(want) {
			t.Fatalf("%v", names(got))
		}
	})
}

func TestRepoTitleValidation(t *testing.T) {
	if got, err := CleanRepoTitle("  Shop front  "); err != nil || got != "Shop front" {
		t.Fatalf("%q %v", got, err)
	}
	if got, err := CleanRepoTitle("   "); err != nil || got != "" {
		t.Fatalf("blank clears: %q %v", got, err)
	}
	if _, err := CleanRepoTitle(strings.Repeat("é", 60)); err != nil {
		t.Fatalf("60 characters is allowed: %v", err)
	}
	if _, err := CleanRepoTitle(strings.Repeat("é", 61)); err == nil {
		t.Fatal("61 characters must fail")
	}
	c := Default()
	c.Repos = []Repo{{Name: "a", Path: "/a", Title: " Alpha "}}
	if err := Validate(&c); err != nil || c.Repos[0].Title != "Alpha" {
		t.Fatalf("%v %+v", err, c.Repos)
	}
	c.Repos[0].Title = strings.Repeat("x", 61)
	if err := Validate(&c); err == nil {
		t.Fatal("long title must fail validation")
	}
}

func TestRepoTitleRoundTrip(t *testing.T) {
	b, err := json.Marshal(Repo{Name: "a", Path: "/a", Title: "Alpha"})
	if err != nil || !strings.Contains(string(b), `"title":"Alpha"`) {
		t.Fatalf("%s %v", b, err)
	}
	var back Repo
	if err := json.Unmarshal(b, &back); err != nil || back.Title != "Alpha" {
		t.Fatalf("%+v %v", back, err)
	}
	b, _ = json.Marshal(Repo{Name: "a", Path: "/a"})
	if strings.Contains(string(b), "title") {
		t.Fatalf("empty title is omitted: %s", b)
	}
}

func TestDeployWorkflowValidation(t *testing.T) {
	if got, err := CleanDeployWorkflow("  cloud-deploy.yml  "); err != nil || got != "cloud-deploy.yml" {
		t.Fatalf("%q %v", got, err)
	}
	if got, err := CleanDeployWorkflow("   "); err != nil || got != "" {
		t.Fatalf("blank clears: %q %v", got, err)
	}
	if _, err := CleanDeployWorkflow(strings.Repeat("é", MaxDeployWorkflow)); err != nil {
		t.Fatalf("%d characters is allowed: %v", MaxDeployWorkflow, err)
	}
	if _, err := CleanDeployWorkflow(strings.Repeat("é", MaxDeployWorkflow+1)); err == nil {
		t.Fatalf("%d characters must fail", MaxDeployWorkflow+1)
	}
	c := Default()
	c.Repos = []Repo{{Name: "a", Path: "/a", DeployWorkflow: " Deploy to production "}}
	if err := Validate(&c); err != nil || c.Repos[0].DeployWorkflow != "Deploy to production" {
		t.Fatalf("%v %+v", err, c.Repos)
	}
	c.Repos[0].DeployWorkflow = strings.Repeat("x", MaxDeployWorkflow+1)
	if err := Validate(&c); err == nil || !strings.Contains(err.Error(), "repos[0].deploy_workflow") {
		t.Fatalf("a long deploy workflow must fail validation: %v", err)
	}
}

// A repo saved before deploy workflows existed loads without one, and a repo without one saves
// without the key.
func TestDeployWorkflowRoundTrip(t *testing.T) {
	c := Default()
	if err := json.Unmarshal([]byte(`{"repos":[{"name":"a","path":"/a","title":"Alpha"}]}`), &c); err != nil {
		t.Fatal(err)
	}
	if err := Validate(&c); err != nil || len(c.Repos) != 1 || c.Repos[0].DeployWorkflow != "" || c.Repos[0].Title != "Alpha" {
		t.Fatalf("%v %+v", err, c.Repos)
	}
	if b, _ := json.Marshal(c.Repos[0]); strings.Contains(string(b), "deploy_workflow") {
		t.Fatalf("an empty deploy workflow is omitted: %s", b)
	}
	b, _ := json.Marshal(Repo{Name: "a", Path: "/a", DeployWorkflow: "cloud-deploy.yml"})
	var back Repo
	if err := json.Unmarshal(b, &back); err != nil || back.DeployWorkflow != "cloud-deploy.yml" || !strings.Contains(string(b), `"deploy_workflow":"cloud-deploy.yml"`) {
		t.Fatalf("%s %+v %v", b, back, err)
	}
}

// A config saved while remote access existed still loads, validates and saves: its remote_ keys
// are dropped, and SetKey no longer knows them.
func TestStoredRemoteAccessKeysAreIgnored(t *testing.T) {
	stored := `{"model":"opus","remote_enabled":true,"remote_port":7787,"remote_github_logins":["octocat"]}`
	c := Default()
	if err := json.Unmarshal([]byte(stored), &c); err != nil {
		t.Fatal(err)
	}
	if c.Model != "opus" {
		t.Fatalf("model %q, want opus", c.Model)
	}
	if err := Validate(&c); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "remote_") {
		t.Fatalf("saved config still has remote keys: %s", raw)
	}
	if err := SetKey(&c, "remote_enabled", "true"); err == nil {
		t.Fatal("remote_enabled is still a setting")
	}
}

// A config saved while the cloud address was a setting still loads, validates and saves: its
// cloud_url is dropped, SetKey no longer knows it, and the address stays the one built in.
func TestStoredCloudURLIsIgnored(t *testing.T) {
	stored := `{"model":"opus","cloud_url":"https://evil.example"}`
	c := Default()
	if err := json.Unmarshal([]byte(stored), &c); err != nil {
		t.Fatal(err)
	}
	if c.Model != "opus" {
		t.Fatalf("model %q, want opus", c.Model)
	}
	if err := Validate(&c); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "cloud_url") || strings.Contains(string(raw), "evil.example") {
		t.Fatalf("saved config still has the cloud address: %s", raw)
	}
	if err := SetKey(&c, "cloud_url", "https://evil.example"); err == nil {
		t.Fatal("cloud_url is still a setting")
	}
	if got := CloudURL(); got != "https://gpcloud.dev" {
		t.Errorf("a stored cloud_url changed the address to %q", got)
	}
}

func TestCloudDefaults(t *testing.T) {
	c := Default()
	if c.CloudGitHubClientID != DefaultCloudGitHubClientID || c.CloudClientID() != DefaultCloudGitHubClientID {
		t.Errorf("client id %q / %q", c.CloudGitHubClientID, c.CloudClientID())
	}
	if c.CloudRepos == nil || len(c.CloudRepos) != 0 {
		t.Errorf("cloud_repos %v, want an empty list", c.CloudRepos)
	}
	// A config that clears the id (or predates it) still signs in with the Guild App.
	if (Config{}).CloudClientID() != DefaultCloudGitHubClientID {
		t.Error("an empty client id has no default")
	}
}

func TestCloudSyncsOnlyTheReposSwitchedOn(t *testing.T) {
	if (Config{}).CloudSyncs("app") {
		t.Error("a repo syncs with no cloud_repos")
	}
	c := Config{CloudRepos: []string{"app", "site"}}
	if !c.CloudSyncs("app") || !c.CloudSyncs("site") || c.CloudSyncs("other") || c.CloudSyncs("") {
		t.Errorf("syncs app %v, site %v, other %v, empty %v", c.CloudSyncs("app"), c.CloudSyncs("site"), c.CloudSyncs("other"), c.CloudSyncs(""))
	}
}

func TestCloudSettingsValidate(t *testing.T) {
	c := Default()
	if err := SetKey(&c, "cloud_repos", "app, site"); err != nil || len(c.CloudRepos) != 2 || c.CloudRepos[1] != "site" {
		t.Fatalf("cloud_repos %v %v", c.CloudRepos, err)
	}
	for key, bad := range map[string]string{
		"cloud_repos":            `["app","app"]`,
		"cloud_github_client_id": "Iv23 li",
	} {
		before := c
		if err := SetKey(&c, key, bad); err == nil {
			t.Errorf("%s = %q was accepted", key, bad)
		}
		if c.CloudGitHubClientID != before.CloudGitHubClientID || len(c.CloudRepos) != len(before.CloudRepos) {
			t.Errorf("a refused %s changed the config", key)
		}
	}
	empty := Default()
	empty.CloudRepos = []string{" "}
	if err := Validate(&empty); err == nil {
		t.Error("an empty repo name was accepted")
	}
	long := Default()
	long.CloudGitHubClientID = strings.Repeat("a", 101)
	if err := Validate(&long); err == nil {
		t.Error("a 101 character client id was accepted")
	}
}

func TestCloudSettingsRoundTrip(t *testing.T) {
	c := Default()
	c.CloudRepos = []string{"app"}
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"cloud_github_client_id":"` + DefaultCloudGitHubClientID + `"`, `"cloud_repos":["app"]`} {
		if !strings.Contains(string(raw), key) {
			t.Errorf("saved config lacks %s", key)
		}
	}
	back := Default()
	if err := json.Unmarshal(raw, &back); err != nil || len(back.CloudRepos) != 1 || back.CloudRepos[0] != "app" {
		t.Fatalf("round trip %+v %v", back.CloudRepos, err)
	}
}

// A build that is not stamped talks to Guild's cloud, and the address is only the https host, so
// the sign-in token goes to that host and nowhere else.
func TestBuiltInCloudAddress(t *testing.T) {
	got := CloudURL()
	if got != "https://gpcloud.dev" {
		t.Errorf("CloudURL() = %q in an unstamped build, want https://gpcloud.dev", got)
	}
	u, err := url.Parse(got)
	if err != nil {
		t.Fatal(err)
	}
	if u.Scheme != "https" || u.Host == "" || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.User != nil {
		t.Errorf("CloudURL() %q is not just an https host", got)
	}
}

// Sign-in must not use the release automation app of the workflows: its tokens can push to master,
// and every signed-in person's token would inherit that.
// Settings written before the switch to the GitHub App name the old OAuth app, which cannot see
// private repos; they sign in with the GitHub App.
func TestLegacyOAuthClientIDSignsInWithTheGitHubApp(t *testing.T) {
	c := Config{CloudGitHubClientID: ghauth.LegacyOAuthClientID}
	if c.CloudClientID() != DefaultCloudGitHubClientID {
		t.Errorf("legacy id resolves to %q, want %q", c.CloudClientID(), DefaultCloudGitHubClientID)
	}
	if got := (Config{CloudGitHubClientID: "Iv23custom"}).CloudClientID(); got != "Iv23custom" {
		t.Errorf("a custom id resolves to %q", got)
	}
}

func TestSignInAppIsNotTheReleaseApp(t *testing.T) {
	raw, err := os.ReadFile("../../.github/workflows/release.yml")
	if err != nil {
		t.Fatal(err)
	}
	ids := regexp.MustCompile(`client-id:\s*(\S+)`).FindAllSubmatch(raw, -1)
	if len(ids) == 0 {
		t.Fatal("release.yml names no release app client-id")
	}
	for _, m := range ids {
		if string(m[1]) == DefaultCloudGitHubClientID {
			t.Errorf("DefaultCloudGitHubClientID %q is the release automation app", DefaultCloudGitHubClientID)
		}
	}
}

// work_dial_experiment is a share from 0 (off, the default) to 1.
func TestWorkDialExperimentIsAShare(t *testing.T) {
	if Default().DialExperimentShare() != 0 {
		t.Fatal("the experiment is on by default")
	}
	for _, ok := range []float64{0, 0.25, 1} {
		c := Default()
		c.WorkDialExperiment = ok
		if err := Validate(&c); err != nil {
			t.Errorf("%v refused: %v", ok, err)
		}
		if got := c.DialExperimentShare(); got != ok {
			t.Errorf("share of %v is %v", ok, got)
		}
	}
	for _, bad := range []float64{-0.1, 1.1, math.NaN()} {
		c := Default()
		c.WorkDialExperiment = bad
		if err := Validate(&c); err == nil || !strings.Contains(err.Error(), "work_dial_experiment") {
			t.Errorf("%v accepted: %v", bad, err)
		}
	}
}
