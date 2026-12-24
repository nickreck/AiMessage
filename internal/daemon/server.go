// Package daemon is the local HTTP API over a Unix socket.
package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/nickreck/guild/internal/agents"
	"github.com/nickreck/guild/internal/cloudsync"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/events"
	"github.com/nickreck/guild/internal/frames"
	"github.com/nickreck/guild/internal/grokaccess"
	"github.com/nickreck/guild/internal/ipc"
	"github.com/nickreck/guild/internal/memory"
	"github.com/nickreck/guild/internal/naming"
	"github.com/nickreck/guild/internal/paths"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/skills"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/version"
	"github.com/nickreck/guild/internal/work"
)

// Server is one running daemon.
type Server struct {
	store store.API
	bus   *events.Bus
	sess  *sessions.Manager
	mem   *memory.Service
	setup setupJobs
	ln    net.Listener
	http  *http.Server
	quit  chan struct{}
	once  sync.Once
	// loopDone closes when the tick loop has exited; stopped closes after
	// the databases are closed.
	loopDone chan struct{}
	stopped  chan struct{}
	usage    usagePoller
	limits   limitStore

	// apps counts clients on the events stream (the Mac app); while there are
	// none the daemon posts desktop notifications itself.
	apps atomic.Int32

	// idleQuit is set when the app asked to quit once every session is idle.
	idleQuit atomic.Bool

	// issueMu serializes the work on GitHub issues: the sync, creating a to-do's issue and
	// closing or reopening one.
	issueMu sync.Mutex
	// issueTasks closes and reopens to-dos' GitHub issues in the background; shutdown stops it.
	issueTasks bgTasks

	// tw checks read-only sessions' trees once they settle; nil until watchTripwire runs.
	tw *tripwire

	// Structured work: the tools and owner actions (made on first use), the orchestrator that
	// drives every open work item (set by startWork) and the tokens of work sessions.
	workOnce    sync.Once
	workService *work.Service
	orch        atomic.Pointer[work.Orchestrator]
	// workCostEvery overrides how often a work item's cost is summed for its cap (tests).
	workCostEvery atomic.Int64
	workTokens    workTokens
	// prWatch is the memory of the watcher of completed commissions' pull requests.
	prWatch prWatcher
	// overlaps is the memory of the scans for overlapping work across work items and errands.
	overlaps overlapScanner

	// secrets holds skill credentials (the macOS Keychain; a test sets an in-memory fake).
	secretsMu sync.Mutex
	secrets   skills.Store
	// configMu serializes updates of the settings (updateConfig).
	configMu sync.Mutex
	// skillsMu serializes changes to the skill library.
	skillsMu sync.Mutex
	// rubricsMu serializes reads and changes of the rubric files through the API, and guards
	// rubricsMigrationErr.
	rubricsMu sync.Mutex
	// rubricsMigrationErr says, for the owner, why the migration to rubric files failed at this
	// start; empty when it did not fail.
	rubricsMigrationErr string
	// checkTimeout overrides how long a rubric check may run; tests set it.
	checkTimeout time.Duration
	// namer names a commission or errand from its prompt, "" when it cannot; nil leaves the
	// first-words name in place (tests that do not set it).
	namer func(prompt string) string
	// sizer guesses how many build pieces a commission's plan will have, for the planning
	// estimate; nil records no planning estimate (tests that do not set it).
	sizer func(ctx context.Context, title, objective string) (int, error)
	// relatedSuggester suggests which of the candidates a new commission or errand (subject) builds
	// on or relates to; nil suggests no links (tests that do not set it).
	relatedSuggester func(ctx context.Context, subject string, cands []naming.LinkCandidate) ([]naming.SuggestedLink, error)
	// triages runs bug triage, planning estimates and link suggestions in the background; shutdown
	// stops it.
	triages bgTasks
	// deploys runs the watcher of the deploys deployment bugs wait for; shutdown stops it.
	deploys bgTasks
	// cloud syncs the repos turned on for it with the Guild cloud (internal/daemon/cloud.go); nil
	// until Run starts it, and in tests that do not.
	cloud *cloudsync.Agent
	// forecastAgent is the cloud agent the work service's estimates read the cloud's model from;
	// unset until one is made (see cloudForecast).
	forecastAgent atomic.Pointer[cloudsync.Agent]
	// cloudViews is what this Mac shows of other machines' synced items, for cloud presence.
	cloudViews cloudViews
}

