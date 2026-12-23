// Package config is the persisted settings document.
package config

import (
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/nickreck/guild/internal/agents"
	"github.com/nickreck/guild/internal/factory"
)

// Repo is a named checkout the user can start sessions from.
type Repo struct {
	Name string `json:"name"`
	Path string `json:"path"`
	// Title is the display name shown in the apps; empty means show Name.
	// Name stays the identifier that work items, sessions and rows refer to.
	Title string `json:"title,omitempty"`
	// DeployWorkflow is the GitHub Actions workflow (its file name, like cloud-deploy.yml, or its
	// name) that deploys the repo; empty when none does. A deployment bug's fix counts as fixed once
	// a run of it succeeds on the fix's merge commit or a later commit of the default branch.
	DeployWorkflow string `json:"deploy_workflow,omitempty"`
}

// MaxDeployWorkflow is the longest deploy workflow name a repo can have, in characters.
const MaxDeployWorkflow = 200

// CleanDeployWorkflow trims a deploy workflow's name and checks its length. An empty result is valid
// and means the repo has no deploy workflow.
func CleanDeployWorkflow(workflow string) (string, error) {
	workflow = strings.TrimSpace(workflow)
	if n := utf8.RuneCountInString(workflow); n > MaxDeployWorkflow {
		return "", fmt.Errorf("a deploy workflow can be at most %d characters (this one is %d)", MaxDeployWorkflow, n)
	}
	return workflow, nil
}

// MaxRepoTitle is the longest display name a repo can have, in characters.
const MaxRepoTitle = 60

// CleanRepoTitle trims a display name and checks its length. An empty result
// is valid and means "show the repo name".
func CleanRepoTitle(title string) (string, error) {
	title = strings.TrimSpace(title)
	if n := utf8.RuneCountInString(title); n > MaxRepoTitle {
		return "", fmt.Errorf("a project name can be at most %d characters (this one is %d)", MaxRepoTitle, n)
	}
	return title, nil
}

// Scheme is a color palette. Name "system" follows the OS appearance.
type Scheme struct {
	Name       string `json:"name"`
	Background string `json:"background"`
	Foreground string `json:"foreground"`
	Accent     string `json:"accent"`
	Warning    string `json:"warning"`
	Danger     string `json:"danger"`
	Muted      string `json:"muted"`
	Builtin    bool   `json:"builtin"`
}

