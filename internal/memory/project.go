package memory

import (
	"bufio"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nickreck/guild/internal/paths"
)

// ProjectRef is the identity of the repo a request came from.
type ProjectRef struct {
	Key       string `json:"key"`                  // stable id used as project_key
	Name      string `json:"name"`                 // short display name
	RemoteKey string `json:"remote_key,omitempty"` // normalized git remote (host/org/repo), or local/<hash>
	LocalKey  string `json:"local_key,omitempty"`  // path-based key when the checkout also has a remote
	Root      string `json:"root,omitempty"`       // checkout root, empty for plain names
	Ignored   bool   `json:"ignored"`              // excluded by .memoryignore or projects.toml
}

// projectMap is one [[project]] table in projects.toml.
type projectMap struct {
	Key     string
	Name    string
	Repos   []string // remotes (any git URL form) or bare repo names
	Paths   []string // directory prefixes
	Aliases []string // plain names that resolve to this project
}

type projectsConfig struct {
	Projects []projectMap
	Exclude  []string // remotes, repo names or directory prefixes
}

var (
	projectMu    sync.Mutex
	projectCache = map[string]cachedRef{}

	cfgMu       sync.Mutex
	cfgCache    projectsConfig
	cfgStamp    time.Time // projects.toml's modification time when cfgCache was read
	sharedStamp time.Time // projects.shared.json's
	cfgPath     string
)

type cachedRef struct {
	ref ProjectRef
	at  time.Time
}

// ProjectsFile is where projects.toml lives: GUILD_PROJECTS_FILE, else next to the database.
func ProjectsFile() string {
	if v := os.Getenv("GUILD_PROJECTS_FILE"); v != "" {
		return v
	}
	return filepath.Join(paths.MemoryDir(), "projects.toml")
}

var (
	scpLike = regexp.MustCompile(`^(?:[\w.\-]+@)?([\w.\-]+):([^/].*)$`)
	urlLike = regexp.MustCompile(`^[a-z+]+://(?:[^@/]+@)?([^/:]+)(?::\d+)?/(.+)$`)
)

// NormalizeRemote turns git@github.com:Org/Repo.git into github.com/org/repo.
func NormalizeRemote(url string) string {
	url = strings.TrimSpace(url)
	m := urlLike.FindStringSubmatch(url)
	if m == nil {
		m = scpLike.FindStringSubmatch(url)
	}
	if m == nil {
		return ""
	}
	p := strings.TrimSuffix(strings.Trim(m[2], "/"), ".git")
	return strings.ToLower(m[1]) + "/" + strings.ToLower(p)
}

// loadProjectsConfig is projects.toml with the rules shared for synced repos added
// (withShared), read again when either file changes.
func loadProjectsConfig() projectsConfig {
	path, shared := ProjectsFile(), SharedProjectsFile()
	stamp, sstamp := modTime(path), modTime(shared)
	cfgMu.Lock()
	defer cfgMu.Unlock()
	if cfgPath == path && stamp.Equal(cfgStamp) && sstamp.Equal(sharedStamp) {
		return cfgCache
	}
	local := projectsConfig{}
	if !stamp.IsZero() {
		b, err := os.ReadFile(path)
		if err != nil {
			return cfgCache
		}
		local = parseProjects(string(b))
	}
	cfgCache, cfgPath, cfgStamp, sharedStamp = withShared(local, readSharedProjects(shared)), path, stamp, sstamp
	return cfgCache
}

// modTime is when the file at path last changed; zero when it is not there.
func modTime(path string) time.Time {
	st, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}
	return st.ModTime()
}