// Run opens the database, listens on the socket, and blocks until quit.
func Run() error {
	if err := paths.Ensure(); err != nil {
		return err
	}
	closeLog := startLog()
	defer closeLog()
	paths.WidenPath()
	st, err := store.Open(paths.DB())
	if err != nil {
		return err
	}
	mem, err := memory.Open(paths.MemoryDB())
	if err != nil {
		_ = st.Close()
		return err
	}
	exe, _ := wireExe()
	ensureMemoryWired(st, exe)
	bus := events.New()
	srv := &Server{
		store: st, bus: bus, mem: mem, quit: make(chan struct{}),
		loopDone: make(chan struct{}), stopped: make(chan struct{}),
		sess: sessions.New(st, bus, exe),
	}
	srv.namer = srv.nameWithClaude
	srv.sizer = srv.sizeWithClaude
	srv.relatedSuggester = srv.suggestRelatedWithClaude
	srv.sess.OnRateLimit = srv.reportRateLimitEvent
	srv.sess.GrokAccess = grokaccess.New(st, time.Now)
	srv.sess.Profile = srv.profileFor // before Restore, which relaunches through it
	srv.sess.SharedSkills = srv.sharedSkills
	srv.watchTripwire() // before the tick loop, which reads srv.tw
	trackMemory(mem, st)
	ln, err := ipc.Listen(paths.Socket())
	if err != nil {
		_ = mem.Close()
		_ = st.Close()
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("daemon already running: %w", err)
		}
		return err
	}
	srv.ln = ln
	srv.migrateRubricFiles() // before anything is served or created
	if err := srv.sess.Restore(); err != nil {
		slog.Warn("restoring sessions", "err", err)
	}
	go srv.loop()
	go srv.migrateCursor()
	go srv.captureLoop()
	go srv.notifyLoop(osascriptNotify)
	go srv.historyLoop()
	go srv.usageBackfillLoop()
	srv.startBugTasks()
	go srv.prLoop(prPollEvery)
	go srv.prWatchLoop()
	go srv.overlapLoop(overlapTick, overlapSettle)
	srv.watchWaiting(func(sess store.Session) { _, _ = srv.syncPRs(sess) })
	srv.startWork(nil) // after Restore: it relaunches or re-kicks what Restore could not
	srv.cloud = srv.newCloudAgent(cloudsync.Options{DefaultURL: config.DefaultCloudURL})
	srv.cloud.Start()
	mux := http.NewServeMux()
	srv.routes(mux)
	srv.http = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		select {
		case <-sig:
			srv.shutdown()
		case <-srv.quit:
		}
	}()
	err = srv.http.Serve(ln)
	if err != nil && err != http.ErrServerClosed {
		slog.Error("serving", "err", err)
		srv.shutdown()
		<-srv.stopped
		return err
	}
	<-srv.stopped
	return nil
}

// wireExe resolves the guild path written into agent config. Tests replace
// it, because a test binary is never a stable path to wire.
var wireExe = memory.StableExe

// ensureMemoryWired installs the memory hooks and MCP entries for both agents
// when they are missing or point at another binary (a moved app, a brew
// upgrade). It runs on every daemon start, which the app and every command
// trigger, so a fresh install needs no separate setup for memory to work.
// It does nothing when memory is turned off.
func ensureMemoryWired(st store.API, exe string) {
	cfg, err := st.LoadConfig()
	if err != nil || !cfg.MemoryEnabled || exe == "" || memory.IsPreview(exe) || memory.Wired(exe) {
		return
	}
	if err := memory.Wire(exe); err != nil {
		slog.Warn("wiring memory", "err", err)
		return
	}
	slog.Info("memory hooks and MCP server installed", "exe", exe)
}