// Config is everything guild remembers between launches.
type Config struct {
	Version            int                `json:"version"`
	SetupComplete      bool               `json:"setup_complete"`
	ReposDir           string             `json:"repos_dir"`
	Repos              []Repo             `json:"repos"`
	Tools              []string           `json:"tools"`
	Model              string             `json:"model"`
	MonthlyBudget      map[string]float64 `json:"monthly_budget"`
	MonthlyTokenBudget map[string]int64   `json:"monthly_token_budget"`
	// WindowBudget and WindowTokenBudget cap Claude's rolling windows, keyed
	// claude_5h and claude_week, in dollars and tokens.
	WindowBudget      map[string]float64 `json:"window_budget"`
	WindowTokenBudget map[string]int64   `json:"window_token_budget"`
	// UsageMode is what the toolbar budget bar measures: "cost" or "tokens".
	UsageMode   string `json:"usage_mode"`
	Notify      bool   `json:"notify"`
	ActivityLog bool   `json:"activity_log"`
	// Keymap holds only the user's overrides: actions whose bindings differ from the key_style
	// preset. EffectiveKeymap is the keymap in force. Validate drops entries equal to the preset.
	Keymap map[string][]string `json:"keymap"`
	// KeyStyle is the preset keymap: "vim" (the default when empty) or "classic".
	KeyStyle string `json:"key_style"`
	// Audience is who the owner is, which shapes what the planner asks them: "engineer" (the
	// default when empty) or "domain_expert".
	Audience         string   `json:"audience"`
	Schemes          []Scheme `json:"schemes"`
	ActiveScheme     string   `json:"active_scheme"`
	ClaudePath       string   `json:"claude_path"`
	GrokPath         string   `json:"grok_path"`
	ClaudeArgs       []string `json:"claude_args"`
	GrokArgs         []string `json:"grok_args"`
	ClaudeFallback   string   `json:"claude_fallback"`
	GrokFallback     string   `json:"grok_fallback"`
	AutoFallback     bool     `json:"auto_fallback"`
	WorktreeCopy     []string `json:"worktree_copy"`
	PrSummary        bool     `json:"pr_summary"`
	SwitchSummary    bool     `json:"switch_summary"`
	TimesheetIdleMin int      `json:"timesheet_idle_min"`
	// TimesheetCategories maps a repo name to its timesheet category.
	TimesheetCategories map[string]string `json:"timesheet_categories"`
	IssueRepo           string            `json:"issue_repo"`
	MemoryEnabled       bool              `json:"memory_enabled"`
	// ChromeDefault starts new Claude sessions with Claude in Chrome on.
	ChromeDefault       bool   `json:"chrome_default"`
	GrokNoBuiltinMemory bool   `json:"grok_no_builtin_memory"`
	Embedder            string `json:"embedder"`
	ActiveRepo          string `json:"active_repo"`
	// SessionView is how a new session opens: "chat" (the default when empty) or "terminal".
	// An agent without a chat view always opens in its terminal.
	SessionView string `json:"session_view"`
	// ReadonlyWritePaths are the folders a read-only session's sandbox may write besides its own
	// working folder: build and package caches, so tests and builds run. "~" and $VARS are
	// expanded when the session launches.
	ReadonlyWritePaths []string `json:"readonly_write_paths"`
	// ReadonlyAllowCommands are extra commands a read-only session may run, each a command
	// prefix such as "make lint" or "./scripts/ci". The read-only guard allows them.
	ReadonlyAllowCommands []string `json:"readonly_allow_commands"`
	// ReadonlyAllowEnv are extra environment variable names a read-only session may set with
	// export or in front of a command, besides the built-in safe ones (CI, LANG, DEVELOPER_DIR, ...).
	ReadonlyAllowEnv []string `json:"readonly_allow_env"`
	// ReadonlyAllowedHosts are the hosts a read-only session's sandbox may reach besides
	// localhost: a host name, or *.name for its subdomains.
	ReadonlyAllowedHosts []string `json:"readonly_allowed_hosts"`
	// Skills is the skill library: plugin folders, MCP servers and secret references a session can be given.
	Skills []Skill `json:"skills"`
	// RubricLibrary lists the owner's old written rubrics (markdown and Python checks under
	// $GUILD_HOME/rubrics/<id>). Migrated: the daemon moves them into rubric files once at start
	// and clears the setting (internal/daemon/rubrics_migrate.go). Empty means none.
	RubricLibrary []RubricEntry `json:"rubric_library"`
	// WorkAutonomy is the autonomy slider a new work item starts at, 1 (free rein) to 9 (strict); 5 is balanced. Configs before version 2 used
	// 1 to 5 and are converted once (see Upgrade).
	WorkAutonomy int `json:"work_autonomy"`
	// WorkManagerModel and WorkManagerEffort are the model and thinking effort of a work item's
	// manager; WorkWorkerModel and WorkWorkerEffort are the worker's. Empty means the default
	// model, and the tool's default effort. Work agents are Claude.
	WorkManagerModel  string `json:"work_manager_model"`
	WorkManagerEffort string `json:"work_manager_effort"`
	WorkWorkerModel   string `json:"work_worker_model"`
	WorkWorkerEffort  string `json:"work_worker_effort"`
	// WorkPlannerModel and WorkPlannerEffort are the default planner of a new request (the v2
	// name of the manager). When empty, work_manager_model and work_manager_effort apply, so
	// settings written before v2 keep working. The planner is always a Claude chat model.
	WorkPlannerModel  string `json:"work_planner_model"`
	WorkPlannerEffort string `json:"work_planner_effort"`
	// WorkRoutingWeights are the category weights of the older settings. A work_grading_rubric
	// carries its own weights and wins; without one these are folded into the shipped rubric, so a
	// config written before the rubric was a setting keeps its weights. (Which model builds a
	// piece is chosen by the routing rubrics, not by a setting.)
	WorkRoutingWeights *factory.Weights `json:"work_routing_weights"`
	// WorkSensitivePaths maps path globs to the rubric fact a scope entry reaching them sets
	// (touches_auth_or_permissions and so on); null uses the shipped paths, {} has none.
	WorkSensitivePaths map[string]string `json:"work_sensitive_paths"`
	// WorkLoopRounds is how many manager and worker rounds in a row (a consult answered, or the
	// worker stopping after instructions) may pass without any change in the worker's branch before
	// the work is paused and the owner asked. 0 turns the loop guard off.
	WorkLoopRounds int `json:"work_loop_rounds"`
	// WorkCostCapUSD is the default cost cap of a work item in dollars (the summed cost of its
	// sessions). 0 means no cap. A work item can carry its own cap.
	WorkCostCapUSD float64 `json:"work_cost_cap_usd"`
	// WorkMaxBuilders is how many builder sessions of one work item run at the same time (1 to 8,
	// default 3; 0 in a config written before the setting existed means the default).
	WorkMaxBuilders int `json:"work_max_builders"`
	// WorkConsultLimit is how many consults one piece's builder may send the planner before the
	// piece is escalated to a stronger builder (1 to 100, default 4; 0 means the default).
	WorkConsultLimit int `json:"work_consult_limit"`
	// WorkReviewRubric replaces the shipped review items; null uses the shipped ones. See
	// docs/factory.md. (The reviewer's model and effort come from the routing rubrics, else
	// DefaultReviewerModel and DefaultReviewerEffort; a piece is sent back DefaultReviewRounds
	// times unless the commission says otherwise.)
	WorkReviewRubric []factory.ReviewItem `json:"work_review_rubric"`
	// WorkGradingRubric is the grading rubric: categories with facts and weights, floors, how risk
	// and context are derived and which facts code sets. WorkQuestionRubric is the facts
	// answer_worker requires and the gate rule. Null uses the shipped ones. A work item records the
	// rubrics in force when it is created. See docs/factory.md.
	WorkGradingRubric  *factory.GradingRubric  `json:"work_grading_rubric"`
	WorkQuestionRubric *factory.QuestionRubric `json:"work_question_rubric"`
	// WorkRoutingGuide is the owner's old routing guide (up to 64 KB). Migrated: the daemon moves it
	// into the rubric file routing/Routing guide.md once at start and clears the setting; it is not
	// read otherwise. Empty means none.
	WorkRoutingGuide string `json:"work_routing_guide"`
	// CloudURL is a Guild cloud service to sync through instead of the one shipped with Guild
	// (DefaultCloudURL), such as https://d111111abcdef8.cloudfront.net or a service run locally.
	// Empty means the shipped one. Nothing connects until the person signs in and switches a repo on.
	CloudURL string `json:"cloud_url"`
	// CloudGitHubClientID is the client id of the GitHub OAuth app the daemon signs in to the cloud with;
	// empty means DefaultCloudGitHubClientID.
	CloudGitHubClientID string `json:"cloud_github_client_id"`
	// CloudRepos are the names of the repos synced with the cloud. Sync is off for every other repo.
	CloudRepos []string `json:"cloud_repos"`
}

