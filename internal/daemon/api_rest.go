package daemon

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/nickreck/guild/internal/agents"
	"github.com/nickreck/guild/internal/analytics"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/doctor"
	"github.com/nickreck/guild/internal/gitx"
	"github.com/nickreck/guild/internal/grokaccess"
	"github.com/nickreck/guild/internal/issues"
	"github.com/nickreck/guild/internal/paths"
	"github.com/nickreck/guild/internal/schemes"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/update"
	"github.com/nickreck/guild/internal/usage"
)

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.store.LoadConfig()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) setSetting(w http.ResponseWriter, r *http.Request) {
	var body SettingRequest
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	cfg, err := s.store.LoadConfig()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := config.SetKey(&cfg, body.Key, body.Value); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.store.SaveConfig(cfg); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.applyConfig(cfg)
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) doctor(w http.ResponseWriter, r *http.Request) {
	cfg, _ := s.store.LoadConfig()
	writeJSON(w, http.StatusOK, map[string]string{"report": doctor.Report(cfg, s.mem)})
}

// analyticsWindow reads the period, page, from and to parameters. It writes
// the error itself and reports false when they are not valid.
func analyticsWindow(w http.ResponseWriter, q url.Values) (time.Time, time.Time, bool) {
	page, _ := strconv.Atoi(q.Get("page"))
	from, to := analytics.Range(q.Get("period"), page, time.Now())
	if f, err := time.ParseInLocation("2006-01-02", q.Get("from"), time.Local); err == nil {
		from = f
		to = from.AddDate(0, 0, 1)
		if t, err := time.ParseInLocation("2006-01-02", q.Get("to"), time.Local); err == nil && !t.Before(f) {
			to = t.AddDate(0, 0, 1) // --to is inclusive
		}
	} else if q.Get("from") != "" {
		writeErr(w, http.StatusBadRequest, "from must be YYYY-MM-DD")
		return from, to, false
	}
	return from, to, true
}

func splitList(v string) []string {
	var out []string
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func (s *Server) analyticsSchema(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, analytics.DatasetSchema())
}

// analyticsExplore answers a free-form question: any dataset, grouped by any
// dimensions, with any measures, filtered by where=dim=a,b or where=dim!=a.
func (s *Server) analyticsExplore(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	from, to, ok := analyticsWindow(w, q)
	if !ok {
		return
	}
	query := analytics.Query{Dataset: q.Get("dataset"), By: splitList(q.Get("by")), Measures: splitList(q.Get("measures")),
		Sort: q.Get("sort"), Facets: splitList(q.Get("facets")), From: from, To: to, NoHistory: q.Get("no_history") == "1"}
	if query.Dataset == "" {
		query.Dataset = "activity"
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			writeErr(w, http.StatusBadRequest, "limit must be a number")
			return
		}
		query.Limit = n
	}
	for _, clause := range q["where"] {
		dim, vals, found := strings.Cut(clause, "=")
		if !found {
			writeErr(w, http.StatusBadRequest, "where must be dim=value[,value] or dim!=value")
			return
		}
		not := strings.HasSuffix(dim, "!")
		query.Where = append(query.Where, analytics.Where{Dim: strings.TrimSuffix(dim, "!"), Values: splitList(vals), Not: not})
	}
	if q.Get("refresh") == "1" && !query.NoHistory {
		_, _ = s.importHistory()
	}
	cfg, _ := s.store.LoadConfig()
	prices, _ := usage.LoadTable(paths.Pricing())
	res, err := analytics.Explore(s.store, cfg, prices, query)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// analyticsBusiness is the business report: requests, dollars and hours for a day, week, month,
