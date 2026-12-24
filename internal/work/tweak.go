package work

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"

	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
)

// Tweak rounds: while a commission built in pieces has its pull request open, the owner asks the
// master for changes. The master revises the plan, slices the new work into new pieces and calls
// submit_plan, which starts a round through the normal handoff gate. Builders make the new pieces on
// the pull request's own branch (the integration branch, fast-forwarded to origin first), and
// complete_work pushes the branch to the same pull request and returns the work to pr_open.

// Ledger kinds of tweak rounds; data.round numbers the round (1 for the first) and data.version is
// the plan version it builds.
const (
	// KindTweakStarted is a tweak round that started: its plan version was handed off.
	KindTweakStarted = "tweak_started"
	// KindTweakSynced is the integration branch brought up to date with origin before the round's
	// first builder (data.sha); once per round.
	KindTweakSynced = "tweak_synced"
	// KindTweakFinished is a round pushed to the pull request (data.sha, data.number).
	KindTweakFinished = "tweak_finished"
)

// buildPhase reports whether builders may be at work in the phase: implementing, verifying, or a
// tweak round.
func buildPhase(phase string) bool {
	return phase == PhaseImplementing || phase == PhaseVerifying || phase == PhaseTweaking
}

// tweakRound is one tweak round as the ledger records it.
type tweakRound struct {
	Number  int
	Version int
	// StartedID is the ledger entry that started it: pieces merged after it are the round's.
	StartedID int64
	// Synced says the integration branch was brought up to date for it.
	Synced bool
}

func tweakKey(kind, workID string, round int) string {
	return fmt.Sprintf("%s:%s:%d", kind, workID, round)
}

// tweakRounds is how many tweak rounds the work item has started.
func (s *Service) tweakRounds(workID string) (int, error) {
	es, err := s.Store.EntriesOfKind(workID, KindTweakStarted)
	if err != nil {
		return 0, fmt.Errorf("reading the tweak rounds: %w", err)
	}
	return len(es), nil
}

// openRound is the newest tweak round when it was not pushed to the pull request yet.
func (s *Service) openRound(workID string) (tweakRound, bool, error) {
	started, err := s.Store.EntriesOfKind(workID, KindTweakStarted)
	if err != nil || len(started) == 0 {
		return tweakRound{}, false, wrapRoundErr(err)
	}
	r := tweakRound{Number: len(started), StartedID: started[len(started)-1].ID}
	if v, ok := started[len(started)-1].Data["version"].(float64); ok {
		r.Version = int(v)
	}
	_, done, err := s.Store.EntryByIdem(tweakKey(KindTweakFinished, workID, r.Number))
	if err != nil || done {
		return tweakRound{}, false, wrapRoundErr(err)
	}
	if _, r.Synced, err = s.Store.EntryByIdem(tweakKey(KindTweakSynced, workID, r.Number)); err != nil {
		return tweakRound{}, false, wrapRoundErr(err)
	}
	return r, true, nil
}

func wrapRoundErr(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("reading the tweak round: %w", err)
}

// tweakRefusal says why plan version cannot start a tweak round on the work item's open pull
// request, or nil when it can.
func (s *Service) tweakRefusal(w store.Work, version int) error {
	if w.IntegrationBranch == "" {
		return errors.New("tweak rounds need work built in pieces; this work item was built by a single worker, so its pull request cannot be changed from here. Answer the owner with reply_owner")
	}
	for _, r := range s.MendRuns(w.ID) {
		if r.FinishedAt == nil {
			return fmt.Errorf("a Mend run (session %s) is working on the pull request: wait until you are told it finished, then submit_plan again", r.Session)
		}
	}
	g, ok, err := s.Store.GetGraph(w.ID, version)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("slice the tweak with submit_plan_graph first: keep the merged pieces under their ids and add new pieces for the change")
	}
	unbuilt, err := s.unbuiltPieces(w, g)
	if err != nil {
		return err
	}
	if len(unbuilt) == 0 {
		return errors.New("there is nothing new to build: revise the plan with update_plan (add a tweak round section), slice the change into new pieces with submit_plan_graph, then submit_plan")
	}
	ended := map[string]Deliverable{}
	for _, d := range s.PRDeliverables(w.ID) {
		if endedPhase(d.State) != "" {
			ended[d.Repo] = d
		}
	}
	for _, p := range unbuilt {
		if d, ok := ended[p.Repo]; ok {
			return fmt.Errorf("piece %s changes %s, whose pull request #%d is %s already, so nothing more can be pushed to it: leave that project out of the tweak round", p.ID, orDefault(p.Repo, w.Repo), d.Number, strings.ToLower(d.State))
		}
	}
	return nil
}