// DefaultCloudGitHubClientID is the client id of Guild's GitHub OAuth app. It is public: the device flow
// needs no client secret. It asks for no scopes, so only public repos can sync. It is not the release
// automation app of the workflows.
const DefaultCloudGitHubClientID = "Ov23liOfjQH7D9QrL8J9"

// DefaultCloudURL is the address of the Guild cloud service that ships with Guild, so nobody has to
// enter it. It is public. It is the address the first deploy printed in its job summary; set the same
// address in GuildMobile's Info.plist (a test keeps the two equal). cloud_url overrides it.
const DefaultCloudURL = "https://dfqo02a99dqm8.cloudfront.net"

// CloudAddress is the cloud service to use: cloud_url when it is set, else DefaultCloudURL. Empty
// means there is none, so nothing connects.
func (c Config) CloudAddress() string { return c.CloudAddressWith(DefaultCloudURL) }

// CloudAddressWith is CloudAddress for a given shipped default, which tests use.
func (c Config) CloudAddressWith(def string) string {
	if c.CloudURL != "" {
		return c.CloudURL
	}
	return def
}

// CloudClientID is cloud_github_client_id with its default applied.
func (c Config) CloudClientID() string {
	if c.CloudGitHubClientID == "" {
		return DefaultCloudGitHubClientID
	}
	return c.CloudGitHubClientID
}

// CloudSyncs reports whether the repo named repo is synced with the cloud.
func (c Config) CloudSyncs(repo string) bool { return c.CloudSyncsWith(DefaultCloudURL, repo) }

// CloudSyncsWith is CloudSyncs for a given shipped default address.
func (c Config) CloudSyncsWith(def, repo string) bool {
	return c.CloudAddressWith(def) != "" && slices.Contains(c.CloudRepos, repo)
}

// CleanCloudURL checks a cloud service address and returns it without a trailing slash. It must be
// https, or http to this computer (a service run locally); it has no path, query or credentials, so
// the sign-in token goes to that host and nowhere else. Empty is valid and means sync is off.
func CleanCloudURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Hostname() == "" {
		return "", fmt.Errorf("cloud_url %q is not an address such as https://d111111abcdef8.cloudfront.net", raw)
	}
	switch {
	case u.Scheme == "https":
	case u.Scheme == "http" && isLoopback(u.Hostname()):
	default:
		return "", fmt.Errorf("cloud_url must start with https:// (http:// only for this computer), not %q", raw)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery || strings.Trim(u.Path, "/") != "" {
		return "", fmt.Errorf("cloud_url %q must be just the service address, with no path, query or password", raw)
	}
	return u.Scheme + "://" + u.Host, nil
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// maxClientIDLen is the longest cloud_github_client_id.
const maxClientIDLen = 100

func validateCloud(c *Config) error {
	u, err := CleanCloudURL(c.CloudURL)
	if err != nil {
		return err
	}
	c.CloudURL = u
	if len(c.CloudGitHubClientID) > maxClientIDLen || strings.IndexFunc(c.CloudGitHubClientID, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-')
	}) >= 0 {
		return fmt.Errorf("cloud_github_client_id must be up to %d letters, digits, '.', '_' or '-'", maxClientIDLen)
	}
	seen := map[string]bool{}
	for _, name := range c.CloudRepos {
		switch {
		case strings.TrimSpace(name) == "":
			return fmt.Errorf("cloud_repos must not contain an empty name")
		case seen[name]:
			return fmt.Errorf("cloud_repos lists %q twice", name)
		}
		seen[name] = true
	}
	return nil
}