func (s *Server) loop() {
	defer close(s.loopDone)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-s.quit:
			return
		case <-tick.C:
			s.sess.Tick()
			if s.tw != nil {
				go s.tw.sweep() // git runs off the tick; the tripwire serializes per session
			}
			s.checkIdleQuit()
			s.collectUsage(false)
			s.collectPlanLimits()
		}
	}
}

// shutdown stops sessions, drains HTTP handlers, and only then closes the
// databases so no in-flight request sees a closed store.
func (s *Server) shutdown() {
	s.once.Do(func() {
		// Tell the app first so it can terminate without re-asking the
		// daemon; the events handler drains this before it exits.
		s.bus.Publish(events.Event{Type: "quit"})
		close(s.quit)
		s.triages.stop() // a triage cut short leaves its bug pending, triaged again at the next start
		s.issueTasks.stop()
		s.deploys.stop()
		<-s.loopDone
		if o := s.orch.Load(); o != nil {
			o.Wait() // quit is closed, so its goroutines are finishing
		}
		if s.cloud != nil {
			s.cloud.Stop() // before the store closes: a pass or a command may be using it
		}
		// Bounded wait for connected app streams to flush the quit event.
		for deadline := time.Now().Add(2 * time.Second); s.apps.Load() > 0 && time.Now().Before(deadline); {
			time.Sleep(10 * time.Millisecond)
		}
		s.collectUsage(true)
		s.sess.Shutdown()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = s.http.Shutdown(ctx)
		_ = s.mem.Close()
		_ = s.store.Close()
		close(s.stopped)
	})
}

type route struct {
	pattern string
	handler http.HandlerFunc
}

