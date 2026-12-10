package session

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nickreck/agentctl/internal/githubx"
	"github.com/nickreck/agentctl/internal/gitx"
	"github.com/nickreck/agentctl/internal/id"
	"github.com/nickreck/agentctl/internal/provider"
	"github.com/nickreck/agentctl/internal/store"
	"github.com/nickreck/agentctl/internal/supervisor"
	"github.com/nickreck/agentctl/internal/usage"
)

type ConflictError struct {
	Branch string
	Path   string
}

func (e *ConflictError) Error() string {
	return fmt.Sprintf("branch %s is already checked out at %s. Create a new branch from it, or choose a branch that is not checked out.", e.Branch, e.Path)
}

func (e *ConflictError) Unwrap() error { return gitx.ErrBranchInUse }

type CreateRequest struct {
	RepoPath    string
	StartBranch string
	UseExisting bool
	Provider    string
	Model       string
	Name        string
	Width       int
	Height      int
}

type PRRequest struct {
	Title string
	Body  string
	Base  string
	Push  bool
}

type View struct {
	Session store.Session
	PR      *store.PullRequest
	Spend   usage.Totals
	Log     string
	// Screen is the agent's visible terminal while it runs. Log is the fallback.
	Screen string
}

type Service struct {
	Store      *store.Store
	Providers  *provider.Registry
	Supervisor supervisor.Supervisor
	GitHub     githubx.Client
	Prices     usage.Table
	Paths      struct{ Worktrees, Sessions string }
	Now        func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) Create(ctx context.Context, req CreateRequest) (store.Session, error) {
	repo, err := gitx.Discover(req.RepoPath)
	if err != nil {
		return store.Session{}, err
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return store.Session{}, fmt.Errorf("session name is required")
	}
	model := strings.TrimSpace(req.Model)
	if model == "" {
		return store.Session{}, fmt.Errorf("model is required")
	}
	p, ok := s.Providers.Get(req.Provider)
	if !ok {
		return store.Session{}, fmt.Errorf("unknown provider %q", req.Provider)
	}
	base := req.StartBranch
	if base == "" {
		base, err = gitx.DefaultBranch(ctx, repo.Root)
		if err != nil {
			return store.Session{}, err
		}
	}
	sessionID, err := id.New()
	if err != nil {
		return store.Session{}, err
	}
	providerSession, err := id.UUID()
	if err != nil {
		return store.Session{}, err
	}
	branch := base
	created := false
	if !req.UseExisting {
		branch = BranchName(name, sessionID)
		exists, err := gitx.BranchExists(ctx, repo.Root, branch)
		if err != nil {
			return store.Session{}, err
		}
		if exists {
			branch = branch + "-" + sessionID[:4]
		}
		created = true
	} else if path, checked, err := gitx.BranchCheckedOut(ctx, repo.Root, branch); err != nil {
		return store.Session{}, err
	} else if checked {
		return store.Session{}, &ConflictError{Branch: branch, Path: path}
	}
	dest := filepath.Join(s.Paths.Worktrees, repo.Name, sessionID)
	if err := gitx.AddWorktree(ctx, gitx.AddRequest{
		Root: repo.Root, Dest: dest, Branch: branch, Base: base, Create: created,
	}); err != nil {
		return store.Session{}, err
	}
	sessionDir := filepath.Join(s.Paths.Sessions, sessionID)
	if err := os.MkdirAll(sessionDir, 0o755); err != nil {
		return store.Session{}, err
	}
	now := s.now()
	sess := store.Session{
		ID: sessionID, Name: name, RepoPath: repo.Root, RepoName: repo.Name, BaseBranch: base,
		Branch: branch, BranchCreated: created, WorktreePath: dest, Provider: p.ID(), Model: model,
		Status: store.StatusInitializing, Activity: "creating worktree", TmuxName: "agentctl-" + sessionID,
		LogPath: filepath.Join(sessionDir, "agent.log"), ExitPath: filepath.Join(sessionDir, "exit"),
		ProviderSession: providerSession, CreatedAt: now, UpdatedAt: now,
	}
	if err := s.Store.InsertSession(sess); err != nil {
		return store.Session{}, err
	}
	if err := s.launch(ctx, p, sess, req.Width, req.Height); err != nil {
		sess.Status = store.StatusFailed
		sess.Activity = err.Error()
		sess.UpdatedAt = s.now()
		_ = s.Store.UpdateSession(sess)
		return sess, err
	}
	return s.Store.Session(sessionID)
}