// Defaults of the builder settings.
const (
	DefaultWorkMaxBuilders  = 3
	DefaultWorkConsultLimit = 4
	DefaultReviewerModel    = "sonnet"
	DefaultReviewerEffort   = "medium"
	DefaultReviewRounds     = 3
)

// ReviewItems is the review rubric in force: work_review_rubric, or the shipped items (those
// whose condition names a category of the grading rubric) when null.
func (c Config) ReviewItems() []factory.ReviewItem {
	if len(c.WorkReviewRubric) > 0 {
		return c.WorkReviewRubric
	}
	return factory.ShippedReviewItemsFor(c.GradingRubric())
}

// GradingRubric is the grading rubric in force: work_grading_rubric; else the shipped rubric with
// the weights of work_routing_weights when that is set.
func (c Config) GradingRubric() factory.GradingRubric {
	if c.WorkGradingRubric != nil {
		return c.WorkGradingRubric.Clone()
	}
	r := factory.DefaultGrading()
	if c.WorkRoutingWeights != nil {
		r, _ = r.WithWeights(*c.WorkRoutingWeights)
	}
	return r
}

// QuestionRubric is the question rubric in force: work_question_rubric or the shipped one.
func (c Config) QuestionRubric() factory.QuestionRubric {
	if c.WorkQuestionRubric != nil {
		return c.WorkQuestionRubric.Clone()
	}
	return factory.DefaultQuestionRubric()
}

// SensitivePaths are the sensitive paths in force: work_sensitive_paths, or the shipped paths that
// name a fact of the grading rubric when null.
func (c Config) SensitivePaths() map[string]string {
	if c.WorkSensitivePaths != nil {
		return c.WorkSensitivePaths
	}
	return factory.SensitiveFor(c.GradingRubric())
}

// Rubrics are the rubrics of the settings in force. A new work item records them with the owner's
// rubric files added (internal/rubrics.AddTo).
func (c Config) Rubrics() factory.Rubrics {
	return factory.Rubrics{Grading: c.GradingRubric(), Review: c.ReviewItems(), Question: c.QuestionRubric(), Sensitive: c.SensitivePaths()}
}

// MaxBuilders is work_max_builders with its default applied.
func (c Config) MaxBuilders() int {
	if c.WorkMaxBuilders <= 0 {
		return DefaultWorkMaxBuilders
	}
	return c.WorkMaxBuilders
}

// ConsultLimit is work_consult_limit with its default applied.
func (c Config) ConsultLimit() int {
	if c.WorkConsultLimit <= 0 {
		return DefaultWorkConsultLimit
	}
	return c.WorkConsultLimit
}

// DefaultReadonlyWritePaths are the caches Go, Swift, npm and Cargo builds write.
func DefaultReadonlyWritePaths() []string {
	return []string{
		"~/Library/Caches/go-build", "~/go/pkg/mod", "$GOCACHE", "$GOMODCACHE",
		"~/Library/Caches/org.swift.swiftpm", "~/.npm", "~/.cache", "~/.cargo/registry", "~/.cargo/git",
	}
}

// DefaultReadonlyAllowedHosts are the Go module proxy and checksum database, so builds fetch
// modules, and GitHub, so gh can read pull requests and issues.
func DefaultReadonlyAllowedHosts() []string {
	return []string{"proxy.golang.org", "sum.golang.org", "api.github.com", "github.com"}
}