// quarter or year. format=csv returns the request list as CSV.
func (s *Server) analyticsBusiness(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, ok := reportPage(w, q)
	if !ok {
		return
	}
	cfg, _ := s.store.LoadConfig()
	rep, err := analytics.Business(s.store, cfg, q.Get("period"), page, time.Now())
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if q.Get("format") == "csv" {
		w.Header().Set("Content-Type", "text/csv")
		_, _ = w.Write([]byte(rep.RequestsCSV()))
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

// reportPage reads the page of a report window: 0 (the default) is the current one.
func reportPage(w http.ResponseWriter, q url.Values) (int, bool) {
	if v := q.Get("page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			writeErr(w, http.StatusBadRequest, "page must be 0 (current) or a positive number")
			return 0, false
		}
		return n, true
	}
	return 0, true
}

// analyticsDelivery is the project manager's report: what is in flight, what is stuck and on
// whom, when it will land and how reliable delivery is. format=csv returns the in-flight list.
func (s *Server) analyticsDelivery(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, ok := reportPage(w, q)
	if !ok {
		return
	}
	cfg, _ := s.store.LoadConfig()
	rep, err := analytics.Delivery(s.store, cfg, q.Get("period"), page, time.Now())
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if q.Get("format") == "csv" {
		w.Header().Set("Content-Type", "text/csv")
		_, _ = w.Write([]byte(rep.InFlightCSV()))
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) analytics(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	from, to, ok := analyticsWindow(w, q)
	if !ok {
		return
	}
	cfg, _ := s.store.LoadConfig()
	prices, _ := usage.LoadTable(paths.Pricing())
	opt := analytics.Options{Repo: q.Get("repo"), NoHistory: q.Get("no_history") == "1"}
	if v := q.Get("idle"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			writeErr(w, http.StatusBadRequest, "idle must be a number of minutes")
			return
		}
		opt.IdleMin = &n
	}
	if q.Get("refresh") == "1" && !opt.NoHistory {
		_, _ = s.importHistory()
	}
	rep, err := analytics.BuildOpts(s.store, cfg, from, to, prices, opt)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if q.Get("csv") == "1" {
		w.Header().Set("Content-Type", "text/csv")
		_, _ = w.Write([]byte(rep.HoursCSV))
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) meetings(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.ListMeetings()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"meetings": list})
}

func (s *Server) importMeetings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Meetings []store.Meeting `json:"meetings"`
	}
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	for i := range body.Meetings {
		if body.Meetings[i].ID == "" {
			body.Meetings[i].ID = body.Meetings[i].StableID()
		}
		if err := s.store.SaveMeeting(body.Meetings[i]); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]int{"imported": len(body.Meetings)})
}

func (s *Server) clearMeetings(w http.ResponseWriter, r *http.Request) {
	s.act(w, s.store.ClearMeetings())
}

func (s *Server) schemes(w http.ResponseWriter, r *http.Request) {
	cfg, _ := s.store.LoadConfig()
	writeJSON(w, http.StatusOK, map[string]any{"schemes": cfg.Schemes, "active": cfg.ActiveScheme})
}

func (s *Server) saveScheme(w http.ResponseWriter, r *http.Request) {
	var body config.Scheme
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	body.Name = strings.TrimSpace(body.Name)
	if body.Name == "" {
		writeErr(w, http.StatusBadRequest, "scheme name is required")
		return
	}
	cfg, _ := s.store.LoadConfig()
	for _, sc := range cfg.Schemes {
		if sc.Name == body.Name && sc.Builtin {
			writeErr(w, http.StatusBadRequest, "built-in schemes keep their colors; save under a new name")
			return
		}
	}
	body.Builtin = false
	replaced := false
	for i, sc := range cfg.Schemes {
		if sc.Name == body.Name {
			cfg.Schemes[i] = body
			replaced = true
		}
	}
	if !replaced {
		cfg.Schemes = append(cfg.Schemes, body)
	}
	_ = s.store.SaveConfig(cfg)
	writeJSON(w, http.StatusOK, body)
}

func (s *Server) deleteScheme(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	cfg, _ := s.store.LoadConfig()
	var next []config.Scheme
	for _, sc := range cfg.Schemes {
		if sc.Name == name && sc.Builtin {
			writeErr(w, http.StatusBadRequest, "built-in schemes stay")
			return
		}
		if sc.Name != name {
			next = append(next, sc)
		}
	}
	cfg.Schemes = next
	if cfg.ActiveScheme == name {
		cfg.ActiveScheme = "system"
	}
	_ = s.store.SaveConfig(cfg)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) checkScheme(w http.ResponseWriter, r *http.Request) {
	var body config.Scheme
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ratio, ok, err := schemes.Check(body)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ratio": ratio, "pass": ok})
}