func (s *Service) launch(ctx context.Context, p provider.Provider, sess store.Session, width, height int) error {
	cmd, err := p.Command(sess.Model, sess.WorktreePath, sess.ProviderSession, sess.Name)
	if err != nil {
		return err
	}
	scriptPath := filepath.Join(filepath.Dir(sess.LogPath), "run.sh")
	err = s.Supervisor.Start(ctx, supervisor.Spec{
		Name: sess.TmuxName, ScriptPath: scriptPath,
		Script:  supervisor.Script(sess.WorktreePath, sess.ExitPath, cmd.Args),
		LogPath: sess.LogPath, Title: sess.Name, Width: width, Height: height,
	})
	if err != nil {
		return err
	}
	sess.Status = store.StatusRunning
	sess.Activity = "agent started"
	sess.UpdatedAt = s.now()
	return s.Store.UpdateSession(sess)
}

func (s *Service) Start(ctx context.Context, sessionID string) error {
	sess, err := s.Store.Session(sessionID)
	if err != nil {
		return err
	}
	running, err := s.Supervisor.Running(ctx, sess.TmuxName)
	if err != nil {
		return err
	}
	if running {
		return nil
	}
	p, ok := s.Providers.Get(sess.Provider)
	if !ok {
		return fmt.Errorf("unknown provider %q", sess.Provider)
	}
	return s.launch(ctx, p, sess, 0, 0)
}

// noteActivity sets working or waiting from the live pane. It leaves sessions
// whose tmux has already exited for Refresh to classify.
func (s *Service) noteActivity(ctx context.Context, sess *store.Session) {
	if sess.DeletedAt != nil || sess.ArchivedAt != nil || !Live(sess.Status) {
		return
	}
	running, err := s.Supervisor.Running(ctx, sess.TmuxName)
	if err != nil || !running {
		return
	}
	title, _ := s.Supervisor.Title(ctx, sess.TmuxName)
	screen := ""
	if !strings.Contains(strings.ToLower(title), "waiting") && !strings.Contains(strings.ToLower(title), "working") {
		screen, _ = s.Supervisor.Capture(ctx, sess.TmuxName)
	}
	status, activity := ActivityFromPane(title, screen)
	if status == sess.Status && activity == sess.Activity {
		return
	}
	sess.Status = status
	sess.Activity = activity
	sess.UpdatedAt = s.now()
	_ = s.Store.UpdateSession(*sess)
}

// Screen captures the agent's terminal when its tmux session is running.
func (s *Service) Screen(ctx context.Context, sessionID string, width, height int) (string, error) {
	sess, err := s.Store.Session(sessionID)
	if err != nil {
		return "", err
	}
	running, err := s.Supervisor.Running(ctx, sess.TmuxName)
	if err != nil || !running {
		return "", err
	}
	if width > 0 && height > 0 {
		_ = s.Supervisor.Resize(ctx, sess.TmuxName, width, height)
	}
	return s.Supervisor.Capture(ctx, sess.TmuxName)
}

// TmuxName returns the tmux session that runs the agent, if it is running.
func (s *Service) TmuxName(ctx context.Context, sessionID string) (string, error) {
	sess, err := s.Store.Session(sessionID)
	if err != nil {
		return "", err
	}
	running, err := s.Supervisor.Running(ctx, sess.TmuxName)
	if err != nil {
		return "", err
	}
	if !running {
		return "", fmt.Errorf("%s is not running", sess.Name)
	}
	return sess.TmuxName, nil
}

func (s *Service) List(includeArchived bool) ([]View, error) {
	sessions, err := s.Store.ListSessions(includeArchived)
	if err != nil {
		return nil, err
	}
	views := make([]View, 0, len(sessions))
	for _, sess := range sessions {
		s.noteActivity(context.Background(), &sess)
		view, err := s.decorate(sess)
		if err != nil {
			return nil, err
		}
		views = append(views, view)
	}
	return views, nil
}