// ExpandPaths expands "~" and $VARS in each path and drops the ones that come out empty or
// relative (an unset $GOCACHE, say), keeping the order and removing repeats.
func ExpandPaths(list []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, p := range list {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		p = expandHome(os.ExpandEnv(p))
		if !filepath.IsAbs(p) {
			continue
		}
		p = filepath.Clean(p)
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}

// AgentPaths are the configured CLI locations.
func (c Config) AgentPaths() agents.Paths {
	return agents.Paths{Claude: c.ClaudePath, Grok: c.GrokPath}
}

// DefaultTool is the agent for a session with no model: the first enabled one,
// else Claude.
func (c Config) DefaultTool() string {
	for _, t := range c.Tools {
		if t == agents.Claude || t == agents.Grok {
			return t
		}
	}
	return agents.Claude
}

// Default is a new install's settings.
func Default() Config {
	return Config{
		Version:              ConfigVersion,
		Model:                "opusplan",
		Tools:                []string{},
		MonthlyBudget:        map[string]float64{},
		MonthlyTokenBudget:   map[string]int64{},
		WindowBudget:         map[string]float64{},
		WindowTokenBudget:    map[string]int64{},
		UsageMode:            "cost",
		Notify:               true,
		ActivityLog:          true,
		Keymap:               map[string][]string{},
		Schemes:              BuiltinSchemes(),
		ActiveScheme:         "system",
		AutoFallback:         true,
		WorktreeCopy:         []string{".env", ".env.*", "*.local"},
		ReadonlyWritePaths:   DefaultReadonlyWritePaths(),
		ReadonlyAllowedHosts: DefaultReadonlyAllowedHosts(),
		WorkAutonomy:         5,
		WorkLoopRounds:       6,
		WorkMaxBuilders:      DefaultWorkMaxBuilders,
		WorkConsultLimit:     DefaultWorkConsultLimit,
		PrSummary:            true,
		SwitchSummary:        true,
		TimesheetIdleMin:     5,
		TimesheetCategories:  map[string]string{},
		IssueRepo:            "nickreck/Guild",
		CloudGitHubClientID:  DefaultCloudGitHubClientID,
		CloudRepos:           []string{},
		MemoryEnabled:        true,
		Embedder:             "auto",
		Repos:                []Repo{},
	}
}

// ConfigVersion is the current Config.Version. Version 2 moved work_autonomy from the old
// 1 to 5 slider to the nine position one. Version 3 made keymap hold overrides only.
const ConfigVersion = 3

// Upgrade brings a config read from storage up to ConfigVersion, once. Each step runs only for a
// config below its version, so nothing converts twice.
//   - Version 2: a version 1 work_autonomy n in 1 to 5 becomes 2n-1, so the same preset stays
//     selected on the nine position slider (0, unset, stays 0).
//   - Version 3: keymap becomes overrides only. Every stored entry equal to a default the CLI or the
//     Mac app shipped before is dropped (a config saved once held the whole default keymap); the
//     entries left are the user's own bindings and are kept.
func (c *Config) Upgrade() {
	if c.Version < 2 {
		if c.WorkAutonomy >= 1 && c.WorkAutonomy <= 5 {
			c.WorkAutonomy = 2*c.WorkAutonomy - 1
		}
		c.Version = 2
	}
	if c.Version < 3 {
		c.Keymap = dropLegacyKeymapDefaults(c.Keymap)
		c.Version = 3
	}
	c.Keymap = KeymapOverrides(c.KeyStyle, c.Keymap)
}

// Audiences: who the owner is.
const (
	AudienceEngineer     = "engineer"
	AudienceDomainExpert = "domain_expert"
)

// AudienceOrDefault is audience with its default applied: empty means engineer.
func (c Config) AudienceOrDefault() string {
	if c.Audience == "" {
		return AudienceEngineer
	}
	return c.Audience
}

// BuiltinSchemes are the palettes shipped with the app.
func BuiltinSchemes() []Scheme {
	return []Scheme{
		{Name: "system", Builtin: true, Background: "#00000000", Foreground: "#00000000", Accent: "#5B8DEF", Warning: "#E6A817", Danger: "#E05252", Muted: "#8A8F98"},
		{Name: "day", Builtin: true, Background: "#F7F5F2", Foreground: "#1C1B19", Accent: "#2F6FED", Warning: "#A15C07", Danger: "#C2413B", Muted: "#6B6560"},
		{Name: "night", Builtin: true, Background: "#16181D", Foreground: "#E7E4DF", Accent: "#7AA2F7", Warning: "#E6A817", Danger: "#F07178", Muted: "#8B909A"},
		{Name: "auburn", Builtin: true, Background: "#0C2340", Foreground: "#F5F3EF", Accent: "#E87722", Warning: "#F2C14E", Danger: "#FF6F7D", Muted: "#A7B4C8"},
		{Name: "falcons", Builtin: true, Background: "#121212", Foreground: "#ECEEEF", Accent: "#A71930", Warning: "#E9B949", Danger: "#FF6B6B", Muted: "#A5ACAF"},
		{Name: "nordic", Builtin: true, Background: "#2E3440", Foreground: "#ECEFF4", Accent: "#88C0D0", Warning: "#EBCB8B", Danger: "#E0868F", Muted: "#A9B2C3"},
	}
}

// MergeBuiltinSchemes returns the built-in schemes in their defined order,
// followed by the saved user schemes in saved order. A saved built-in is
// replaced by the current definition. A saved custom scheme that reuses a
// built-in's name keeps that slot, and the built-in is not added.
func MergeBuiltinSchemes(saved []Scheme) []Scheme {
	custom := map[string]Scheme{}
	for _, sc := range saved {
		if !sc.Builtin {
			custom[sc.Name] = sc
		}
	}
	builtinNames := map[string]bool{}
	var out []Scheme
	for _, b := range BuiltinSchemes() {
		builtinNames[b.Name] = true
		if c, ok := custom[b.Name]; ok {
			out = append(out, c)
			continue
		}
		out = append(out, b)
	}
	for _, sc := range saved {
		if builtinNames[sc.Name] {
			continue
		}
		out = append(out, sc)
	}
	return out
}

// ToolEnabled reports whether name is in the enabled tool list.
func (c Config) ToolEnabled(name string) bool {
	for _, t := range c.Tools {
		if t == name {
			return true
		}
	}
	return false
}

// SetKey updates one top-level field. value is JSON when it parses, otherwise a string.
// Comma-separated text is accepted for list fields.
func SetKey(c *Config, key, value string) error {
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return err
	}
	field, sub, dotted := strings.Cut(key, ".")
	cur, ok := m[field]
	if !ok {
		return fmt.Errorf("unknown setting %q", field)
	}
	parsed, err := parseValue(field, value)
	if err != nil {
		return err
	}
	if dotted {
		obj, isMap := cur.(map[string]any)
		if !isMap {
			if cur != nil {
				return fmt.Errorf("%s has no sub-keys", field)
			}
			obj = map[string]any{}
		}
		if value == "" || value == "null" {
			delete(obj, sub)
		} else {
			obj[sub] = parsed
		}
		m[field] = obj
	} else {
		if _, isString := cur.(string); isString {
			if _, parsedString := parsed.(string); !parsedString {
				parsed = value
			}
		}
		if s, isString := parsed.(string); isString && (field == "repos_dir" || field == "claude_path" || field == "grok_path") {
			parsed = expandHome(s)
		}
		m[field] = parsed
	}
	out, err := json.Marshal(m)
	if err != nil {
		return err
	}
	// A fresh Config: unmarshalling into a copy of c would keep map entries
	// (monthly budgets) that the new JSON no longer has.
	var next Config
	if err := json.Unmarshal(out, &next); err != nil {
		return fmt.Errorf("setting %s: %w", key, err)
	}
	if err := Validate(&next); err != nil {
		return err
	}
	*c = next
	return nil
}