// unbuiltPieces are the pieces of graph g the executing graph has not merged or skipped.
func (s *Service) unbuiltPieces(w store.Work, g store.WorkGraph) ([]factory.Piece, error) {
	var graph factory.Graph
	if err := json.Unmarshal([]byte(g.GraphJSON), &graph); err != nil {
		return nil, fmt.Errorf("stored graph of %s is damaged: %w", w.ID, err)
	}
	gx, err := s.ExecGraph(w)
	if err != nil {
		return nil, err
	}
	done := map[string]bool{}
	if gx != nil {
		for _, r := range gx.Rows {
			done[r.ID] = factory.Done(r.Status)
		}
	}
	var out []factory.Piece
	for _, p := range graph.Pieces {
		if !done[p.ID] {
			out = append(out, p)
		}
	}
	return out, nil
}

// OpenPRs are the work item's pull requests that are still open, one per project.
func (s *Service) OpenPRs(workID string) []Deliverable {
	var out []Deliverable
	for _, d := range s.PRDeliverables(workID) {
		if endedPhase(d.State) == "" {
			out = append(out, d)
		}
	}
	return out
}

// roundPushes are the open pull requests a finished tweak round pushes to: those of the projects a
// piece of the round was merged in. Work in one project pushes its pull request, as before projects.
func (s *Service) roundPushes(w store.Work, r tweakRound) []Deliverable {
	open := s.OpenPRs(w.ID)
	if len(w.ExtraRepos) == 0 {
		return open
	}
	merged, _ := s.Store.EntriesOfKind(w.ID, KindPieceMerged)
	moved := map[string]bool{}
	for _, e := range merged {
		if e.ID > r.StartedID {
			moved[entryRepo(e)] = true
		}
	}
	var out []Deliverable
	for _, d := range open {
		if moved[d.Repo] {
			out = append(out, d)
		}
	}
	return out
}

// startTweak is handoff for a work item whose pull request is open: the plan version is approved
// and a tweak round starts. A waiting merge is withdrawn (the branch is about to change), and the
// whole-change reviewer of the last round is let go so the round gets a fresh one.
func (s *Service) startTweak(w *store.Work, version int, note string) error {
	if err := s.tweakRefusal(*w, version); err != nil {
		return conflict("%s", err.Error())
	}
	reqs := s.pendingMerges(w.ID)
	for _, repo := range slices.Sorted(maps.Keys(reqs)) {
		if err := s.withdrawMerge(*w, reqs[repo], "A tweak round started, so the waiting merge was withdrawn. Merge again once the round is pushed."); err != nil {
			return err
		}
	}
	started, err := s.tweakRounds(w.ID)
	if err != nil {
		return err
	}
	open := s.OpenPRs(w.ID)
	round, n, refs := started+1, 0, prRefs(*w, open)
	if len(open) > 0 {
		n = open[0].Number
	}
	if err := s.setPhaseWith(w, PhaseTweaking, note, func(x *store.Work) { x.ApprovedVersion, x.IntegrationReviewer = version, "" }); err != nil {
		return err
	}
	_, _, err = s.appendEntry(*w, store.WorkEntry{Kind: KindTweakStarted, FromRole: RoleSystem, ToRole: RoleManager, Title: fmt.Sprintf("Tweak round %d started", round),
		Body: fmt.Sprintf("Tweak round %d builds plan version %d on pull request %s. Builders start on the new pieces once the branch is up to date with GitHub; supervise them as before, then complete_work pushes the branch to the same pull request.", round, version, refs),
		Data: map[string]any{"round": round, "version": version, "number": n}, IdemKey: tweakKey(KindTweakStarted, w.ID, round)})
	return err
}