// routeTable is the single list of endpoints; OpenAPI is generated from it.
func (s *Server) routeTable() []route {
	return []route{
		{"GET /v1/health", s.health},
		{"GET /v1/events", s.events},
		{"POST /v1/quit", s.quitHandler},
		{"GET /v1/skills", s.listSkills},
		{"POST /v1/skills", s.createSkill},
		{"POST /v1/skills/import", s.importSkill},
		{"GET /v1/skills/{id}", s.getSkill},
		{"PATCH /v1/skills/{id}", s.patchSkill},
		{"DELETE /v1/skills/{id}", s.deleteSkill},
		{"GET /v1/skills/{id}/docs", s.listSkillDocs},
		{"PUT /v1/skills/{id}/docs/{name}", s.putSkillDoc},
		{"DELETE /v1/skills/{id}/docs/{name}", s.deleteSkillDoc},
		{"PUT /v1/skills/{id}/secrets/{name}", s.setSecret},
		{"DELETE /v1/skills/{id}/secrets/{name}", s.deleteSecret},
		{"GET /v1/rubrics", s.listRubricFiles},
		{"POST /v1/rubrics/{use}", s.createRubricFile},
		{"PUT /v1/rubrics/{use}/{file}", s.saveRubricFile},
		{"DELETE /v1/rubrics/{use}/{file}", s.deleteRubricFile},
		{"PUT /v1/rubrics/{use}/{file}/enabled", s.enableRubricFile},
		{"POST /v1/viewing", s.viewing},
		{"GET /v1/sessions", s.listSessions},
		{"POST /v1/sessions", s.createSession},
		{"POST /v1/sessions/preflight", s.preflight},
		{"GET /v1/sessions/stats", s.sessionListStats},
		{"GET /v1/sessions/{id}", s.getSession},
		{"POST /v1/sessions/{id}/state", s.sessionState},
		{"POST /v1/sessions/{id}/rename", s.rename},
		{"POST /v1/sessions/{id}/pin", s.pin},
		{"POST /v1/sessions/{id}/private", s.setPrivate},
		{"POST /v1/sessions/{id}/kill", s.kill},
		{"POST /v1/sessions/{id}/close", s.close},
		{"POST /v1/sessions/{id}/remove", s.remove},
		{"GET /v1/sessions/{id}/attach", s.attach},
		{"POST /v1/sessions/{id}/mode", s.setMode},
		{"POST /v1/sessions/{id}/chrome", s.setChrome},
		{"GET /v1/sessions/{id}/chat", s.chatGet},
		{"GET /v1/sessions/{id}/chat/messages", s.chatMessages},
		{"POST /v1/sessions/{id}/chat/send", s.chatSend},
		{"POST /v1/sessions/{id}/chat/interrupt", s.chatInterrupt},
		{"POST /v1/sessions/{id}/chat/permission-mode", s.chatPermissionMode},
		{"POST /v1/sessions/{id}/chat/permission", s.chatPermission},
		{"GET /v1/sessions/{id}/git", s.git},
		{"GET /v1/sessions/{id}/diff", s.diff},
		{"POST /v1/sessions/{id}/ship/text", s.shipText},
		{"POST /v1/sessions/{id}/ship", s.ship},
		{"POST /v1/sessions/{id}/merge", s.merge},
		{"POST /v1/sessions/{id}/pr", s.pr},
		{"GET /v1/sessions/{id}/activity", s.activity},
		{"POST /v1/sessions/{id}/summary", s.sessionSummary},
		{"POST /v1/sessions/{id}/model", s.changeModel},
		{"POST /v1/sessions/{id}/retry", s.retry},
		{"POST /v1/sessions/{id}/resize", s.resize},
		{"DELETE /v1/sessions/{id}", s.remove},
		{"DELETE /v1/history/{id}", s.forget},
		{"POST /v1/models/default", s.setDefaultModel},
		{"POST /v1/repos/active", s.setActiveRepo},
		{"POST /v1/todos/{id}", s.updateTodo},
		{"POST /v1/todos/{id}/run", s.runTodo},
		{"POST /v1/todos/{id}/issue", s.createTodoIssue},
		{"POST /v1/todos/sync", s.syncTodos},
		{"POST /v1/tools/{tool}/set", s.setTool},
		{"POST /v1/tools/{tool}/remove", s.removeTool},
		{"POST /v1/tools/{tool}/check", s.checkToolByPath},
		{"POST /v1/schemes/use", s.useScheme},
		{"POST /v1/meetings/import", s.importMeetings},
		{"GET /v1/history", s.history},
		{"POST /v1/history/{id}/reopen", s.reopen},
		{"POST /v1/history/{id}/forget", s.forget},
		{"GET /v1/repos", s.repos},
		{"PATCH /v1/repos/{name}", s.patchRepo},
		{"PATCH /v1/repos/{name}/deploy", s.setRepoDeploy},
		{"POST /v1/repos", s.addRepo},
		{"DELETE /v1/repos/{name}", s.removeRepo},
		{"GET /v1/repos/{name}/branches", s.branches},
		{"GET /v1/repos/{name}/prs", s.repoPRs},
		{"GET /v1/models", s.models},
		{"POST /v1/models/refresh", s.models},
		{"GET /v1/prompts", s.prompts},
		{"POST /v1/prompts", s.savePrompt},
		{"DELETE /v1/prompts/{id}", s.deletePrompt},
		{"GET /v1/shell/history", s.shellHistory},
		{"POST /v1/shell/history", s.addShellHistory},
		{"POST /v1/limits", s.reportLimits},
		{"GET /v1/budget", s.budget},
		{"POST /v1/budget/check", s.budget},
		{"GET /v1/usage", s.budget},
		{"GET /v1/cost", s.cost},
		{"POST /v1/usage/ingest", s.usageIngest},
		{"GET /v1/settings", s.getSettings},
		{"POST /v1/settings", s.setSettingKickingCloud},
		{"GET /v1/doctor", s.doctor},
		{"GET /v1/analytics", s.analytics},
		{"GET /v1/analytics/schema", s.analyticsSchema},
		{"GET /v1/analytics/explore", s.analyticsExplore},
		{"GET /v1/analytics/business", s.analyticsBusiness},
		{"GET /v1/analytics/delivery", s.analyticsDelivery},
		{"GET /v1/analytics/quality", s.analyticsQuality},
		{"POST /v1/analytics/import", s.analyticsImport},
		{"GET /v1/meetings", s.meetings},
		{"POST /v1/meetings", s.importMeetings},
		{"DELETE /v1/meetings", s.clearMeetings},
		{"GET /v1/todos", s.todos},
		{"GET /v1/todos/tags", s.todoTags},
		{"POST /v1/todos", s.saveTodo},
		{"DELETE /v1/todos/{id}", s.deleteTodo},
		{"GET /v1/schemes", s.schemes},
		{"POST /v1/schemes", s.saveScheme},
		{"DELETE /v1/schemes/{name}", s.deleteScheme},
		{"POST /v1/schemes/check", s.checkScheme},
		{"POST /v1/schemes/describe", s.describeScheme},
		{"GET /v1/tools", s.toolsList},
		{"POST /v1/tools/{tool}/install", s.installTool},
		{"GET /v1/setup", s.setupStatus},
		{"POST /v1/setup/jobs", s.setupStartJob},
		{"GET /v1/setup/jobs/{id}", s.setupJob},
		{"POST /v1/setup/finish", s.setupFinish},
		{"POST /v1/tools/check", s.checkTool},
		{"POST /v1/issues", s.issue},
		{"POST /v1/terminals", s.terminal},
		{"GET /v1/terminals/{id}/attach", s.attachTerminal},
		{"GET /v1/update", s.updateInfo},
		{"POST /v1/update/install", s.updateInstall},
		{"GET /v1/worktrees", s.worktrees},
		{"POST /v1/worktrees/prune", s.pruneWorktrees},
		{"POST /v1/worktrees/remove", s.removeWorktree},
		{"POST /v1/memory/search", s.memSearch},
		{"POST /v1/memory/ingest", s.memIngest},
		{"GET /v1/memory/sources", s.memSources},
		{"GET /v1/memory/status", s.memStatus},
		{"POST /v1/memory/explore", s.memExplore},
		{"GET /v1/memory/review", s.memReview},
		{"POST /v1/memory/tidy", s.memTidy},
		{"POST /v1/hooks/{event}", s.memHook},
		{"POST /v1/memory/call", s.memCall},
		{"GET /v1/work", s.listWork},
		{"POST /v1/work", s.createWork},
		{"GET /v1/work/policy", s.workPolicy},
		{"POST /v1/work/call", s.workCall},
		{"POST /v1/work/tools", s.workTools},
		{"GET /v1/work/questions", s.allWorkQuestions},
		{"GET /v1/work/{id}/questions", s.workQuestions},
		{"GET /v1/work/events", s.allJobEvents},
		{"GET /v1/work/summaries", s.jobSummaries},
		{"GET /v1/work/{id}/events", s.workJobEvents},
		{"GET /v1/work/routing", s.getRouting},
		{"POST /v1/work/routing", s.saveRouting},
		{"POST /v1/work/routing/simulate", s.simulateRouting},
		{"GET /v1/work/{id}/graph", s.workGraph},
		{"POST /v1/work/{id}/pieces/{piece}/route", s.workPieceRoute},
		{"GET /v1/work/{id}/pieces/{piece}/reviews", s.workPieceReviews},
		{"POST /v1/work/{id}/pieces/{piece}/retry", s.workPieceRetry},
		{"POST /v1/work/{id}/pieces/{piece}/skip", s.workPieceSkip},
		{"POST /v1/work/{id}/pr/retry", s.workPRRetry},
		{"GET /v1/work/{id}/pr", s.workPR},
		{"GET /v1/work/{id}/prs", s.workPRs},
		{"POST /v1/work/{id}/pr/ready", s.workPRReady},
		{"POST /v1/work/{id}/pr/merge", s.workPRMerge},
		{"POST /v1/work/{id}/pr/merge/cancel", s.workPRMergeCancel},
		{"POST /v1/work/{id}/mend", s.workMend},
		{"POST /v1/mend", s.mend},
		{"GET /v1/work/{id}/bugs", s.workBugs},
		{"POST /v1/work/{id}/bugs", s.fileBug},
		{"GET /v1/links", s.listLinks},
		{"GET /v1/links/graph", s.linkGraph},
		{"POST /v1/links", s.createLink},
		{"POST /v1/links/{id}/confirm", s.confirmLink},
		{"DELETE /v1/links/{id}", s.deleteLink},
		{"GET /v1/bugs", s.listBugs},
		{"POST /v1/bugs", s.reportBug},
		{"PATCH /v1/bugs/{id}", s.patchBug},
		{"POST /v1/bugs/{id}/start", s.startBugFix},
		{"POST /v1/bugs/{id}/reopen", s.reopenBug},
		{"POST /v1/bugs/{id}/deployed", s.markDeployed},
		{"GET /v1/work/{id}", s.getWork},
		{"GET /v1/work/{id}/entries", s.workEntries},
		{"GET /v1/work/{id}/chat", s.workChat},
		{"POST /v1/work/{id}/chat/read", s.workChatRead},
		{"GET /v1/work/{id}/plans", s.workPlans},
		{"GET /v1/work/{id}/plans/{version}", s.workPlan},
		{"POST /v1/work/{id}/autonomy", s.workAutonomy},
		{"POST /v1/work/{id}/answer", s.workAnswer},
		{"POST /v1/work/{id}/message", s.workMessage},
		{"POST /v1/work/{id}/approve", s.workApprove},
		{"POST /v1/work/{id}/reject", s.workReject},
		{"POST /v1/work/{id}/errand-requests/{entry}", s.workErrandDecide},
		{"POST /v1/work/{id}/pause", s.workPause},
		{"POST /v1/work/{id}/resume", s.workResume},
		{"POST /v1/work/{id}/cancel", s.workCancel},
		{"POST /v1/work/{id}/close", s.workClose},
		{"POST /v1/work/{id}/restart", s.workRestart},
		{"POST /v1/work/{id}/cap", s.workCap},
		{"POST /v1/work/{id}/handoff-session", s.workHandoffSession},
		{"GET /v1/cloud", s.cloudStatus},
		{"GET /v1/cloud/telemetry", s.cloudTelemetry},
		{"POST /v1/cloud/signin", s.cloudSignIn},
		{"POST /v1/cloud/signin/poll", s.cloudSignInPoll},
		{"POST /v1/cloud/signout", s.cloudSignOut},
		{"POST /v1/cloud/repos", s.cloudSetRepo},
		{"GET /v1/cloud/records", s.cloudRecords},
		{"POST /v1/cloud/commands", s.cloudSendCommand},
		{"GET /v1/cloud/presence", s.cloudPresence},
		{"GET /v1/cloud/commands/{owner}/{name}/{cid}", s.cloudCommand},
		{"GET /v1/cloud/approvals", s.cloudApprovals},
		{"POST /v1/cloud/approvals", s.cloudApprove},
		{"POST /v1/cloud/share", s.cloudShare},
		{"GET /v1/openapi.json", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(OpenAPI())
		}},
	}
}