func (s *Service) Open(ctx context.Context, sessionID string) (View, error) {
	if err := s.Refresh(ctx, sessionID); err != nil {
		return View{}, err
	}
	sess, err := s.Store.Session(sessionID)
	if err != nil {
		return View{}, err
	}
	return s.decorate(sess)
}

func (s *Service) Refresh(ctx context.Context, sessionID string) error {
	sess, err := s.Store.Session(sessionID)
	if err != nil {
		return err
	}
	if sess.DeletedAt != nil {
		return nil
	}
	p, ok := s.Providers.Get(sess.Provider)
	if !ok {
		return fmt.Errorf("unknown provider %q", sess.Provider)
	}
	raw, err := os.ReadFile(sess.LogPath)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if int64(len(raw)) < sess.LogOffset {
		sess.LogOffset = 0
		sess.LogPartial = ""
	}
	chunk := string(raw[sess.LogOffset:])
	chunk = sess.LogPartial + chunk
	lines := strings.Split(chunk, "\n")
	if !strings.HasSuffix(chunk, "\n") {
		sess.LogPartial = lines[len(lines)-1]
		lines = lines[:len(lines)-1]
	} else {
		sess.LogPartial = ""
	}
	sess.LogOffset = int64(len(raw))
	var logUsage []usage.Snapshot
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		for _, ev := range p.ParseLine(line, sess.Model) {
			if ev.Session != "" && sess.ProviderSession == "" {
				sess.ProviderSession = ev.Session
			}
			if ev.Status != "" && sess.Status != store.StatusStopped {
				sess.Status = ev.Status
			}
			if ev.Activity != "" {
				sess.Activity = store.Truncate(ev.Activity, 180)
			}
			if ev.Usage != nil {
				logUsage = append(logUsage, *ev.Usage)
			}
		}
	}
	collected, err := p.CollectUsage(ctx, provider.UsageInput{
		Worktree: sess.WorktreePath, Model: sess.Model, ProviderSession: sess.ProviderSession,
		TranscriptPath: sess.TranscriptPath, TranscriptOffset: sess.TranscriptOffset, Now: s.now(),
	})
	if err == nil {
		if collected.TranscriptPath != "" {
			sess.TranscriptPath = collected.TranscriptPath
			sess.TranscriptOffset = collected.TranscriptOffset
		}
		if len(collected.Snapshots) > 0 {
			logUsage = collected.Snapshots
		}
	}
	for _, snap := range logUsage {
		if snap.At.IsZero() {
			snap.At = s.now()
		}
		if _, err := usage.Apply(s.Store, sess.ID, sess.Provider, snap, s.Prices); err != nil {
			return err
		}
	}
	running, err := s.Supervisor.Running(ctx, sess.TmuxName)
	if err != nil {
		return err
	}
	if sess.Status != store.StatusStopped {
		if running {
			if sess.Status == store.StatusInitializing || sess.Status == store.StatusCompleted {
				sess.Status = store.StatusRunning
			}
		} else {
			code, ok, err := supervisor.ReadExit(sess.ExitPath)
			if err != nil {
				return err
			}
			if ok && code == 0 && sess.Status != store.StatusFailed {
				sess.Status = store.StatusCompleted
				if sess.Activity == "" || sess.Activity == "agent started" {
					sess.Activity = "agent exited"
				}
			} else if ok {
				sess.Status = store.StatusFailed
				sess.Activity = fmt.Sprintf("agent exited with status %d", code)
			} else if sess.Status == store.StatusRunning || sess.Status == store.StatusInitializing {
				sess.Status = store.StatusStopped
				sess.Activity = "tmux session ended"
			}
		}
	}
	sess.UpdatedAt = s.now()
	return s.Store.UpdateSession(sess)
}