func parseValue(key, value string) (any, error) {
	switch key {
	case "tools", "worktree_copy", "claude_args", "grok_args", "readonly_write_paths", "readonly_allow_commands", "readonly_allow_env", "readonly_allowed_hosts", "cloud_repos":
		if strings.HasPrefix(strings.TrimSpace(value), "[") {
			break
		}
		parts := strings.Split(value, ",")
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			p = strings.TrimSpace(p)
			if p != "" {
				out = append(out, p)
			}
		}
		return out, nil
	}
	var v any
	if err := json.Unmarshal([]byte(value), &v); err == nil {
		return v, nil
	}
	return value, nil
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	return p
}

// Validate checks fields that have a closed set of values. It also tidies two fields in place:
// repo titles and deploy workflows are trimmed and keymap keeps only the entries that differ from the key_style preset.
func Validate(c *Config) error {
	for i := range c.Repos {
		t, err := CleanRepoTitle(c.Repos[i].Title)
		if err != nil {
			return fmt.Errorf("repos[%d].title: %w", i, err)
		}
		c.Repos[i].Title = t
		wf, err := CleanDeployWorkflow(c.Repos[i].DeployWorkflow)
		if err != nil {
			return fmt.Errorf("repos[%d].deploy_workflow: %w", i, err)
		}
		c.Repos[i].DeployWorkflow = wf
	}
	switch c.UsageMode {
	case "", "cost", "tokens":
	default:
		return fmt.Errorf("usage_mode must be cost or tokens")
	}
	for name, n := range c.WindowBudget {
		if n < 0 {
			return fmt.Errorf("window_budget.%s must be >= 0", name)
		}
	}
	for name, n := range c.WindowTokenBudget {
		if n < 0 {
			return fmt.Errorf("window_token_budget.%s must be >= 0", name)
		}
	}
	switch c.Audience {
	case "", AudienceEngineer, AudienceDomainExpert:
	default:
		return fmt.Errorf("audience must be engineer or domain_expert")
	}
	switch c.KeyStyle {
	case "", KeyStyleVim, KeyStyleClassic:
	default:
		return fmt.Errorf("key_style must be vim or classic")
	}
	// keymap holds overrides only: never store a binding the preset already has.
	c.Keymap = KeymapOverrides(c.KeyStyle, c.Keymap)
	switch c.SessionView {
	case "", "chat", "terminal":
	default:
		return fmt.Errorf("session_view must be chat or terminal")
	}
	switch c.Embedder {
	case "", "auto", "hash", "onnx":
	default:
		return fmt.Errorf("embedder must be auto, hash, or onnx")
	}
	for _, t := range c.Tools {
		if t != "claude" && t != "grok" {
			return fmt.Errorf("unknown tool %q", t)
		}
	}
	home, _ := os.UserHomeDir()
	for _, p := range c.ReadonlyWritePaths {
		q := strings.TrimSpace(p)
		if q == "" {
			return fmt.Errorf("readonly_write_paths must not contain an empty path")
		}
		if !strings.HasPrefix(q, "~") && !strings.HasPrefix(q, "$") && !filepath.IsAbs(q) {
			return fmt.Errorf("readonly_write_paths: %q must be absolute, start with ~ or start with $", p)
		}
		// The sandbox exists to keep a session out of everything but its caches.
		if exp := filepath.Clean(expandHome(q)); exp == "/" || exp == "~" || (home != "" && exp == filepath.Clean(home)) {
			return fmt.Errorf("readonly_write_paths: %q would make the whole home folder writable", p)
		}
		for _, part := range strings.Split(filepath.ToSlash(q), "/") {
			if part == ".git" {
				return fmt.Errorf("readonly_write_paths: %q is inside a git folder", p)
			}
		}
	}
	if c.WorkAutonomy < 0 || c.WorkAutonomy > 9 { // 0 is a config written before the setting existed: balanced
		return fmt.Errorf("work_autonomy must be 1 to 9")
	}
	if c.WorkLoopRounds < 0 || c.WorkLoopRounds > 1000 {
		return fmt.Errorf("work_loop_rounds must be 0 (off) to 1000")
	}
	if c.WorkCostCapUSD < 0 || c.WorkCostCapUSD != c.WorkCostCapUSD || c.WorkCostCapUSD > 1e6 {
		return fmt.Errorf("work_cost_cap_usd must be 0 (no cap) to 1000000")
	}
	if c.WorkMaxBuilders < 0 || c.WorkMaxBuilders > 8 {
		return fmt.Errorf("work_max_builders must be 1 to 8")
	}
	if c.WorkConsultLimit < 0 || c.WorkConsultLimit > 100 {
		return fmt.Errorf("work_consult_limit must be 1 to 100")
	}
	if len(c.WorkRoutingGuide) > factory.MaxRoutingGuideBytes {
		return fmt.Errorf("work_routing_guide is larger than %d KB", factory.MaxRoutingGuideBytes>>10)
	}
	if errs := c.validateRubrics(); len(errs) > 0 {
		return fmt.Errorf("work rubrics: %s", strings.Join(errs, "; "))
	}
	for _, e := range []struct{ key, effort string }{{"work_manager_effort", c.WorkManagerEffort}, {"work_planner_effort", c.WorkPlannerEffort}, {"work_worker_effort", c.WorkWorkerEffort}} {
		if err := agents.ValidEffort(agents.Claude, e.effort); err != nil {
			return fmt.Errorf("%s: %w", e.key, err)
		}
	}
	if errs := c.validateRouting(); len(errs) > 0 {
		return fmt.Errorf("work routing: %s", strings.Join(errs, "; "))
	}
	for _, cmd := range c.ReadonlyAllowCommands {
		if strings.TrimSpace(cmd) == "" {
			return fmt.Errorf("readonly_allow_commands must not contain an empty command")
		}
	}
	for _, name := range c.ReadonlyAllowEnv {
		if err := validateAllowEnv(name); err != nil {
			return fmt.Errorf("readonly_allow_env: %w", err)
		}
	}
	for _, host := range c.ReadonlyAllowedHosts {
		if err := validateAllowedHost(host); err != nil {
			return fmt.Errorf("readonly_allowed_hosts: %w", err)
		}
	}
	if err := ValidateSkills(c.Skills); err != nil {
		return err
	}
	if err := ValidateRubricLibrary(c.RubricLibrary); err != nil {
		return err
	}
	if err := validateCloud(c); err != nil {
		return err
	}
	if c.TimesheetIdleMin < 0 {
		return fmt.Errorf("timesheet_idle_min must be >= 0")
	}
	for name, n := range c.MonthlyTokenBudget {
		if n < 0 {
			return fmt.Errorf("monthly_token_budget.%s must be >= 0", name)
		}
	}
	for name, n := range c.MonthlyBudget {
		if n < 0 {
			return fmt.Errorf("monthly_budget.%s must be >= 0", name)
		}
	}
	return nil
}