func (s *Server) describeScheme(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Prompt string `json:"prompt"`
		Tool   string `json:"tool"`
	}
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	tool := body.Tool
	if tool == "" {
		tool = agents.Claude
	}
	text, err := grokaccess.AskTool(r.Context(), s.sess.GrokAccess, configOf(s.store), tool, "Return only JSON with keys background, foreground, accent, warning, danger, muted as #RRGGBB colors for: "+body.Prompt, 0)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var sc config.Scheme
	if err := json.Unmarshal([]byte(jsonObject(text)), &sc); err != nil {
		writeErr(w, http.StatusBadRequest, "the agent did not return a palette")
		return
	}
	if sc.Name == "" {
		sc.Name = "custom"
	}
	writeJSON(w, http.StatusOK, sc)
}

func jsonObject(s string) string {
	i := strings.Index(s, "{")
	j := strings.LastIndex(s, "}")
	if i >= 0 && j > i {
		return s[i : j+1]
	}
	return s
}

func (s *Server) checkTool(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Tool string `json:"tool"`
	}
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.checkToolNamed(w, body.Tool)
}

func (s *Server) checkToolNamed(w http.ResponseWriter, tool string) {
	body := struct{ Tool string }{tool}
	cfg, _ := s.store.LoadConfig()
	path := cfg.ClaudePath
	if body.Tool == agents.Grok {
		path = cfg.GrokPath
	}
	info, err := agents.Find(body.Tool, path)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ok, err := agents.Authenticated(body.Tool, info.Path)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": info.Path, "authenticated": ok})
}

func (s *Server) issue(w http.ResponseWriter, r *http.Request) {
	var body issues.Request
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	cfg, _ := s.store.LoadConfig()
	res, err := issues.Create(cfg.IssueRepo, cfg, body)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) terminal(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Kind    string   `json:"kind"`
		Dir     string   `json:"dir"`
		Argv    []string `json:"argv"`
		Session string   `json:"session"`
	}
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.Session != "" && body.Dir == "" {
		row, err := s.sess.Get(body.Session)
		if err != nil {
			writeErr(w, http.StatusNotFound, "session not found")
			return
		}
		body.Dir = sessions.Workdir(row.Session)
	}
	if len(body.Argv) == 0 {
		body.Argv = defaultArgv(body.Kind)
	}
	if len(body.Argv) == 0 {
		writeErr(w, http.StatusBadRequest, "no editor found; set $VISUAL or $EDITOR")
		return
	}
	tid, err := s.sess.StartTerminal(body.Kind, body.Dir, body.Argv)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": tid, "kind": body.Kind})
}

func defaultArgv(kind string) []string {
	switch kind {
	case "lazygit":
		return []string{"lazygit"}
	case "editor":
		for _, env := range []string{"VISUAL", "EDITOR"} {
			if v := os.Getenv(env); v != "" {
				return append(strings.Fields(v), ".")
			}
		}
		for _, ed := range []string{"nvim", "vim", "nano"} {
			if p, err := exec.LookPath(ed); err == nil {
				return []string{p, "."}
			}
		}
		return nil
	case "setup":
		exe, _ := os.Executable()
		return []string{exe, "setup"}
	case "update":
		return update.Argv()
	default:
		shell := os.Getenv("SHELL")
		if shell == "" {
			shell = "/bin/zsh"
		}
		return []string{shell, "-l"}
	}
}

func (s *Server) updateInfo(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("refresh") == "1" {
		writeJSON(w, http.StatusOK, update.CheckNow())
		return
	}
	writeJSON(w, http.StatusOK, update.Check())
}

// updateInstall upgrades the cask in the background; poll GET /v1/update.
func (s *Server) updateInstall(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, update.Install())
}

type worktreeRow struct {
	Path    string `json:"path"`
	Repo    string `json:"repo"`
	Session string `json:"session,omitempty"`
	Managed bool   `json:"managed"`
}