func (s *Service) Send(ctx context.Context, sessionID, text string) error {
	text = strings.TrimRight(text, "\n")
	if strings.TrimSpace(text) == "" {
		return fmt.Errorf("input is empty")
	}
	sess, err := s.Store.Session(sessionID)
	if err != nil {
		return err
	}
	if err := s.Supervisor.Send(ctx, sess.TmuxName, text); err != nil {
		return err
	}
	sess.Status = store.StatusRunning
	sess.Activity = "input sent"
	sess.UpdatedAt = s.now()
	return s.Store.UpdateSession(sess)
}

func (s *Service) Stop(ctx context.Context, sessionID string) error {
	sess, err := s.Store.Session(sessionID)
	if err != nil {
		return err
	}
	if err := s.Supervisor.Stop(ctx, sess.TmuxName); err != nil {
		return err
	}
	sess.Status = store.StatusStopped
	sess.Activity = "stopped"
	sess.UpdatedAt = s.now()
	return s.Store.UpdateSession(sess)
}

func (s *Service) Archive(ctx context.Context, sessionID string) error {
	sess, err := s.Store.Session(sessionID)
	if err != nil {
		return err
	}
	running, err := s.Supervisor.Running(ctx, sess.TmuxName)
	if err != nil {
		return err
	}
	if running || sess.Status == store.StatusRunning {
		return fmt.Errorf("stop the session before archiving it")
	}
	now := s.now()
	sess.ArchivedAt = &now
	sess.UpdatedAt = now
	return s.Store.UpdateSession(sess)
}

func (s *Service) Delete(ctx context.Context, sessionID string) error {
	sess, err := s.Store.Session(sessionID)
	if err != nil {
		return err
	}
	running, err := s.Supervisor.Running(ctx, sess.TmuxName)
	if err != nil {
		return err
	}
	if running || sess.Status == store.StatusRunning || sess.Status == store.StatusWaiting || sess.Status == store.StatusApproval {
		return fmt.Errorf("stop the session before deleting it")
	}
	if !strings.HasPrefix(sess.WorktreePath, s.Paths.Worktrees) {
		return fmt.Errorf("refusing to delete a worktree agentctl does not own")
	}
	if err := gitx.RemoveWorktree(ctx, sess.RepoPath, sess.WorktreePath); err != nil {
		return err
	}
	now := s.now()
	sess.DeletedAt = &now
	sess.UpdatedAt = now
	sess.Activity = "deleted"
	return s.Store.UpdateSession(sess)
}

func (s *Service) GitStatus(ctx context.Context, sessionID string) (string, error) {
	sess, err := s.Store.Session(sessionID)
	if err != nil {
		return "", err
	}
	return gitx.Status(ctx, sess.WorktreePath)
}

func (s *Service) DiscoverPR(ctx context.Context, repoPath, branch string) (githubx.PullRequest, bool, error) {
	repo, err := gitx.Discover(repoPath)
	if err != nil {
		return githubx.PullRequest{}, false, err
	}
	return s.GitHub.PRForBranch(ctx, repo.Root, branch)
}

func (s *Service) AssociatePR(ctx context.Context, sessionID string, number int) error {
	sess, err := s.Store.Session(sessionID)
	if err != nil {
		return err
	}
	pr, err := s.GitHub.View(ctx, sess.WorktreePath, number)
	if err != nil {
		return err
	}
	repo, err := s.GitHub.Repository(ctx, sess.WorktreePath)
	if err != nil {
		repo = sess.RepoName
	}
	return s.Store.UpsertPullRequest(store.PullRequest{
		SessionID: sess.ID, Number: pr.Number, URL: pr.URL, Repository: repo,
		HeadBranch: pr.Head, BaseBranch: pr.Base, State: pr.State, SyncedAt: s.now(),
	})
}

func (s *Service) RefreshPR(ctx context.Context, sessionID string) error {
	pr, ok, err := s.Store.PullRequest(sessionID)
	if err != nil || !ok {
		return err
	}
	sess, err := s.Store.Session(sessionID)
	if err != nil {
		return err
	}
	next, err := s.GitHub.View(ctx, sess.WorktreePath, pr.Number)
	if err != nil {
		return err
	}
	pr.URL = next.URL
	pr.State = next.State
	pr.HeadBranch = next.Head
	pr.BaseBranch = next.Base
	pr.SyncedAt = s.now()
	return s.Store.UpsertPullRequest(pr)
}