// parseProjects reads the small TOML subset projects.toml uses: top-level
// `exclude = [...]` and `[[project]]` tables with string and string-array keys.
func parseProjects(src string) projectsConfig {
	var cfg projectsConfig
	var cur *projectMap
	sc := bufio.NewScanner(strings.NewReader(src))
	var pending, pendKey string
	for sc.Scan() {
		line := strings.TrimSpace(stripComment(sc.Text()))
		if pendKey != "" { // continuing a multi-line array
			pending += " " + line
			if strings.Contains(line, "]") {
				setKey(&cfg, cur, pendKey, pending)
				pendKey, pending = "", ""
			}
			continue
		}
		if line == "" {
			continue
		}
		if line == "[[project]]" || line == "[[projects]]" {
			cfg.Projects = append(cfg.Projects, projectMap{})
			cur = &cfg.Projects[len(cfg.Projects)-1]
			continue
		}
		if strings.HasPrefix(line, "[") {
			cur = nil
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if strings.HasPrefix(v, "[") && !strings.Contains(v, "]") {
			pendKey, pending = k, v
			continue
		}
		setKey(&cfg, cur, k, v)
	}
	return cfg
}

func stripComment(s string) string {
	in := false
	for i, r := range s {
		switch {
		case r == '"':
			in = !in
		case r == '#' && !in:
			return s[:i]
		}
	}
	return s
}

func tomlStrings(v string) []string {
	v = strings.TrimSpace(v)
	if !strings.HasPrefix(v, "[") {
		if s, err := strconv.Unquote(v); err == nil {
			return []string{s}
		}
		return nil
	}
	var out []string
	for _, part := range strings.Split(strings.Trim(v, "[]"), ",") {
		if s, err := strconv.Unquote(strings.TrimSpace(part)); err == nil && s != "" {
			out = append(out, s)
		}
	}
	return out
}

func setKey(cfg *projectsConfig, cur *projectMap, k, v string) {
	vals := tomlStrings(v)
	if cur == nil {
		if k == "exclude" {
			cfg.Exclude = append(cfg.Exclude, vals...)
		}
		return
	}
	first := ""
	if len(vals) > 0 {
		first = vals[0]
	}
	switch k {
	case "key":
		cur.Key = strings.ToLower(first)
	case "name":
		cur.Name = first
	case "repos", "remotes":
		cur.Repos = append(cur.Repos, vals...)
	case "paths":
		cur.Paths = append(cur.Paths, vals...)
	case "aliases":
		cur.Aliases = append(cur.Aliases, vals...)
	}
}

func expandHome(p string) string {
	if strings.HasPrefix(p, "~/") {
		if h, err := os.UserHomeDir(); err == nil {
			return filepath.Join(h, p[2:])
		}
	}
	return p
}

func underPath(dir, prefix string) bool {
	prefix = filepath.Clean(expandHome(prefix))
	return dir == prefix || strings.HasPrefix(dir, prefix+string(filepath.Separator))
}

func (m projectMap) matchesRepo(remote, name string) bool {
	for _, r := range m.Repos {
		n := NormalizeRemote(r)
		if n == "" {
			n = strings.ToLower(strings.TrimSpace(r))
		}
		if n == remote || (!strings.Contains(n, "/") && n == name) {
			return true
		}
	}
	return false
}

func git(dir string, args ...string) string {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// ResolveProject maps a working directory (or a plain project name) to a
// project identity. Worktrees and clones of one repo share an identity because
// it comes from the git remote; repos without a remote use a hash of the main
// checkout path. projects.toml can group repos, map paths, add aliases and
// exclude repos; a .memoryignore file in the checkout excludes it too.
func ResolveProject(input string) ProjectRef {
	input = strings.TrimSpace(input)
	if input == "" {
		return ProjectRef{}
	}
	projectMu.Lock()
	if c, ok := projectCache[input]; ok && time.Since(c.at) < 30*time.Second {
		projectMu.Unlock()
		return c.ref
	}
	projectMu.Unlock()
	ref := resolveProject(input, loadProjectsConfig())
	projectMu.Lock()
	projectCache[input] = cachedRef{ref, time.Now()}
	projectMu.Unlock()
	return ref
}

func resolveProject(input string, cfg projectsConfig) ProjectRef {
	isPath := strings.ContainsRune(input, '/') || strings.HasPrefix(input, "~") || strings.HasPrefix(input, ".")
	if !isPath {
		name := strings.ToLower(input)
		for _, m := range cfg.Projects {
			if m.Key == name || strings.ToLower(m.Name) == name || containsFold(m.Aliases, name) || m.matchesRepo("", name) {
				return ProjectRef{Key: m.keyOr(name), Name: m.nameOr(input), RemoteKey: m.keyOr(name), Ignored: excluded(cfg, "", name, "")}
			}
		}
		return ProjectRef{Key: name, Name: input, RemoteKey: name, Ignored: excluded(cfg, "", name, "")}
	}
	if key := strings.ToLower(input); looksLikeRemoteKey(key) && !dirExists(expandHome(input)) {
		// A stored key (host/org/repo) passed back in, not a folder.
		ref := ProjectRef{Key: key, Name: lastSegment(key), RemoteKey: key}
		for _, m := range cfg.Projects {
			if m.matchesRepo(key, lastSegment(key)) {
				ref.Key, ref.Name = m.keyOr(key), m.nameOr(ref.Name)
				break
			}
		}
		ref.Ignored = excluded(cfg, key, lastSegment(key), "")
		return ref
	}
	dir := filepath.Clean(expandHome(input))
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	if r, err := filepath.EvalSymlinks(dir); err == nil {
		dir = r
	}
	root, common := dir, ""
	if out := git(dir, "rev-parse", "--show-toplevel", "--path-format=absolute", "--git-common-dir"); out != "" {
		lines := strings.Split(out, "\n")
		root = lines[0]
		if len(lines) > 1 {
			common = lines[1]
		}
	}
	base := root
	if common != "" && filepath.Base(common) == ".git" {
		base = filepath.Dir(common)
	}
	remote := ""
	if common != "" {
		remote = NormalizeRemote(git(root, "config", "--get", "remote.origin.url"))
	}
	name := filepath.Base(base)
	local := "local/" + fmt.Sprintf("%x", sha256.Sum256([]byte(base)))[:12]
	ref := ProjectRef{Root: root, Name: name}
	switch {
	case remote != "":
		ref.Key, ref.RemoteKey, ref.LocalKey = remote, remote, local
		ref.Name = remote[strings.LastIndex(remote, "/")+1:]
	case common != "":
		ref.Key, ref.RemoteKey = local, local
	default: // not a git repo: the folder name is the best identity there is
		ref.Key, ref.RemoteKey = strings.ToLower(name), strings.ToLower(name)
	}
	lname := strings.ToLower(name)
	for _, m := range cfg.Projects {
		hit := m.matchesRepo(ref.RemoteKey, lname)
		for _, p := range m.Paths {
			hit = hit || underPath(dir, p)
		}
		if hit {
			ref.Key, ref.Name = m.keyOr(ref.Key), m.nameOr(ref.Name)
			break
		}
	}
	ref.Ignored = excluded(cfg, ref.RemoteKey, lname, dir) || fileExists(filepath.Join(root, ".memoryignore")) && memoryIgnoreCoversRepo(root)
	return ref
}

func (m projectMap) keyOr(k string) string {
	if m.Key != "" {
		return m.Key
	}
	return k
}

func (m projectMap) nameOr(n string) string {
	if m.Name != "" {
		return m.Name
	}
	return n
}

func containsFold(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}

func excluded(cfg projectsConfig, remote, name, dir string) bool {
	for _, e := range cfg.Exclude {
		n := NormalizeRemote(e)
		if n == "" {
			n = strings.ToLower(e)
		}
		if (remote != "" && n == remote) || n == name || (dir != "" && filepath.IsAbs(expandHome(e)) && underPath(dir, e)) {
			return true
		}
	}
	return false
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// ignoreRules reads .memoryignore: blank lines and # comments are skipped,
// every other line is a glob (matched against the base name and the relative
// path) that excludes files from ingest and capture. A .memoryignore with no
// rules excludes the whole repo.
func ignoreRules(root string) []string {
	f, err := os.Open(filepath.Join(root, ".memoryignore"))
	if err != nil {
		return nil
	}
	defer f.Close()
	var rules []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		if l != "" && !strings.HasPrefix(l, "#") {
			rules = append(rules, l)
		}
	}
	return rules
}

func memoryIgnoreCoversRepo(root string) bool {
	rules := ignoreRules(root)
	if len(rules) == 0 {
		return true
	}
	for _, r := range rules {
		if r == "*" || r == "/" || r == "**" {
			return true
		}
	}
	return false
}

// PathIgnored reports whether path is excluded by a .memoryignore in one of
// its parent folders (up to the repo root) or by projects.toml.
func PathIgnored(path string) bool {
	abs, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	cfg := loadProjectsConfig()
	if excluded(cfg, "", "", abs) {
		return true
	}
	for dir := filepath.Dir(abs); ; dir = filepath.Dir(dir) {
		if fileExists(filepath.Join(dir, ".memoryignore")) {
			rules := ignoreRules(dir)
			if len(rules) == 0 || memoryIgnoreCoversRepo(dir) {
				return true
			}
			rel, _ := filepath.Rel(dir, abs)
			for _, r := range rules {
				r = strings.TrimSuffix(strings.TrimPrefix(r, "/"), "/")
				if ok, _ := filepath.Match(r, filepath.Base(abs)); ok {
					return true
				}
				if ok, _ := filepath.Match(r, rel); ok || rel == r || strings.HasPrefix(rel, r+string(filepath.Separator)) {
					return true
				}
			}
		}
		if fileExists(filepath.Join(dir, ".git")) || dirExists(filepath.Join(dir, ".git")) || filepath.Dir(dir) == dir {
			return false
		}
	}
}

func dirExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// ProjectKey normalizes what agents and hooks pass as a project (a name, a
// checkout path or a worktree path) to a project key.
func ProjectKey(s string) string { return ResolveProject(s).Key }

// project resolves input like ResolveProject, and for a bare name also finds
// the stored key it belongs to (a repo recorded as github.com/org/repo answers
// to "repo").
func (s *Service) project(input string) ProjectRef {
	ref := ResolveProject(input)
	if ref.Root != "" {
		s.adoptProject(ref)
	}
	if ref.Key == "" || ref.Root != "" || strings.Contains(ref.Key, "/") {
		return ref
	}
	g := s.gen.Load()
	s.nameMu.Lock()
	if c, ok := s.nameKeys[ref.Key]; ok && c.gen == g {
		s.nameMu.Unlock()
		ref.Key = c.key
		return ref
	}
	s.nameMu.Unlock()
	resolved := ref.Key
	found, err := queryKept(&s.db, "project keys", scanString, `SELECT DISTINCT project_key FROM nodes WHERE project_key = ? OR project_key LIKE ? LIMIT 3`, ref.Key, "%/"+ref.Key)
	if err != nil {
		slog.Warn("memory: the project is taken as named because the stored keys failed to load", "project", ref.Key, "err", err)
	}
	exact := false
	for _, k := range found {
		exact = exact || k == ref.Key
	}
	if !exact && len(found) == 1 {
		resolved = found[0]
	}
	s.nameMu.Lock()
	if s.nameKeys == nil || len(s.nameKeys) > 500 {
		s.nameKeys = map[string]nameEntry{}
	}
	s.nameKeys[ref.Key] = nameEntry{resolved, g}
	s.nameMu.Unlock()
	ref.Key = resolved
	return ref
}

type nameEntry struct {
	key string
	gen uint64
}

// lastSegment is the repo name of a remote-derived key (host/org/repo).
func lastSegment(key string) string { return key[strings.LastIndex(key, "/")+1:] }

// looksLikeRemoteKey matches host/org/repo with a dotted host and no path
// punctuation, the shape NormalizeRemote produces.
func looksLikeRemoteKey(k string) bool {
	parts := strings.Split(k, "/")
	if len(parts) < 3 || !strings.Contains(parts[0], ".") || strings.ContainsAny(k, " ~\\") || strings.HasPrefix(k, ".") {
		return false
	}
	for _, p := range parts {
		if p == "" || p == "." || p == ".." {
			return false
		}
	}
	return true
}

// isRemoteKey reports whether key came from a git remote: host/org/repo.
func isRemoteKey(key string) bool {
	return strings.Contains(key, "/") && !strings.HasPrefix(key, "local/")
}

// migrateProjectKeys moves records stored under a bare folder name (how
// older databases keyed projects) to the remote-based key of the repo that
// name belongs to. A name migrates only when it resolves unambiguously: exactly
// one known remote key ends in that repo name. Known remote keys are those
// already in the database, those in projects.toml, and extra (for example the
// identity of the checkout a request came from). Names that projects.toml
// uses as project keys are left alone. It is idempotent and returns the
// number of rows moved.
func (s *Service) migrateProjectKeys(extra ...string) (moved int, err error) {
	if s.Degraded() != "" {
		return 0, nil
	}
	cfg := loadProjectsConfig()
	known := map[string]map[string]bool{} // repo name -> remote keys
	add := func(k string) {
		if k = strings.ToLower(strings.TrimSpace(k)); isRemoteKey(k) {
			n := lastSegment(k)
			if known[n] == nil {
				known[n] = map[string]bool{}
			}
			known[n][k] = true
		}
	}
	for _, k := range extra {
		add(k)
	}
	reserved := map[string]bool{}
	for _, m := range cfg.Projects {
		reserved[m.Key] = true
		for _, r := range m.Repos {
			add(NormalizeRemote(r))
		}
	}
	var bare []string
	rows, err := s.db.Query(`SELECT project_key FROM nodes WHERE project_key != '' GROUP BY project_key UNION SELECT project_key FROM excerpts WHERE project_key != '' GROUP BY project_key`)
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			rows.Close()
			return 0, fmt.Errorf("reading project keys: %w", err)
		}
		if strings.Contains(k, "/") {
			add(k)
		} else {
			bare = append(bare, k)
		}
	}
	err = rowsDone(rows, "project keys")
	rows.Close()
	if err != nil {
		return 0, err
	}
	type move struct{ from, to string }
	var moves []move
	for _, b := range bare {
		if c := known[b]; len(c) == 1 && !reserved[b] {
			for to := range c {
				for _, m := range cfg.Projects { // projects.toml may group this repo under its own key
					if m.Key != "" && m.matchesRepo(to, b) {
						to = m.Key
						break
					}
				}
				moves = append(moves, move{b, to})
			}
		}
	}
	if len(moves) == 0 {
		return 0, nil
	}
	err = s.tx(func(q dbq) error {
		for _, m := range moves {
			// A row that already exists under the new key wins; the old one stays.
			res, err := q.Exec(`UPDATE OR IGNORE nodes SET project_key=? WHERE project_key=?`, m.to, m.from)
			if err != nil {
				return err
			}
			n, _ := res.RowsAffected()
			moved += int(n)
			res, err = q.Exec(`UPDATE excerpts SET project_key=? WHERE project_key=?`, m.to, m.from)
			if err != nil {
				return err
			}
			n, _ = res.RowsAffected()
			moved += int(n)
		}
		return nil
	})
	s.nameMu.Lock()
	s.nameKeys = nil
	s.nameMu.Unlock()
	return moved, err
}

