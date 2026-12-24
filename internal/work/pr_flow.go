package work

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/nickreck/guild/internal/store"
)

// The pull request flow after done: the daemon watches the work item's pull request and hands each
// snapshot to ObservePR, which moves the phase, writes the ledger (for the owner, the master and the
// PR-flow metrics) and says what the daemon should do next (start a Mend run, merge).

// CI states of a pull request, as internal/github's Rollup names them.
const (
	CIPassing = "passing"
	CIFailing = "failing"
	CIPending = "pending"
	CINone    = "none"
)

// GitHub pull request states.
const (
	PRStateOpen   = "OPEN"
	PRStateMerged = "MERGED"
	PRStateClosed = "CLOSED"
)

// NoChecksGrace is how long a draft pull request with no CI check waits, after it was opened or last
// pushed, before it counts as ready for the owner: checks can take a moment to be registered.
const NoChecksGrace = 2 * time.Minute

// MaxAutoMends is how many Mend runs red CI starts by itself for one work item. After that the owner
// is offered one; the owner's own Mend runs have no limit.
const MaxAutoMends = 2

// Ledger kinds of the pull request flow.
const (
	// KindPRPushed is a new head commit of the pull request (data.sha); data.opening marks the first
	// one seen, which the opening push made.
	KindPRPushed = "pr_pushed"
	// KindCIFailed and KindCIPassed are CI results of a head commit (data.sha), told to the master.
	KindCIFailed = "ci_failed"
	KindCIPassed = "ci_passed"
	// KindPRComments are comments, reviews and inline comments new since the last snapshot (data.ids),
	// told to the master.
	KindPRComments = "pr_comments"
	// KindPRReady is the owner marking the pull request ready for review (after GitHub accepted it).
	KindPRReady = "pr_ready"
	// KindMergeRequested is the owner's merge request: open (unresolved) while it waits.
	KindMergeRequested = "merge_requested"
	// KindMergeWaited is a waiting merge held by GitHub's merge state (data.state).
	KindMergeWaited = "merge_waited"
	// KindMergeBlocked is a merge that cannot happen: the branch conflicts (DIRTY).
	KindMergeBlocked = "merge_blocked"
	// KindMergeFailed is a merge GitHub refused.
	KindMergeFailed = "merge_failed"
	// KindMergeCancelled is a waiting merge withdrawn: by the owner, or because the pull request went
	// back to draft.
	KindMergeCancelled = "merge_cancelled"
	// KindMendStarted and KindMendFinished bracket one Mend run (data.session), told to the master.
	KindMendStarted  = "mend_started"
	KindMendFinished = "mend_finished"
	// KindPRMerged and KindPRClosed tell the master its pull request was merged or closed without
	// merging (data.number, data.state), just before it is closed with the work. Analytics reads the
	// final state from the deliverable_state entry (data.state) or from these kinds.
	KindPRMerged = "pr_merged"
	KindPRClosed = "pr_closed"
)

// Mend focuses: what a Mend run fixes.
const (
	MendFixBoth     = "both"
	MendFixCI       = "ci"
	MendFixComments = "comments"
)

// PRSnapshot is what the daemon read of a work item's pull request.
type PRSnapshot struct {
	// Repo is the project the pull request is in, as pieces name it: "" for the primary one.
	Repo   string
	Number int
	URL    string
	// State is OPEN, MERGED or CLOSED.
	State string
	Draft bool
	// HeadSHA is the commit the pull request's branch points at.
	HeadSHA string
	// CI is passing, failing, pending or none.
	CI string
	// FailingChecks name the checks that failed.
	FailingChecks []string
	// MergeState is GitHub's mergeStateStatus: CLEAN, HAS_HOOKS, BLOCKED, BEHIND, UNSTABLE, DIRTY or
	// UNKNOWN.
	MergeState string
	// Comments are the conversation comments, reviews and inline comments.
	Comments []PRComment
}

// PRComment is one comment, review or inline comment of a pull request.
type PRComment struct {
	ID     string
	Author string
	// Kind is comment, review or inline.
	Kind string
	Body string
	Path string
	URL  string
}

// PRObservation is what ObservePR asks of the daemon about the snapshot's pull request.
type PRObservation struct {
	// AutoMend: CI failed on the head commit, no Mend run worked on that commit or is open, and fewer
	// than MaxAutoMends automatic runs happened: start one and record it with MendStarted (with the
	// head commit). It is read from the ledger, so it stays true on later snapshots until a run for
	// the commit is recorded: a start that failed is retried.
	AutoMend bool
	// Merge: a merge is waiting and GitHub's merge state allows it now. Record a failure with
	// MergeFailed; the next snapshot sees a success.
	Merge bool
	// Ended: the pull request was merged or closed and so was every other one of the work item, so
	// the work item is closed now. The orchestrator closes the master; no pull request needs more
	// watching.
	Ended bool
}