// realPath resolves symlinks (/var is /private/var on macOS) so paths git
// reports compare equal to the ones guild stored.
func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

func (s *Server) listWorktrees() []worktreeRow {
	cfg, _ := s.store.LoadConfig()
	open, _ := s.store.ListSessions(false)
	used := map[string]string{}
	for _, rec := range open {
		if rec.Worktree != "" {
			used[realPath(rec.Worktree)] = rec.Name
		}
	}
	out := []worktreeRow{}
	for _, repo := range sessions.Repos(cfg) {
		list, err := gitx.ListWorktrees(repo.Path)
		if err != nil {
			continue
		}
		root := realPath(repo.Path)
		managed := realPath(paths.Worktrees())
		for _, p := range list {
			real := realPath(p)
			if real == root {
				continue
			}
			name := used[real]
			out = append(out, worktreeRow{Path: p, Repo: repo.Name, Session: name, Managed: strings.HasPrefix(real, managed+string(filepath.Separator))})
		}
	}
	return out
}

func (s *Server) worktrees(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"worktrees": s.listWorktrees()})
}

func (s *Server) pruneWorktrees(w http.ResponseWriter, r *http.Request) {
	cfg, _ := s.store.LoadConfig()
	for _, repo := range sessions.Repos(cfg) {
		_ = gitx.PruneWorktrees(repo.Path)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) removeWorktree(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path  string `json:"path"`
		Force bool   `json:"force"`
	}
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	for _, wt := range s.listWorktrees() {
		if realPath(wt.Path) != realPath(body.Path) {
			continue
		}
		if wt.Session != "" {
			writeErr(w, http.StatusConflict, "session "+wt.Session+" still uses this worktree; close it first")
			return
		}
		cfg, _ := s.store.LoadConfig()
		for _, repo := range sessions.Repos(cfg) {
			if repo.Name == wt.Repo {
				if err := gitx.RemoveWorktree(repo.Path, wt.Path, body.Force); err != nil {
					writeErr(w, http.StatusBadRequest, err.Error())
					return
				}
				writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
				return
			}
		}
	}
	writeErr(w, http.StatusNotFound, "worktree not found")
}

func (s *Server) memSearch(w http.ResponseWriter, r *http.Request) {
	var body MemorySearchRequest
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	hits, err := s.mem.Search(body.Query, 8)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"hits": hits})
}

func (s *Server) memIngest(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path string `json:"path"`
	}
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	out, err := s.mem.Ingest(body.Path)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) memSources(w http.ResponseWriter, r *http.Request) {
	out, err := s.mem.Sources(20)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sources": out})
}

func (s *Server) memStatus(w http.ResponseWriter, r *http.Request) {
	out, err := s.mem.Status()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) memExplore(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name  string `json:"name"`
		Depth int    `json:"depth"`
	}
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	out, err := s.mem.Explore(body.Name, body.Depth)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) memReview(w http.ResponseWriter, r *http.Request) {
	out, err := s.mem.Review()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) memTidy(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Apply bool `json:"apply"`
	}
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	out, err := s.mem.Tidy(body.Apply)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) memHook(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	event := r.PathValue("event")
	switch event {
	case "prompt", "memory-prompt", "stop", "memory-stop":
		// A manager or worker is driven by messages from the work item, not by the owner's
		// prompts: no recall on them and no stop reminder.
		if id, _ := body["session_id"].(string); id != "" {
			if rec, err := s.store.GetSession(id); err == nil && sessions.QuietRole(rec) {
				writeJSON(w, http.StatusOK, map[string]any{"text": "", "block": false})
				return
			}
		}
	}
	text, block, err := s.mem.Hook(event, body)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"text": text, "block": block})
}

func (s *Server) memCall(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string         `json:"name"`
		Args map[string]any `json:"arguments"`
	}
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	out, err := s.mem.Call(body.Name, body.Args, false)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) analyticsQuality(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, ok := reportPage(w, q)
	if !ok {
		return
	}
	cfg, _ := s.store.LoadConfig()
	rep, err := analytics.Quality(s.store, cfg, q.Get("period"), page, time.Now())
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, rep)
}