// tweakSynced records that the integration branch is up to date with origin for the open round, at
// sha: the round's builders may start.
func (s *Service) tweakSynced(workID string, round int, sha string) error {
	_, _, err := s.Record(workID, store.WorkEntry{Kind: KindTweakSynced, FromRole: RoleSystem, ToRole: RoleOwner, Title: "The pull request's branch is up to date",
		Body: fmt.Sprintf("Tweak round %d builds on %s, the pull request's branch as GitHub has it.", round, shortSHA(sha)),
		Data: map[string]any{"round": round, "sha": sha}, IdemKey: tweakKey(KindTweakSynced, workID, round)})
	return err
}

// tweakFinished records that the open round was pushed to the pull requests pushed, each at its
// project's integration tip.
func (s *Service) tweakFinished(w store.Work, r tweakRound, pushed []Deliverable) error {
	named := pushed
	if len(named) == 0 {
		named = s.OpenPRs(w.ID) // only projects new to the round changed: their pull requests were opened
	}
	var first Deliverable
	if len(named) > 0 {
		first = named[0]
	}
	refs, sha := prRefs(w, named), s.IntegrationTip(w, first.Repo)
	data := map[string]any{"round": r.Number, "version": r.Version, "number": first.Number, "sha": sha}
	body := fmt.Sprintf("The changes of tweak round %d are on pull request %s (at %s). CI runs again.", r.Number, refs, shortSHA(sha))
	if len(named) > 1 {
		prs := make([]map[string]any, len(named))
		for i, d := range named {
			prs[i] = withRepo(map[string]any{"number": d.Number, "sha": s.IntegrationTip(w, d.Repo)}, d.Repo)
		}
		data["prs"] = prs
		body = fmt.Sprintf("The changes of tweak round %d are on pull requests %s. CI runs again.", r.Number, refs)
	}
	_, _, err := s.Record(w.ID, store.WorkEntry{Kind: KindTweakFinished, FromRole: RoleSystem, ToRole: RoleOwner, Title: fmt.Sprintf("Tweak round %d pushed to pull request %s", r.Number, refs),
		Body: body, Data: data, IdemKey: tweakKey(KindTweakFinished, w.ID, r.Number)})
	return err
}

// syncRound brings the integration branch of each project with an open pull request up to date
// with origin before the open round's first builder starts, once per round (the ledger remembers it
// across restarts). It reports whether the round's builders may start. A failure (a diverged branch,
// no network) is told to the owner once and retried with a growing delay: nothing is ever reset or
// forced.
func (o *Orchestrator) syncRound(w *store.Work, st *runState) bool {
	svc := o.o.Service
	r, open, err := svc.openRound(w.ID)
	if err != nil {
		slog.Warn("work: reading the tweak round before syncing", "work", w.ID, "err", err)
		return false
	}
	if !open || r.Synced {
		return true
	}
	if o.o.Now().Before(st.syncNext) || !o.runnableNow(w.ID) {
		return false
	}
	repos := []string{""}
	if open := svc.OpenPRs(w.ID); len(open) > 0 {
		repos = make([]string, len(open))
		for i, d := range open {
			repos[i] = d.Repo
		}
	}
	var sha string
	for i, repo := range repos {
		got, err := o.o.Agents.SyncIntegration(*w, repo)
		if err != nil {
			slog.Warn("work: bringing the pull request's branch up to date", "work", w.ID, "repo", repo, "err", err)
			st.syncFails++
			st.syncNext = o.o.Now().Add(o.backoff(st.syncFails))
			_, _, _ = svc.Record(w.ID, store.WorkEntry{Kind: KindStalled, FromRole: RoleSystem, ToRole: RoleOwner, Title: "The tweak round cannot start",
				Body: fmt.Sprintf("Before tweak round %d, the branch %s could not be brought up to date with GitHub: %s. Nothing was reset or forced, and no builder started. Fix the branch (for example merge GitHub's commits into it by hand); the daemon keeps trying.",
					r.Number, branchIn(*w, repo, w.IntegrationBranch), err.Error()),
				Data: withRepo(map[string]any{"cause": "tweak_sync", "round": r.Number}, repo), IdemKey: tweakKey("stalled:tweaksync", w.ID, r.Number)})
			return false
		}
		if i == 0 {
			sha = got
		}
	}
	st.syncFails = 0
	if err := svc.tweakSynced(w.ID, r.Number, sha); err != nil {
		slog.Warn("work: recording the tweak round's sync", "work", w.ID, "err", err)
		return false
	}
	return true
}