// adoptProject migrates old folder-name keys the first time this process
// sees a checkout whose remote identity is known. It runs in the background
// so a search or hook never waits for it.
func (s *Service) adoptProject(ref ProjectRef) {
	if ref.Root == "" || !isRemoteKey(ref.RemoteKey) {
		return
	}
	if _, seen := s.adopted.LoadOrStore(ref.RemoteKey, true); seen {
		return
	}
	go func() { _, _ = s.migrateProjectKeys(ref.RemoteKey) }()
}

// ProjectInfo describes one project guild knows about.
type ProjectInfo struct {
	Key        string   `json:"key"`
	Name       string   `json:"name,omitempty"`
	Records    int      `json:"records"`
	Configured bool     `json:"configured"`
	Repos      []string `json:"repos,omitempty"`
	Paths      []string `json:"paths,omitempty"`
	Aliases    []string `json:"aliases,omitempty"`
}

// KnownProjects lists projects from projects.toml and from the records in
// the memory database at dbPath, which is opened read-only (a missing
// database just means no stored projects). Sorted by key.
func KnownProjects(dbPath string) []ProjectInfo {
	byKey := map[string]*ProjectInfo{}
	for _, m := range loadProjectsConfig().Projects {
		if m.Key == "" {
			continue
		}
		byKey[m.Key] = &ProjectInfo{Key: m.Key, Name: m.Name, Configured: true, Repos: m.Repos, Paths: m.Paths, Aliases: m.Aliases}
	}
	if _, err := os.Stat(dbPath); err == nil {
		if db, err := sql.Open("sqlite", "file:"+dbPath+"?mode=ro&_pragma=busy_timeout(2000)"); err == nil {
			defer db.Close()
			if rows, err := db.Query(`SELECT project_key, COUNT(*) FROM nodes WHERE project_key != '' AND status != 'merged' GROUP BY project_key`); err == nil {
				for rows.Next() {
					var k string
					var n int
					if err := rows.Scan(&k, &n); err != nil {
						warnSkippedRow("project record counts", err)
						continue
					}
					p := byKey[k]
					if p == nil {
						p = &ProjectInfo{Key: k}
						byKey[k] = p
					}
					p.Records = n
				}
				if err := rowsDone(rows, "project record counts"); err != nil {
					slog.Warn("memory: some projects show too few records", "err", err)
				}
				rows.Close()
			}
		}
	}
	out := make([]ProjectInfo, 0, len(byKey))
	for _, p := range byKey {
		out = append(out, *p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}