// GetKey returns the JSON text of one field.
func GetKey(c Config, key string) (string, error) {
	raw, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return "", err
	}
	v, ok := m[key]
	if !ok {
		return "", fmt.Errorf("unknown setting %q", key)
	}
	return string(v), nil
}

// RoutingConfig is the grading and estimating configuration in force: each part the settings leave
// null is the shipped default.
func (c Config) RoutingConfig() factory.Config {
	out := factory.DefaultConfig()
	out.Grading = c.GradingRubric()
	out.Sensitive = c.SensitivePaths()
	return out
}

// validateRouting checks the routing settings that are set.
func (c Config) validateRouting() []string {
	var errs []string
	if c.WorkRoutingWeights != nil && c.WorkGradingRubric == nil {
		errs = append(errs, c.WorkRoutingWeights.Validate()...)
		if _, unknown := factory.DefaultGrading().WithWeights(*c.WorkRoutingWeights); len(unknown) > 0 {
			errs = append(errs, fmt.Sprintf("work_routing_weights: %s is not a category of the grading rubric", strings.Join(unknown, ", ")))
		}
	}
	return errs
}

// validateRubrics checks the rubrics in force, every reference between them included, and lists
// every problem.
func (c Config) validateRubrics() []string {
	r := c.Rubrics()
	var errs []string
	if c.WorkGradingRubric != nil {
		errs = append(errs, c.WorkGradingRubric.Validate()...)
	} else {
		errs = append(errs, r.Grading.Validate()...)
	}
	if c.WorkReviewRubric != nil {
		errs = append(errs, factory.ValidateReviewItems(c.WorkReviewRubric, r.Grading.CategoryIDs())...)
	}
	errs = append(errs, r.Question.Validate()...)
	errs = append(errs, factory.ValidateSensitivePaths(r.Sensitive, r.Grading)...)
	errs = append(errs, c.validateSkillRisk(r.Grading)...)
	return errs
}