func (s *Server) routes(mux *http.ServeMux) {
	for _, rt := range s.routeTable() {
		mux.HandleFunc(rt.pattern, rt.handler)
	}
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, HealthReply{OK: true, Version: version.Version, APIVersion: 1, QuitPending: s.idleQuit.Load()})
}

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "stream unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	ch, unsub := s.bus.Subscribe()
	defer unsub()
	s.apps.Add(1)
	defer s.apps.Add(-1)
	fmt.Fprintf(w, "data: {\"type\":\"hello\"}\n\n")
	flusher.Flush()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.quit:
			// Flush anything already queued (notably the "quit" event).
			for {
				select {
				case ev, ok := <-ch:
					if !ok {
						return
					}
					raw, _ := json.Marshal(ev)
					fmt.Fprintf(w, "data: %s\n\n", raw)
					flusher.Flush()
				default:
					return
				}
			}
		case ev, ok := <-ch:
			if !ok {
				return
			}
			raw, _ := json.Marshal(ev)
			fmt.Fprintf(w, "data: %s\n\n", raw)
			flusher.Flush()
		}
	}
}

func (s *Server) quitHandler(w http.ResponseWriter, r *http.Request) {
	var req QuitRequest
	if r.ContentLength != 0 {
		if err := readJSON(r, &req); err != nil && err != io.EOF {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	switch req.When {
	case "", "now":
		writeJSON(w, http.StatusOK, QuitReply{OK: true})
		go s.shutdown()
	case "idle":
		busy := s.sess.Busy()
		if busy == 0 {
			writeJSON(w, http.StatusOK, QuitReply{OK: true})
			go s.shutdown()
			return
		}
		s.idleQuit.Store(true)
		slog.Info("quit scheduled", "busy", busy)
		writeJSON(w, http.StatusOK, QuitReply{OK: true, Pending: true, Busy: busy})
	case "cancel":
		s.cancelIdleQuit("request")
		writeJSON(w, http.StatusOK, QuitReply{OK: true})
	default:
		writeErr(w, http.StatusBadRequest, "when must be now, idle or cancel")
	}
}

// checkIdleQuit stops the daemon once a scheduled quit has nothing left to wait for.
func (s *Server) checkIdleQuit() {
	if s.idleQuit.Load() && s.sess.Busy() == 0 {
		if s.idleQuit.CompareAndSwap(true, false) {
			slog.Info("sessions idle; quitting")
			go s.shutdown()
		}
	}
}

// cancelIdleQuit drops a scheduled quit; anything that shows the user wants
// the daemon running calls it.
func (s *Server) cancelIdleQuit(reason string) {
	if s.idleQuit.Swap(false) {
		slog.Info("quit when idle cancelled", "reason", reason)
	}
}

// ViewingRequest is POST /v1/viewing: what a client shows now.
type ViewingRequest struct {
	// IDs are the sessions on screen.
	IDs []string `json:"ids"`
	// WorkIDs are the work items whose request page is on screen; their viewed minutes are
	// attributed to the work.
	WorkIDs []string `json:"work_ids"`
	// Cloud are other machines' synced items on screen (a teammate's page), announced to the
	// cloud as presence.
	Cloud []CloudViewItem `json:"cloud"`
}

func (s *Server) viewing(w http.ResponseWriter, r *http.Request) {
	var body ViewingRequest
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	for i, it := range body.Cloud {
		var err error
		if body.Cloud[i], err = checkCloudViewItem(it); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	s.sess.SetViewing(body.IDs)
	s.sess.SetViewingWork(body.WorkIDs)
	s.cloudViews.show(body.Cloud, s.sess.Now())
	s.prWatch.setViewed(body.WorkIDs, time.Now())
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) attach(w http.ResponseWriter, r *http.Request) {
	proc, err := s.sess.Attach(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	s.stream(w, r, proc, r.PathValue("id"), true)
}

func (s *Server) attachTerminal(w http.ResponseWriter, r *http.Request) {
	proc, err := s.sess.Terminal(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	s.stream(w, r, proc, "", false)
}

func (s *Server) stream(w http.ResponseWriter, r *http.Request, proc interface {
	Attach() ([]byte, <-chan []byte, func())
	Write([]byte) error
	Resize(int, int) error
	Exited() (bool, int)
}, sessionID string, countInput bool) {
	if r.Header.Get("Upgrade") != "guild-terminal" {
		writeErr(w, http.StatusUpgradeRequired, "Upgrade: guild-terminal required")
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "hijack unsupported")
		return
	}
	conn, bufrw, err := hj.Hijack()
	if err != nil {
		return
	}
	defer conn.Close()
	_, _ = bufrw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: guild-terminal\r\nConnection: Upgrade\r\n\r\n")
	var mu sync.Mutex
	send := func(typ byte, p []byte) {
		mu.Lock()
		defer mu.Unlock()
		_ = frames.Write(bufrw, typ, p)
		_ = bufrw.Flush()
	}
	// A client that knows its size says so in the request. Fit the PTY and the
	// screen model to it before the snapshot is taken, so the snapshot is drawn at
	// the viewer's own size and the viewer never has to reflow it (reflowing a
	// full-screen app's screen is what garbled it).
	hello := false
	if c, rw, ok := querySize(r); ok {
		_ = proc.Resize(c, rw)
		hello = true
	}
	// Tell the client the size the snapshot was drawn at.
	if sz, ok := proc.(interface{ Size() (int, int) }); ok {
		cols, rows := sz.Size()
		send('Z', frames.ResizePayload(cols, rows))
	}
	snap, chunks, unsub := proc.Attach()
	defer unsub()
	send('S', snap)
	go func() {
		for chunk := range chunks {
			for len(chunk) > 0 {
				n := len(chunk)
				if n > frames.OutChunk {
					n = frames.OutChunk
				}
				send('O', chunk[:n])
				chunk = chunk[n:]
			}
		}
		exited, code := proc.Exited()
		if !exited {
			// Detached for falling behind: hang up so the client reconnects
			// and replays, rather than telling it the process ended.
			conn.Close()
			return
		}
		send('X', frames.ExitPayload(code))
	}()
	sized := hello
	if hello {
		// The app repaints its live area at the size it now has.
		if rd, ok := proc.(interface{ Redraw() }); ok {
			rd.Redraw()
		}
	}
	for {
		typ, payload, err := frames.Read(bufrw)
		if err != nil {
			return
		}
		switch typ {
		case 'I':
			_ = proc.Write(payload)
			if countInput {
				s.sess.NoteInput(sessionID)
			}
		case 'R':
			cols, rows, err := frames.ParseResize(payload)
			if err == nil {
				_ = proc.Resize(cols, rows)
				// The replayed snapshot was drawn before the client knew its
				// size. Have the app repaint so the screen (input box included)
				// matches, even when the PTY size did not change.
				if !sized {
					sized = true
					if rd, ok := proc.(interface{ Redraw() }); ok {
						rd.Redraw()
					}
				}
			}
		}
	}
}

// querySize reads the viewer's size from ?cols=&rows=.
func querySize(r *http.Request) (cols, rows int, ok bool) {
	c, err1 := strconv.Atoi(r.URL.Query().Get("cols"))
	rw, err2 := strconv.Atoi(r.URL.Query().Get("rows"))
	if err1 != nil || err2 != nil || c <= 0 || rw <= 0 || c > 1000 || rw > 1000 {
		return 0, 0, false
	}
	return c, rw, true
}

// maxJSONBody is the largest request body readJSON reads.
const maxJSONBody = 2 << 20

func readJSON(r *http.Request, dest any) error {
	return readJSONLimit(r, dest, maxJSONBody)
}

// readJSONLimit decodes a JSON body of at most limit bytes. A longer body is an explicit
// error, not a truncated decode that fails with a confusing message.
func readJSONLimit(r *http.Request, dest any, limit int64) error {
	defer r.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		return err
	}
	if int64(len(raw)) > limit {
		return errors.New("request body too large")
	}
	if err := json.NewDecoder(bytes.NewReader(raw)).Decode(dest); err != nil && err != io.EOF {
		return err
	}
	return nil
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

// migrateCursor runs once at startup: when Grok Build is not installed but Cursor
// Agent is, it ports Cursor Agent with `cursor-agent upgrade`. With neither
// installed it does nothing; the Tools pane and setup offer to install Grok Build.
func (s *Server) migrateCursor() {
	if os.Getenv("GUILD_NO_CURSOR_MIGRATE") == "1" {
		return
	}
	cfg, _ := s.store.LoadConfig()
	if _, err := agents.Find(agents.Grok, cfg.GrokPath); err == nil {
		return
	}
	cursor := agents.CursorAgent()
	if cursor == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	go func() {
		select {
		case <-s.quit:
			cancel()
		case <-ctx.Done():
		}
	}()
	cmd := exec.CommandContext(ctx, cursor, "upgrade")
	_ = cmd.Run()
	agents.ForgetCached()
}