// MergeRequest is the owner's waiting merge.
type MergeRequest struct {
	// Repo is the project of the pull request to merge, as pieces name it: absent for the primary one.
	Repo    string    `json:"repo,omitempty"`
	EntryID int64     `json:"entry_id"`
	At      time.Time `json:"at"`
	// State is the last merge state that held it ("" before the first snapshot).
	State string `json:"state,omitempty"`
}

// MendRun is one Mend run on the work item's pull request.
type MendRun struct {
	// Repo is the project of the pull request it works on, as pieces name it: absent for the primary one.
	Repo    string `json:"repo,omitempty"`
	Session string `json:"session"`
	// Auto says red CI started it; else the owner did.
	Auto bool `json:"auto"`
	// Fix is both, ci or comments.
	Fix        string     `json:"fix"`
	Model      string     `json:"model,omitempty"`
	Note       string     `json:"note,omitempty"`
	HeadSHA    string     `json:"head_sha,omitempty"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

// PROpened moves a completed work item whose draft pull request is recorded to pr_open, and tells the
// master it stays to answer the owner. The message is written before the phase moves, so a retry
// after a failure in between finishes the job.
func (s *Service) PROpened(workID string) error {
	defer s.lock(workID)()
	w, err := s.open(workID)
	if err != nil || w.Phase != PhaseDone {
		return err
	}
	ds := s.PRDeliverables(workID)
	if len(ds) == 0 {
		ds = []Deliverable{{}}
	}
	d, refs, urls := ds[0], prRefs(w, ds), prURLs(ds)
	pr := "pull request " + refs
	if len(ds) > 1 {
		pr = "pull requests " + refs
	}
	title, body, idem, note := "Draft "+pr+" is open", fmt.Sprintf("The draft %s is open: %s. %s", pr, urls, afterDoneText),
		"propened:"+workID, "draft "+pr+" opened"
	if len(ds) > 1 {
		title, body = "Draft "+pr+" are open", fmt.Sprintf("The draft %s are open: %s. %s", pr, urls, afterDoneText)
	}
	round, err := s.tweakRounds(workID)
	if err != nil {
		return err
	}
	if round > 0 {
		title, body = fmt.Sprintf("Tweak round %d is on %s", round, pr), fmt.Sprintf("The tweak was pushed to %s: %s. %s", pr, urls, afterDoneText)
		idem, note = fmt.Sprintf("propened:%s:round:%d", workID, round), fmt.Sprintf("tweak round %d pushed to %s", round, pr)
	}
	if _, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindDirective, FromRole: RoleSystem, ToRole: RoleManager, Title: title, Body: body,
		Data: map[string]any{"number": d.Number, "url": d.URL}, IdemKey: idem}); err != nil {
		return err
	}
	if err := s.setPhase(&w, PhasePROpen, note); err != nil {
		return err
	}
	s.changed(workID)
	return nil
}

// ObservePR takes one snapshot of one of the work item's pull requests (snap.Repo's). It acts only
// while the pull requests are open (pr_open, draft_ready, in_review, tweaking): it records new head
// commits, CI results and comments, moves the pull request's phase (in_review when not a draft;
// draft_ready when CI is green or there are no checks NoChecksGrace after the last push; pr_open
// otherwise) and the work item's (the least advanced of its open pull requests), decides about a
// waiting merge, and closes the work item once every pull request was merged (merged) or closed, one
// of them at least without merging (not_merged). During a tweak round the phase stays and nothing is
// merged or mended (only noteSnapshot). The same snapshot twice changes nothing the second time.
func (s *Service) ObservePR(workID string, snap PRSnapshot) (PRObservation, error) {
	defer s.lock(workID)()
	w, err := s.open(workID)
	if err != nil {
		return PRObservation{}, err
	}
	if !PRWatched(w.Phase) {
		return PRObservation{}, nil // done: the orchestrator is still opening it; before done there is none
	}
	if snap.Repo, err = PieceRepo(w, snap.Repo); err != nil {
		return PRObservation{}, err
	}
	before := s.lastEntryID(workID)
	var obs PRObservation
	switch state := strings.ToUpper(snap.State); {
	case state == PRStateMerged:
		obs.Ended, err = s.endPR(&w, snap, PhaseMerged)
	case state == PRStateClosed:
		obs.Ended, err = s.endPR(&w, snap, PhaseNotMerged)
	case w.Phase == PhaseTweaking:
		err = s.noteSnapshot(w, snap)
	default:
		obs, err = s.observeOpenPR(&w, snap)
	}
	if s.lastEntryID(workID) != before { // every change it makes is written to the ledger
		s.changed(workID)
	}
	if obs.Ended {
		s.wake(workID) // the orchestrator closes the master
	}
	return obs, err
}

// lastEntryID is the id of the work item's newest ledger entry (0 when it has none).
func (s *Service) lastEntryID(workID string) int64 {
	es, _ := s.Store.LastEntries(workID, 1)
	if len(es) == 0 {
		return 0
	}
	return es[len(es)-1].ID
}

// observeOpenPR is ObservePR for an open pull request.
func (s *Service) observeOpenPR(w *store.Work, snap PRSnapshot) (PRObservation, error) {
	var obs PRObservation
	if err := s.noteSnapshot(*w, snap); err != nil {
		return obs, err
	}
	obs.AutoMend = s.autoMendDue(w.ID, snap)
	own := s.prPhaseFor(*w, snap)
	if err := s.notePRPhase(*w, snap.Repo, own, snap.Number); err != nil {
		return obs, err
	}
	to := s.commissionPhase(*w, snap.Repo, own)
	if err := s.setPhase(w, to, prPhaseNote(to)); err != nil {
		return obs, err
	}
	req, waiting := s.pendingMerge(w.ID, snap.Repo)
	if !waiting {
		return obs, nil
	}
	if own != PhaseInReview {
		return obs, s.withdrawMerge(*w, req, "The pull request went back to draft, so the waiting merge was withdrawn.")
	}
	state := strings.ToUpper(snap.MergeState)
	switch state {
	case "CLEAN", "HAS_HOOKS":
		obs.Merge = true
	case "DIRTY":
		return obs, s.mergeBlocked(*w, req, snap)
	default:
		if state == "" {
			state = "UNKNOWN"
		}
		_, _, err := s.appendEntry(*w, store.WorkEntry{Kind: KindMergeWaited, FromRole: RoleSystem, ToRole: RoleManager, ReplyTo: req.EntryID,
			Title: "The merge is waiting: " + MergeStateText(state),
			Body:  fmt.Sprintf("The owner's merge of pull request %s waits: %s. It merges as soon as GitHub allows.", prRef(*w, snap.Repo, snap.Number), MergeStateText(state)),
			Data:  withRepo(map[string]any{"state": state, "request": req.EntryID, "number": snap.Number}, snap.Repo), IdemKey: fmt.Sprintf("mergewait:%d:%s", req.EntryID, state)})
		return obs, err
	}
	return obs, nil
}

// prPhaseFor is the phase an open pull request puts the work item in.
func (s *Service) prPhaseFor(w store.Work, snap PRSnapshot) string {
	if !snap.Draft {
		return PhaseInReview
	}
	switch snap.CI {
	case CIPassing:
		return PhaseDraftReady
	case CINone, "":
		if s.now().Sub(s.lastPush(w.ID, snap.Repo)) >= NoChecksGrace {
			return PhaseDraftReady
		}
	}
	return PhasePROpen
}

func prPhaseNote(phase string) string {
	switch phase {
	case PhaseDraftReady:
		return "the draft pull request is ready for the owner to look at"
	case PhaseInReview:
		return "the pull request is ready for review"
	}
	return "the draft pull request waits for CI"
}

// lastPush is when the pull request of a project was opened or last pushed: the grace for checks
// counts from it.
func (s *Service) lastPush(workID, repo string) time.Time {
	var at time.Time
	ds, _ := s.Store.EntriesOfKind(workID, KindDeliverable)
	for _, d := range ds {
		if entryRepo(d) == repo {
			at = d.At
			break
		}
	}
	pushes, _ := s.Store.EntriesOfKind(workID, KindPRPushed)
	for _, p := range pushes {
		if opening, _ := p.Data["opening"].(bool); !opening && entryRepo(p) == repo && p.At.After(at) {
			at = p.At
		}
	}
	return at
}

// noteSnapshot records what is new in the snapshot (the head commit, CI's result, comments), each of
// which reaches the master.
func (s *Service) noteSnapshot(w store.Work, snap PRSnapshot) error {
	if err := s.notePush(w, snap); err != nil {
		return err
	}
	if err := s.noteCI(w, snap); err != nil {
		return err
	}
	return s.noteComments(w, snap)
}

// notePush records a head commit not seen before.
func (s *Service) notePush(w store.Work, snap PRSnapshot) error {
	if snap.HeadSHA == "" {
		return nil
	}
	k := fmt.Sprintf("prpush:%s:%s", w.ID, snap.HeadSHA)
	if _, seen, _ := s.Store.EntryByIdem(k); seen {
		return nil
	}
	pushes, _ := s.Store.EntriesOfKind(w.ID, KindPRPushed)
	first := !slices.ContainsFunc(pushes, func(e store.WorkEntry) bool { return entryRepo(e) == snap.Repo })
	title := "New commits on the pull request"
	if first {
		title = "The pull request's first commit"
	}
	_, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindPRPushed, FromRole: RoleSystem, ToRole: RoleOwner, Title: title,
		Body: fmt.Sprintf("Pull request %s is at %s.", prRef(w, snap.Repo, snap.Number), shortSHA(snap.HeadSHA)),
		Data: withRepo(map[string]any{"sha": snap.HeadSHA, "number": snap.Number, "opening": first}, snap.Repo), IdemKey: k})
	return err
}

// noteCI records a CI result of the head commit when it differs from the last one recorded for that
// commit (a re-run can flip it either way) and tells the master. When the failure may not start an
// automatic Mend run because MaxAutoMends were used, the owner is offered one, once per commit.
func (s *Service) noteCI(w store.Work, snap PRSnapshot) error {
	if snap.HeadSHA == "" || (snap.CI != CIFailing && snap.CI != CIPassing) {
		return nil
	}
	kind := KindCIPassed
	if snap.CI == CIFailing {
		kind = KindCIFailed
	}
	prev := s.ciResults(w.ID, snap.HeadSHA)
	if len(prev) > 0 && prev[len(prev)-1].Kind == kind {
		return nil
	}
	sha, k := shortSHA(snap.HeadSHA), fmt.Sprintf("ci:%s:%s:%s:%d", w.ID, snap.HeadSHA, snap.CI, len(prev))
	data, ref := withRepo(map[string]any{"sha": snap.HeadSHA, "number": snap.Number}, snap.Repo), prRef(w, snap.Repo, snap.Number)
	if kind == KindCIPassed {
		_, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindCIPassed, FromRole: RoleSystem, ToRole: RoleManager, Title: "CI passed on " + sha,
			Body: fmt.Sprintf("CI passed on commit %s of pull request %s.", sha, ref), Data: data, IdemKey: k})
		return err
	}
	_, capped, next := s.mendCheck(w.ID, snap.Repo, snap.HeadSHA)
	if w.Phase == PhaseTweaking {
		capped, next = false, "A tweak round is building on the pull request, so no Mend run starts; the round's push runs CI again."
	}
	checks := "the checks"
	if len(snap.FailingChecks) > 0 {
		checks = strings.Join(snap.FailingChecks, ", ")
	}
	data["checks"] = snap.FailingChecks
	if _, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindCIFailed, FromRole: RoleSystem, ToRole: RoleManager, Title: "CI failed on " + sha,
		Body: fmt.Sprintf("CI failed on commit %s of pull request %s: %s. %s", sha, ref, checks, next), Data: data, IdemKey: k}); err != nil {
		return err
	}
	if !capped {
		return nil
	}
	return s.prDecision(w, snap.Repo, "mend_offer", "CI failed on the pull request. Start a Mend run?",
		fmt.Sprintf("CI failed on commit %s of pull request %s (%s). The %d automatic Mend runs are used up.", sha, ref, checks, MaxAutoMends),
		[]any{map[string]any{"label": "Start Mend", "description": "Start a Mend run that fixes the failing checks on the pull request."}},
		fmt.Sprintf("mendoffer:%s:%s", w.ID, snap.HeadSHA))
}

// ciResults are the CI entries (failed and passed) of one head commit, oldest first.
func (s *Service) ciResults(workID, sha string) []store.WorkEntry {
	failed, _ := s.Store.EntriesOfKind(workID, KindCIFailed)
	passed, _ := s.Store.EntriesOfKind(workID, KindCIPassed)
	var out []store.WorkEntry
	for _, e := range append(failed, passed...) {
		if e.Data["sha"] == sha {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// autoMendDue says whether the daemon should start an automatic Mend run now: CI's last recorded
// result for the head commit is a failure and mendCheck allows a run. It is read from the ledger on
// every snapshot, so a run the daemon failed to start (or record) is asked for again next time.
func (s *Service) autoMendDue(workID string, snap PRSnapshot) bool {
	if snap.HeadSHA == "" || snap.CI != CIFailing {
		return false
	}
	results := s.ciResults(workID, snap.HeadSHA)
	if len(results) == 0 || results[len(results)-1].Kind != KindCIFailed {
		return false
	}
	start, _, _ := s.mendCheck(workID, snap.Repo, snap.HeadSHA)
	return start
}

// mendCheck says whether red CI on sha of a project's pull request may start an automatic Mend run:
// not when a run (automatic or the owner's) already worked on that commit, not while a run is open
// on that pull request, and not once MaxAutoMends automatic runs happened on it (capped). next says
// what happens, for the master.
func (s *Service) mendCheck(workID, repo, sha string) (start, capped bool, next string) {
	auto, open, forSHA := 0, false, false
	for _, r := range s.MendRuns(workID) {
		if r.Repo != repo {
			continue
		}
		if r.Auto {
			auto++
		}
		open = open || r.FinishedAt == nil
		forSHA = forSHA || r.HeadSHA == sha
	}
	switch {
	case open:
		return false, false, "A Mend run is already working on the pull request."
	case forSHA:
		return false, false, "A Mend run already worked on this commit."
	case auto >= MaxAutoMends:
		return false, true, fmt.Sprintf("Guild started %d Mend runs by itself already, so the owner was asked whether to start another.", auto)
	}
	return true, false, "Guild starts a Mend run to fix it."
}

// noteComments tells the master, in one entry, about the comments not seen in an earlier snapshot.
func (s *Service) noteComments(w store.Work, snap PRSnapshot) error {
	earlier, _ := s.Store.EntriesOfKind(w.ID, KindPRComments)
	seen := map[string]bool{}
	for _, e := range earlier {
		for _, id := range stringsOf(e.Data["ids"]) {
			seen[id] = true
		}
	}
	var ids []string
	var b strings.Builder
	for _, c := range snap.Comments {
		id := commentID(c)
		if seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
		where := orDefault(c.Kind, "comment")
		if c.Path != "" {
			where += " on " + c.Path
		}
		fmt.Fprintf(&b, "- %s (%s): %s\n", orDefault(c.Author, "someone"), where, store.Excerpt(strings.TrimSpace(c.Body), 300))
	}
	if len(ids) == 0 {
		return nil
	}
	sorted := append([]string(nil), ids...)
	sort.Strings(sorted)
	sum := sha256.Sum256([]byte(strings.Join(sorted, "\n")))
	title := fmt.Sprintf("%d new comments on the pull request", len(ids))
	if len(ids) == 1 {
		title = "A new comment on the pull request"
	}
	_, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindPRComments, FromRole: RoleSystem, ToRole: RoleManager, Title: title,
		Body: fmt.Sprintf("New on pull request %s:\n%s", prRef(w, snap.Repo, snap.Number), strings.TrimRight(b.String(), "\n")),
		Data: withRepo(map[string]any{"ids": ids, "count": len(ids), "number": snap.Number}, snap.Repo), IdemKey: "prcomments:" + w.ID + ":" + hex.EncodeToString(sum[:8])})
	return err
}

// commentID names a comment for telling new ones from seen ones: GitHub's id, else its link, else
// its content.
func commentID(c PRComment) string {
	if c.ID != "" {
		return c.ID
	}
	if c.URL != "" {
		return c.URL
	}
	sum := sha256.Sum256([]byte(c.Kind + "\n" + c.Author + "\n" + c.Path + "\n" + c.Body))
	return "h:" + hex.EncodeToString(sum[:8])
}

// endPR records that a pull request was merged (phase merged) or closed without merging
// (not_merged): the deliverable's final state is a new entry and its waiting merge is settled. Once
// every pull request of the work item ended, it closes the work item (closed) in the phase they add
// up to, and what still waited on the owner is withdrawn; until then the phase is the least advanced
// of the open ones.
func (s *Service) endPR(w *store.Work, snap PRSnapshot, phase string) (closed bool, err error) {
	ref := prRef(*w, snap.Repo, snap.Number)
	state, kind, note := PRStateMerged, KindPRMerged, "pull request "+ref+" was merged"
	if phase == PhaseNotMerged {
		state, kind, note = PRStateClosed, KindPRClosed, "pull request "+ref+" was closed without merging"
	}
	to := s.commissionPhase(*w, snap.Repo, phase)
	closed = to == PhaseMerged || to == PhaseNotMerged
	body := fmt.Sprintf("The %s, so the work is closed and your session ends now. Thank you.", note)
	if !closed {
		body = fmt.Sprintf("The %s. The work stays open until the other pull requests end.", note)
	}
	if _, _, err := s.appendEntry(*w, store.WorkEntry{Kind: kind, FromRole: RoleSystem, ToRole: RoleManager, Title: "The " + note,
		Body: body, Data: withRepo(map[string]any{"number": snap.Number, "state": state, "url": snap.URL}, snap.Repo),
		IdemKey: repoKey(fmt.Sprintf("prend:%s:%d:%s", w.ID, snap.Number, state), snap.Repo)}); err != nil {
		return false, err
	}
	if _, _, err := s.appendEntry(*w, store.WorkEntry{Kind: KindDeliverableState, FromRole: RoleSystem, ToRole: RoleOwner, Title: "Pull request " + strings.ToLower(state),
		Body: snap.URL, Data: withRepo(map[string]any{"kind": "pr", "number": snap.Number, "url": snap.URL, "state": state, "sha": snap.HeadSHA}, snap.Repo),
		IdemKey: repoKey(fmt.Sprintf("deliverablestate:%s:%d:%s", w.ID, snap.Number, state), snap.Repo)}); err != nil {
		return false, err
	}
	if req, waiting := s.pendingMerge(w.ID, snap.Repo); waiting {
		_, _ = s.Store.ResolveEntry(req.EntryID, s.now())
	}
	if !closed {
		if !PRPhase(w.Phase) {
			return false, nil // a tweak round keeps its phase
		}
		return false, s.setPhase(w, to, prPhaseNote(to))
	}
	if err := s.setPhaseWith(w, to, note, func(x *store.Work) { x.Closed = true }); err != nil {
		return false, err
	}
	s.withdrawOwnerItems(w.ID)
	return true, nil
}

// withdrawOwnerItems resolves everything that still waits on the owner: it is moot once the work closed.
func (s *Service) withdrawOwnerItems(workID string) {
	items, _ := s.Store.OwnerItems(workID)
	for _, it := range items {
		_, _ = s.Store.ResolveEntry(it.ID, s.now())
	}
}

// MergeStateText says in plain words why GitHub holds a merge.
func MergeStateText(state string) string {
	switch state {
	case "BLOCKED":
		return "required reviews or checks are missing"
	case "BEHIND":
		return "the branch is behind the base branch"
	case "UNSTABLE":
		return "some checks are failing or still running"
	case "UNKNOWN":
		return "GitHub is still working out whether it can be merged"
	case "DRAFT":
		return "the pull request is a draft"
	}
	return "GitHub reports " + strings.ToLower(state)
}

// --- the owner's merge ---

// RequestMerge records the owner's merge of the pull request of a project (named as the work item
// names it; "" the primary one) that is ready for review. The merge happens when a snapshot shows
// GitHub allows it (ObservePR's Merge). Asking again while one waits returns that one.
func (s *Service) RequestMerge(workID, project string) (MergeRequest, error) {
	defer s.lock(workID)()
	w, err := s.open(workID)
	if err != nil {
		return MergeRequest{}, err
	}
	repo, phase, err := s.prPhaseIn(w, project)
	if err != nil {
		return MergeRequest{}, err
	}
	if phase != PhaseInReview {
		return MergeRequest{}, conflict("a pull request is merged once it is ready for review (phase in_review); the phase is %s", phase)
	}
	if req, waiting := s.pendingMerge(workID, repo); waiting {
		return req, nil
	}
	n := s.prNumber(workID, repo)
	e, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindMergeRequested, FromRole: RoleOwner, ToRole: RoleManager, Title: "The owner asked to merge the pull request",
		Body: fmt.Sprintf("The owner asked to merge pull request %s. It merges as soon as GitHub allows.", prRef(w, repo, n)), Data: withRepo(map[string]any{"number": n}, repo)})
	if err != nil {
		return MergeRequest{}, err
	}
	s.changed(workID)
	return MergeRequest{Repo: repo, EntryID: e.ID, At: e.At}, nil
}

// CancelMerge withdraws the owner's waiting merge of a project's pull request.
func (s *Service) CancelMerge(workID, project string) error {
	defer s.lock(workID)()
	w, err := s.open(workID)
	if err != nil {
		return err
	}
	repo, err := PieceRepo(w, project)
	if err != nil {
		return err
	}
	req, waiting := s.pendingMerge(workID, repo)
	if !waiting {
		return conflict("no merge is waiting")
	}
	if err := s.withdrawMerge(w, req, "The owner cancelled the merge."); err != nil {
		return err
	}
	s.changed(workID)
	return nil
}

// PendingMerge is a waiting merge of the owner's, if any: the primary project's first.
func (s *Service) PendingMerge(workID string) (MergeRequest, bool) {
	reqs := s.pendingMerges(workID)
	if req, ok := reqs[""]; ok {
		return req, true
	}
	for _, req := range reqs {
		return req, true
	}
	return MergeRequest{}, false
}

// PendingMergeIn is the owner's waiting merge of the pull request of a project (as pieces name it:
// "" the primary one), if any.
func (s *Service) PendingMergeIn(workID, repo string) (MergeRequest, bool) {
	return s.pendingMerge(workID, repo)
}

// MergeFailed records that GitHub refused the merge of a project's pull request: the waiting merge
// is withdrawn, the master is told and the owner is asked. Once per merge request.
func (s *Service) MergeFailed(workID, repo string, cause error) error {
	defer s.lock(workID)()
	w, err := s.open(workID)
	if err != nil {
		return err
	}
	req, waiting := s.pendingMerge(workID, repo)
	if !waiting {
		return nil // settled already
	}
	n, why := s.prNumber(workID, repo), "GitHub gave no reason"
	if cause != nil {
		why = store.Excerpt(cause.Error(), 400)
	}
	ref := prRef(w, repo, n)
	if _, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindMergeFailed, FromRole: RoleSystem, ToRole: RoleManager, ReplyTo: req.EntryID, Title: "The merge failed",
		Body: fmt.Sprintf("Merging pull request %s failed: %s", ref, why), Data: withRepo(map[string]any{"request": req.EntryID, "number": n, "error": why}, repo),
		IdemKey: fmt.Sprintf("mergefailed:%d", req.EntryID)}); err != nil {
		return err
	}
	if _, err := s.Store.ResolveEntry(req.EntryID, s.now()); err != nil {
		return err
	}
	q := "The pull request could not be merged. What now?"
	if err := s.prDecision(w, repo, "merge_failed", q, fmt.Sprintf("GitHub refused to merge pull request %s: %s\nFix the cause on GitHub, then merge again.", ref, why), nil,
		fmt.Sprintf("mergefailedq:%d", req.EntryID)); err != nil {
		return err
	}
	s.changed(workID)
	return nil
}

// pendingMerges are the owner's waiting merges, by project: the newest request of each that is
// still open.
func (s *Service) pendingMerges(workID string) map[string]MergeRequest {
	reqs, _ := s.Store.EntriesOfKind(workID, KindMergeRequested)
	newest := map[string]store.WorkEntry{}
	for _, e := range reqs {
		newest[entryRepo(e)] = e
	}
	waits, _ := s.Store.EntriesOfKind(workID, KindMergeWaited)
	state := map[int64]string{}
	for _, x := range waits {
		if r, _ := x.Data["request"].(float64); r > 0 {
			state[int64(r)], _ = x.Data["state"].(string)
		}
	}
	out := map[string]MergeRequest{}
	for repo, e := range newest {
		if e.ResolvedAt == nil {
			out[repo] = MergeRequest{Repo: repo, EntryID: e.ID, At: e.At, State: state[e.ID]}
		}
	}
	return out
}

// pendingMerge is the newest merge request of a project's pull request when it is still open.
func (s *Service) pendingMerge(workID, repo string) (MergeRequest, bool) {
	req, ok := s.pendingMerges(workID)[repo]
	return req, ok
}

// withdrawMerge settles a waiting merge without merging, telling the master why.
func (s *Service) withdrawMerge(w store.Work, req MergeRequest, why string) error {
	if _, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindMergeCancelled, FromRole: RoleSystem, ToRole: RoleManager, ReplyTo: req.EntryID, Title: "The merge was withdrawn",
		Body: why, Data: withRepo(map[string]any{"request": req.EntryID}, req.Repo), IdemKey: fmt.Sprintf("mergecancel:%d", req.EntryID)}); err != nil {
		return err
	}
	_, err := s.Store.ResolveEntry(req.EntryID, s.now())
	return err
}

// mergeBlocked settles a waiting merge whose branch conflicts: the master is told and the owner asked.
func (s *Service) mergeBlocked(w store.Work, req MergeRequest, snap PRSnapshot) error {
	body := fmt.Sprintf("Pull request %s conflicts with its base branch, so it cannot be merged. The waiting merge was withdrawn. Resolve the conflicts (a Mend run can), then merge again.", prRef(w, snap.Repo, snap.Number))
	if _, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindMergeBlocked, FromRole: RoleSystem, ToRole: RoleManager, ReplyTo: req.EntryID, Title: "The merge is blocked by conflicts",
		Body: body, Data: withRepo(map[string]any{"request": req.EntryID, "number": snap.Number, "state": "DIRTY"}, snap.Repo), IdemKey: fmt.Sprintf("mergeblocked:%d", req.EntryID)}); err != nil {
		return err
	}
	if _, err := s.Store.ResolveEntry(req.EntryID, s.now()); err != nil {
		return err
	}
	return s.prDecision(w, snap.Repo, "merge_conflict", "The pull request conflicts with its base branch. What now?", body,
		[]any{map[string]any{"label": "Start Mend", "description": "Start a Mend run that resolves the conflicts."}}, fmt.Sprintf("mergeconflict:%d", req.EntryID))
}

// prNumber is the number of a project's pull request (0 when none is recorded).
func (s *Service) prNumber(workID, repo string) int {
	d, _ := s.DeliverableIn(workID, repo)
	return d.Number
}

// prURLs are the links of pull requests, joined for a message.
func prURLs(ds []Deliverable) string {
	urls := make([]string, len(ds))
	for i, d := range ds {
		urls[i] = d.URL
	}
	return strings.Join(urls, ", ")
}

// --- ready for review ---

// CheckReady says whether the owner may mark the pull request of a project (named as the work item
// names it; "" the primary one) ready for review now: only while it is a draft (pr_open or
// draft_ready).
func (s *Service) CheckReady(workID, project string) error {
	_, _, _, err := s.readyable(workID, project)
	return err
}

// readyable is the work item, the project as pieces name it and its pull request's phase, when that
// pull request is a draft the owner may mark ready.
func (s *Service) readyable(workID, project string) (w store.Work, repo, phase string, err error) {
	if w, err = s.open(workID); err != nil {
		return w, "", "", err
	}
	if repo, phase, err = s.prPhaseIn(w, project); err != nil {
		return w, "", "", err
	}
	if phase != PhasePROpen && phase != PhaseDraftReady {
		return w, "", "", conflict("only a draft pull request can be marked ready for review (phase pr_open or draft_ready); the phase is %s", phase)
	}
	return w, repo, phase, nil
}

// RecordReady records that the owner marked a project's pull request ready for review, once GitHub
// accepted it. The phase follows on the next snapshot. Like CheckReady it is refused unless the pull
// request is a draft: the phase is checked again, under the work item's lock.
func (s *Service) RecordReady(workID, project string) error {
	defer s.lock(workID)()
	w, repo, phase, err := s.readyable(workID, project)
	if err != nil {
		return err
	}
	n := s.prNumber(workID, repo)
	if _, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindPRReady, FromRole: RoleOwner, ToRole: RoleManager, Title: "The owner marked the pull request ready for review",
		Body: fmt.Sprintf("The owner marked pull request %s ready for review.", prRef(w, repo, n)), Data: withRepo(map[string]any{"number": n, "from_phase": phase}, repo)}); err != nil {
		return err
	}
	s.changed(workID)
	return nil
}

// --- Mend runs ---

// MendStarted records a Mend run the daemon started on a pull request of the work item (run.Repo's;
// automatic, or the owner's) and tells the master. Recording the same session again changes nothing.
func (s *Service) MendStarted(workID string, run MendRun) error {
	defer s.lock(workID)()
	w, err := s.open(workID)
	if err != nil {
		return err
	}
	if !PRPhase(w.Phase) {
		return conflict("Mend runs work on an open pull request; the phase is %s", w.Phase)
	}
	if run.Repo, err = PieceRepo(w, run.Repo); err != nil {
		return err
	}
	run.Session, run.Fix = strings.TrimSpace(run.Session), orDefault(strings.TrimSpace(run.Fix), MendFixBoth)
	if run.Session == "" {
		return fmt.Errorf("%w: a Mend run needs its session", ErrBadRequest)
	}
	if run.Fix != MendFixBoth && run.Fix != MendFixCI && run.Fix != MendFixComments {
		return fmt.Errorf("%w: fix must be %s, %s or %s", ErrBadRequest, MendFixBoth, MendFixCI, MendFixComments)
	}
	title, by := "The owner started a Mend run", "the owner"
	if run.Auto {
		title, by = "Guild started a Mend run because CI failed", "Guild, because CI failed"
	}
	n := s.prNumber(workID, run.Repo)
	_, created, err := s.appendEntry(w, store.WorkEntry{Kind: KindMendStarted, FromRole: RoleSystem, ToRole: RoleManager, Title: title,
		Body:    fmt.Sprintf("A Mend run started by %s works on pull request %s to fix %s (session %s).", by, prRef(w, run.Repo, n), mendFixText(run.Fix), run.Session),
		Data:    withRepo(map[string]any{"session": run.Session, "auto": run.Auto, "fix": run.Fix, "model": run.Model, "note": run.Note, "sha": run.HeadSHA, "number": n}, run.Repo),
		IdemKey: "mendstarted:" + run.Session})
	if err == nil && created {
		s.changed(workID)
	}
	return err
}

// MendFinished records that a Mend run's session ended and tells the master. It is recorded on a
// closed work item too, for the audit; once per run. The caller must record it on every way the Mend
// session ends (closed, exited for good, or found gone when the daemon starts): a run never finished
// stays open and holds back every automatic Mend run.
func (s *Service) MendFinished(workID, session string) error {
	defer s.lock(workID)()
	w, err := s.Store.GetWork(workID)
	if err != nil {
		return err
	}
	if _, ok, _ := s.Store.EntryByIdem("mendstarted:" + session); !ok {
		return conflict("session %s is not a Mend run of this work item", session)
	}
	to := RoleManager
	if w.Closed || w.Phase == PhaseCancelled {
		to = RoleOwner // the master is gone
	}
	_, created, err := s.appendEntry(w, store.WorkEntry{Kind: KindMendFinished, FromRole: RoleSystem, ToRole: to, Title: "A Mend run finished",
		Body: fmt.Sprintf("The Mend run in session %s finished.", session), Data: map[string]any{"session": session}, IdemKey: "mendfinished:" + session})
	if err == nil && created {
		s.changed(workID)
	}
	return err
}

// MendRuns are the work item's Mend runs, oldest first. A run without FinishedAt is open until the
// caller records MendFinished (see there); while one is open no automatic run starts on its pull
// request.
func (s *Service) MendRuns(workID string) []MendRun {
	started, _ := s.Store.EntriesOfKind(workID, KindMendStarted)
	finished, _ := s.Store.EntriesOfKind(workID, KindMendFinished)
	done := map[string]time.Time{}
	for _, e := range finished {
		if sid, _ := e.Data["session"].(string); sid != "" {
			done[sid] = e.At
		}
	}
	out := []MendRun{}
	for _, e := range started {
		r := MendRun{Repo: entryRepo(e), StartedAt: e.At}
		r.Session, _ = e.Data["session"].(string)
		r.Auto, _ = e.Data["auto"].(bool)
		r.Fix, _ = e.Data["fix"].(string)
		r.Model, _ = e.Data["model"].(string)
		r.Note, _ = e.Data["note"].(string)
		r.HeadSHA, _ = e.Data["sha"].(string)
		if at, ok := done[r.Session]; ok {
			r.FinishedAt = &at
		}
		out = append(out, r)
	}
	return out
}

func mendFixText(fix string) string {
	switch fix {
	case MendFixCI:
		return "the failing checks"
	case MendFixComments:
		return "the review comments"
	}
	return "the failing checks and the review comments"
}