// validateSkillRisk checks that every risk entry of every skill is a fact of the grading rubric in
// force: those facts are set to yes for a piece that uses the skill.
func (c Config) validateSkillRisk(g factory.GradingRubric) []string {
	var errs []string
	for _, s := range c.Skills {
		for _, f := range s.Risk {
			if _, _, ok := g.Fact(f); !ok {
				errs = append(errs, fmt.Sprintf("skill %s: risk names %q, which is not a fact of the grading rubric (see GET /v1/work/routing for the fact ids)", s.ID, f))
			}
		}
	}
	return errs
}

// PlannerModel is the default planner model: work_planner_model, else the older work_manager_model.
func (c Config) PlannerModel() string {
	if c.WorkPlannerModel != "" {
		return c.WorkPlannerModel
	}
	return c.WorkManagerModel
}

// PlannerEffort is the default planner effort: work_planner_effort, else work_manager_effort.
func (c Config) PlannerEffort() string {
	if c.WorkPlannerEffort != "" {
		return c.WorkPlannerEffort
	}
	return c.WorkManagerEffort
}

var (
	envNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	hostPattern    = regexp.MustCompile(`^(\*\.)?[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$`)
)

// unsafeEnv are the variables that change which program runs, how the shell reads a command, where
// git or the guard look, or what counts as temp. A read-only session may never set them, in any
// case: zsh ties lowercase path, cdpath, fpath, manpath and module_path to their uppercase twins.
var unsafeEnv = map[string]bool{
	"PATH": true, "IFS": true, "BASH_ENV": true, "ENV": true, "CDPATH": true, "SHELLOPTS": true,
	"PROMPT_COMMAND": true, "HOME": true, "TMPDIR": true, "FPATH": true, "ZDOTDIR": true,
	"MANPATH": true, "MODULE_PATH": true,
}

var unsafeEnvPrefixes = []string{"LD_", "DYLD_", "GIT_", "GUILD_SOCK"}

func validateAllowEnv(name string) error {
	if !envNamePattern.MatchString(name) {
		return fmt.Errorf("%q is not a variable name (letters, digits and _, not starting with a digit)", name)
	}
	upper := strings.ToUpper(name)
	if unsafeEnv[upper] {
		return fmt.Errorf("%q cannot be allowed: it changes which programs run or where files go", name)
	}
	for _, p := range unsafeEnvPrefixes {
		if strings.HasPrefix(upper, p) {
			return fmt.Errorf("%q cannot be allowed: no variable starting with %s may be", name, p)
		}
	}
	return nil
}

func validateAllowedHost(host string) error {
	if host == "*" {
		return fmt.Errorf("%q would allow every host; name the hosts", host)
	}
	if !hostPattern.MatchString(host) {
		return fmt.Errorf("%q must be a lowercase host name such as github.com or *.github.com, with no scheme, port or path", host)
	}
	return nil
}