// shipRound pushes a finished tweak round to the pull request of each project whose integration
// branch moved in it (roundPushes) and records it; it reports whether there is nothing (left) to
// push. A failure is told to the owner once per round and retried with a growing delay; a retry
// pushes again what was pushed already, which changes nothing.
func (o *Orchestrator) shipRound(w store.Work, st *runState) bool {
	svc := o.o.Service
	if svc == nil {
		return true
	}
	r, open, err := svc.openRound(w.ID)
	if err != nil {
		slog.Warn("work: reading the tweak round before pushing", "work", w.ID, "err", err)
		return false
	}
	if !open {
		return true
	}
	if o.o.Now().Before(st.pushNext) || o.closedNow(w.ID) {
		return false
	}
	pushes := svc.roundPushes(w, r)
	for _, d := range pushes {
		if err := o.updatePR(w, d, svc.CompletionLabels(w.ID)); err != nil {
			slog.Warn("work: pushing a tweak round to the pull request", "work", w.ID, "repo", d.Repo, "err", err)
			st.pushFails++
			st.pushNext = o.o.Now().Add(o.backoff(st.pushFails))
			_, _, _ = svc.Record(w.ID, store.WorkEntry{Kind: KindStalled, FromRole: RoleSystem, ToRole: RoleOwner, Title: "The tweak round could not be pushed",
				Body: fmt.Sprintf("Pushing tweak round %d to pull request %s failed: %s. The branch is safe: nothing was lost, rewritten or forced. The daemon keeps trying; if GitHub's copy of the branch has commits this one lacks, bring them together by hand first.", r.Number, prRef(w, d.Repo, d.Number), store.Excerpt(err.Error(), 400)),
				Data: withRepo(map[string]any{"cause": "tweak_push", "round": r.Number}, d.Repo), IdemKey: tweakKey("stalled:tweakpush", w.ID, r.Number)})
			return false
		}
	}
	st.pushFails = 0
	if err := svc.tweakFinished(w, r, pushes); err != nil {
		slog.Warn("work: recording a pushed tweak round", "work", w.ID, "err", err)
		return false
	}
	return true
}

// closeRoundSessions closes the builders and reviewers of a tweak round whose work closed before the
// round was pushed (the pull request was merged or closed, or the owner cancelled), and removes the
// integration worktree the round attached again.
func (o *Orchestrator) closeRoundSessions(w store.Work) {
	if o.o.Service == nil {
		return
	}
	_, open, err := o.o.Service.openRound(w.ID)
	if err != nil {
		slog.Warn("work: reading the tweak round of a work item that closed", "work", w.ID, "err", err)
		return
	}
	if !open {
		return
	}
	if w.IntegrationWorktree != "" {
		o.removeIntegrations(w)
	}
	for _, sid := range append(o.builderSessions(w), o.reviewerSessions(w)...) {
		if info := o.o.Agents.Info(sid); !info.Exists || info.Closed {
			continue
		}
		if err := o.o.Agents.Close(sid); err != nil {
			slog.Warn("work: closing a session of a tweak round whose work closed", "work", w.ID, "session", sid, "err", err)
		}
	}
}