func (s *Service) CreatePR(ctx context.Context, sessionID string, req PRRequest) (store.PullRequest, error) {
	sess, err := s.Store.Session(sessionID)
	if err != nil {
		return store.PullRequest{}, err
	}
	if strings.TrimSpace(req.Title) == "" {
		return store.PullRequest{}, fmt.Errorf("pull request title is required")
	}
	if req.Push {
		if err := gitx.Push(ctx, sess.WorktreePath); err != nil {
			return store.PullRequest{}, err
		}
	}
	base := req.Base
	if base == "" {
		base = sess.BaseBranch
	}
	pr, err := s.GitHub.Create(ctx, sess.WorktreePath, base, sess.Branch, req.Title, req.Body)
	if err != nil {
		return store.PullRequest{}, err
	}
	repo, err := s.GitHub.Repository(ctx, sess.WorktreePath)
	if err != nil {
		repo = sess.RepoName
	}
	record := store.PullRequest{
		SessionID: sess.ID, Number: pr.Number, URL: pr.URL, Repository: repo,
		HeadBranch: valueOr(pr.Head, sess.Branch), BaseBranch: valueOr(pr.Base, base),
		State: valueOr(pr.State, "open"), SyncedAt: s.now(),
	}
	if err := s.Store.UpsertPullRequest(record); err != nil {
		return store.PullRequest{}, err
	}
	sess.Activity = "pull request " + pr.URL
	sess.UpdatedAt = s.now()
	if err := s.Store.UpdateSession(sess); err != nil {
		return store.PullRequest{}, err
	}
	return record, nil
}

func (s *Service) Month(ctx context.Context, when time.Time) (usage.Summary, error) {
	loc := when.Location()
	start := time.Date(when.Year(), when.Month(), 1, 0, 0, 0, 0, loc)
	end := start.AddDate(0, 1, 0)
	events, err := s.Store.UsageBetween(start.UTC(), end.UTC())
	if err != nil {
		return usage.Summary{}, err
	}
	return usage.Summarize(filterMonth(events, start, end, loc), start, end, loc), nil
}

func (s *Service) Reconcile(ctx context.Context) error {
	sessions, err := s.Store.ListSessions(true)
	if err != nil {
		return err
	}
	for _, sess := range sessions {
		if err := s.Refresh(ctx, sess.ID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) decorate(sess store.Session) (View, error) {
	events, err := s.Store.UsageForSession(sess.ID)
	if err != nil {
		return View{}, err
	}
	view := View{Session: sess, Spend: usage.SessionTotals(events)}
	if pr, ok, err := s.Store.PullRequest(sess.ID); err != nil {
		return View{}, err
	} else if ok {
		view.PR = &pr
	}
	raw, err := os.ReadFile(sess.LogPath)
	if err != nil && !os.IsNotExist(err) {
		return View{}, err
	}
	if p, ok := s.Providers.Get(sess.Provider); ok {
		view.Log = provider.Display(p, tail(string(raw), 64*1024), sess.Model)
	} else {
		view.Log = tail(string(raw), 64*1024)
	}
	return view, nil
}

// BranchName is the branch a new session creates for its name.
func BranchName(name, sessionID string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		ok := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		if ok {
			b.WriteRune(r)
			dash = false
			continue
		}
		if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug == "" {
		slug = "session-" + sessionID[:4]
	}
	if len(slug) > 40 {
		slug = strings.Trim(slug[:40], "-")
	}
	return "agent/" + slug
}

func filterMonth(events []store.UsageEvent, start, end time.Time, loc *time.Location) []store.UsageEvent {
	var out []store.UsageEvent
	for _, ev := range events {
		local := ev.RecordedAt.In(loc)
		if !local.Before(start) && local.Before(end) {
			out = append(out, ev)
		}
	}
	return out
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}

func valueOr(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}

func IsConflict(err error) (*ConflictError, bool) {
	var conflict *ConflictError
	if errors.As(err, &conflict) {
		return conflict, true
	}
	return nil, false
}
