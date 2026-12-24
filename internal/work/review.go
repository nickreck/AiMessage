package work

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
)

// Independent review. When a builder reports a piece done, the piece goes to `reviewing`: a
// read-only reviewer session (one per piece, reused for every round) checks the piece branch
// against a rubric and reports with submit_review. Code computes the verdict (factory.Verdict);
// the planner then decides: send the SAME builder back with the fixes it agrees with, or accept.
// When every piece of a graph with two or more pieces is merged, a reviewer does the same for the
// whole integration branch before the work can be completed.

// Ledger entry kinds of the review lifecycle.
const (
	// KindReviewRequested is addressed to a reviewer: data.piece (or data.integration), data.round.
	KindReviewRequested = "review_requested"
	// KindReview is a reviewer's submitted review, addressed to the planner.
	KindReview = "review"
	// KindReviewStarted records a reviewer session exists (data.piece, data.session), so what it
	// costs is attributed to its piece.
	KindReviewStarted = "review_started"
)

// RoleReviewer is the ledger role of a reviewer session.
const RoleReviewer = "reviewer"

// Hidden arguments the daemon sets on a reviewer's tool calls. They are removed from whatever the
// caller sent.
const (
	integrationArg = "__integration"
	roleArg        = "__role"
	sessionArg     = "__session"
)

// defaultReviewRounds is how many times the planner may send a piece back after a review before it
// fails for the owner to decide.
const defaultReviewRounds = 3

// MaxReviewRounds and MaxConsultLimit are the largest per-job review_rounds and consult_limit (the
// same bounds as the work_review_rounds and work_consult_limit settings).
const (
	MaxReviewRounds = 10
	MaxConsultLimit = 100
)

// reviewRounds is the work item's own review_rounds, or else the default of 3.
func (s *Service) reviewRounds(w store.Work) int {
	if w.ReviewRounds > 0 {
		return w.ReviewRounds
	}
	if s.ReviewRounds != nil {
		if n := s.ReviewRounds(); n > 0 {
			return n
		}
	}
	return defaultReviewRounds
}

// pieceReviewItems are the items a reviewer of the piece must answer: the rubric items that apply
// to the piece's grade (adjusted to the job's quality bar), then the planner's requirements for the
// piece (req-1, req-2, ...). They are recomputed every round, so a changed quality bar is live.
func (s *Service) pieceReviewItems(w store.Work, gx *ExecGraph, row store.WorkPiece) []factory.ReviewItem {
	var gr factory.Grade
	_ = json.Unmarshal([]byte(row.GradeJSON), &gr)
	rub := rubricsIn(w, row.Repo)
	items := qualityItems(w, append(factory.ReviewItemsFor(rub.Review, gr), rub.LibraryItems()...))
	if p, ok := gx.Graph.Piece(row.ID); ok {
		items = append(items, factory.RequirementItems(p.Review)...)
	}
	return items
}

// ReviewView is one submitted review, as the API shows it.
type ReviewView struct {
	Entry       int64                `json:"entry"`
	Piece       string               `json:"piece,omitempty"`
	Integration bool                 `json:"integration,omitempty"`
	Round       int                  `json:"round"`
	Verdict     string               `json:"verdict"`
	Items       []factory.ItemResult `json:"items"`
	Findings    []factory.Finding    `json:"findings"`
	Summary     string               `json:"summary,omitempty"`
	Reviewer    string               `json:"reviewer_session,omitempty"`
	Model       string               `json:"model,omitempty"`
	Tip         string               `json:"tip,omitempty"`
	// Unverified lists the items the reviewer could not check; UnverifiedRequired those of them that are required.
	Unverified []string `json:"unverified,omitempty"`
	// Checks are the results of the owner's rubric checks, run by code before this review.
	Checks             []factory.CheckResult `json:"checks,omitempty"`
	UnverifiedRequired []string              `json:"unverified_required,omitempty"`
	At                 time.Time             `json:"at"`
}

// stringList reads a list of strings from ledger data (a []string, or a decoded JSON list).
func stringList(x any) []string {
	switch l := x.(type) {
	case []string:
		return l
	case []any:
		var out []string
		for _, i := range l {
			if s, ok := i.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func reviewViewOf(e store.WorkEntry) ReviewView {
	v := ReviewView{Entry: e.ID, At: e.At, Items: []factory.ItemResult{}, Findings: []factory.Finding{}}
	v.Piece, _ = e.Data["piece"].(string)
	v.Integration, _ = e.Data["integration"].(bool)
	if n, ok := e.Data["round"].(float64); ok {
		v.Round = int(n)
	} else if n, ok := e.Data["round"].(int); ok {
		v.Round = n
	}
	v.Verdict, _ = e.Data["verdict"].(string)
	v.Summary, _ = e.Data["summary"].(string)
	v.Reviewer, _ = e.Data["reviewer_session"].(string)
	v.Model, _ = e.Data["model"].(string)
	v.Tip, _ = e.Data["tip"].(string)
	v.Checks = checkResultsOf(e.Data["checks"])
	v.Unverified = stringList(e.Data["unverified"])
	v.UnverifiedRequired = stringList(e.Data["unverified_required"])
	if raw, err := json.Marshal(e.Data["items"]); err == nil {
		_ = json.Unmarshal(raw, &v.Items)
	}
	if raw, err := json.Marshal(e.Data["findings"]); err == nil {
		_ = json.Unmarshal(raw, &v.Findings)
	}
	if v.Items == nil {
		v.Items = []factory.ItemResult{}
	}
	if v.Findings == nil {
		v.Findings = []factory.Finding{}
	}
	return v
}

// Reviews lists the submitted reviews of a piece, oldest first; the empty piece id lists those of
// the whole integration branch.
func (s *Service) Reviews(workID, pieceID string) []ReviewView {
	es, _ := s.Store.EntriesOfKind(workID, KindReview)
	out := []ReviewView{}
	for _, e := range es {
		if p, _ := e.Data["piece"].(string); p == pieceID {
			out = append(out, reviewViewOf(e))
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Entry < out[j].Entry })
	return out
}

// latestReviews maps each piece id to its newest review (the integration review under "").
func (s *Service) latestReviews(workID string) map[string]ReviewView {
	es, _ := s.Store.EntriesOfKind(workID, KindReview)
	out := map[string]ReviewView{}
	for _, e := range es {
		p, _ := e.Data["piece"].(string)
		v := reviewViewOf(e)
		if cur, ok := out[p]; !ok || v.Entry > cur.Entry {
			out[p] = v
		}
	}
	return out
}

// reviewOfRound is the review a piece got in a round.
func (s *Service) reviewOfRound(workID, pieceID string, round int) (ReviewView, bool) {
	for _, v := range s.Reviews(workID, pieceID) {
		if v.Round == round {
			return v, true
		}
	}
	return ReviewView{}, false
}

// ClaimReviewer is the one place a piece's reviewer is decided on: under the work item's lock the
// session id is recorded on the piece when it has none, before any session is created, so a crash
// in between is repaired, not repeated. Of any number of callers exactly one wins.
func (s *Service) ClaimReviewer(workID, pieceID, sessionID string) (store.WorkPiece, bool, error) {
	defer s.lock(workID)()
	w, err := s.open(workID)
	if err != nil {
		return store.WorkPiece{}, false, err
	}
	gx, _, err := s.pieceOf(w, pieceID)
	if err != nil {
		return store.WorkPiece{}, false, err
	}
	row, claimed, err := s.changePiece(w, gx, pieceID, []string{store.PieceStatusReviewing}, func(p *store.WorkPiece) bool {
		if p.ReviewerSession != "" {
			return false
		}
		p.ReviewerSession = sessionID
		return true
	})
	if err == nil && claimed {
		s.changed(workID)
	}
	return row, claimed && err == nil, err
}

// ClaimIntegrationReviewer records the session that reviews the whole integration branch, once.
func (s *Service) ClaimIntegrationReviewer(workID, sessionID string) (store.Work, bool, error) {
	defer s.lock(workID)()
	w, err := s.open(workID)
	if err != nil {
		return w, false, err
	}
	if w.IntegrationReviewer != "" {
		return w, false, nil
	}
	w, err = s.Store.UpdateWork(workID, func(x *store.Work) error { x.IntegrationReviewer = sessionID; return nil })
	if err != nil {
		return w, false, err
	}
	s.changed(workID)
	return w, true, nil
}

// ReviewerStarted records that a reviewer session exists: the ledger entry its cost is attributed
// through, with the model it runs on, who chose it and why (data.model_by and data.model_reason).
// pieceID is empty for the reviewer of the whole change.
func (s *Service) ReviewerStarted(workID, pieceID, sessionID, worktree string, choice factory.ReviewerChoice, effort string) error {
	defer s.lock(workID)()
	w, err := s.open(workID)
	if err != nil {
		return err
	}
	what := "piece " + pieceID
	if pieceID == "" {
		what = "the whole change"
	}
	_, _, err = s.appendEntry(w, store.WorkEntry{Kind: KindReviewStarted, FromRole: RoleSystem, ToRole: RoleOwner, Title: "Reviewer started: " + what,
		Body: fmt.Sprintf("A reviewer (%s) started on %s: %s.", choice.Model, what, choice.Reason),
		Data: map[string]any{"piece": pieceID, "session": sessionID, "worktree": worktree, "model": choice.Model, "effort": effort,
			"model_by": choice.By, "model_reason": choice.Reason},
		IdemKey: "reviewstarted:" + sessionID})
	s.changed(workID)
	return err
}

// requestPieceReview is the review_requested entry of a round, written by report_done.
func (s *Service) requestPieceReview(w store.Work, gx *ExecGraph, row store.WorkPiece, round int, summary, verification string, checks []factory.CheckResult) {
	piece, _ := gx.Graph.Piece(row.ID)
	var prev *ReviewView
	if rs := s.Reviews(w.ID, row.ID); len(rs) > 0 {
		prev = &rs[len(rs)-1]
	}
	body := ReviewRequestText(ReviewRequest{Round: round, Piece: s.BuilderPieceFor(w, gx, row), Branch: row.Branch, Items: s.pieceReviewItems(w, gx, row), Library: rubricsIn(w, row.Repo).Library, Checks: checks, Previous: prev,
		DoneSummary: summary, DoneVerification: verification, QualityBar: policyOf(w).QualityBarText()})
	s.note(w, store.WorkEntry{Kind: KindReviewRequested, FromRole: RoleSystem, ToRole: RoleReviewer, Title: fmt.Sprintf("Review %s, round %d", piece.Title, round), Body: body,
		Data:    map[string]any{"piece": row.ID, "round": round, "branch": row.Branch},
		IdemKey: fmt.Sprintf("reviewreq:%s:%s:%d", w.ID, row.ID, round)})
}

// EnsureReviewRequest writes the request of the piece's current round when it is missing (the
// daemon stopped between moving the piece to review and writing the request, or the owner's rubric
// checks had to run first). It reports whether the request exists now: false while the checks run.
func (s *Service) EnsureReviewRequest(w store.Work, gx *ExecGraph, row store.WorkPiece) bool {
	if row.ReviewRound == 0 {
		return true
	}
	if _, ok, _ := s.Store.EntryByIdem(fmt.Sprintf("reviewreq:%s:%s:%d", w.ID, row.ID, row.ReviewRound)); ok {
		return true
	}
	checks, ready := s.checksFor(w, s.pieceChecksKey(w.ID, row.ID, row.ReviewRound), ChecksTarget{Repo: row.Repo, Ref: row.Branch, Builder: row.SessionID},
		map[string]any{"piece": row.ID, "round": row.ReviewRound})
	if !ready {
		return false
	}
	var summary, verification string
	done, _ := s.Store.EntriesOfKind(w.ID, KindPieceDone)
	for _, e := range done {
		if p, _ := e.Data["piece"].(string); p == row.ID {
			summary, _ = e.Data["summary"].(string)
			verification, _ = e.Data["verification"].(string)
		}
	}
	defer s.lock(w.ID)()
	s.requestPieceReview(w, gx, row, row.ReviewRound, summary, verification, checks)
	s.wake(w.ID)
	return true
}

// --- the whole-change review ---

// RepoTip is the commit one project's integration branch is at.
type RepoTip struct {
	// Repo is the project, as pieces name it: "" for the work item's primary one.
	Repo string `json:"repo,omitempty"`
	Tip  string `json:"tip"`
}

// IntegrationTips are the commits the projects' integration branches are at, each the newest merge
// commit of one of the project's pieces, in the work item's order. A project with no merged piece is
// left out. A merge recorded without a project is the primary one's.
func (s *Service) IntegrationTips(w store.Work) []RepoTip {
	es, _ := s.Store.EntriesOfKind(w.ID, KindPieceMerged)
	newest := map[string]string{}
	for _, e := range es {
		if sha, _ := e.Data["sha"].(string); sha != "" {
			repo, _ := e.Data["repo"].(string)
			newest[repo] = sha
		}
	}
	var out []RepoTip
	for _, repo := range append([]string{""}, extraRepoNames(w)...) {
		if sha := newest[repo]; sha != "" {
			out = append(out, RepoTip{Repo: repo, Tip: sha})
		}
	}
	return out
}

// IntegrationTip is the commit a project's integration branch is at ("" before a piece of it is
// merged).
func (s *Service) IntegrationTip(w store.Work, repo string) string {
	for _, t := range s.IntegrationTips(w) {
		if t.Repo == repo {
			return t.Tip
		}
	}
	return ""
}

// IntegrationTarget is what the whole-change review is of: the one project's tip, or with several
// projects every project's tip, so it changes when any of them moves. "" before anything is merged.
func (s *Service) IntegrationTarget(w store.Work) string {
	return integrationTarget(w, s.IntegrationTips(w))
}

func integrationTarget(w store.Work, tips []RepoTip) string {
	if len(tips) == 1 {
		return tips[0].Tip
	}
	parts := make([]string, len(tips))
	for i, t := range tips {
		parts[i] = orDefault(t.Repo, w.Repo) + "@" + t.Tip
	}
	return strings.Join(parts, " ")
}

// tipLines are the lines a review request lists the tips of several projects by; none for one.
func tipLines(w store.Work, tips []RepoTip) []string {
	if len(tips) < 2 {
		return nil
	}
	out := make([]string, len(tips))
	for i, t := range tips {
		out[i] = orDefault(t.Repo, w.Repo) + ": " + t.Tip
	}
	return out
}

// tipRepos are the projects of tips.
func tipRepos(tips []RepoTip) []string {
	out := make([]string, len(tips))
	for i, t := range tips {
		out[i] = t.Repo
	}
	return out
}

// tipsOf reads the tips a whole-change review request recorded (typed, or decoded JSON). A request
// from before projects had tips of their own is of target, the primary project's tip.
func tipsOf(x any, target string) []RepoTip {
	var out []RepoTip
	if x != nil {
		raw, err := json.Marshal(x)
		if err == nil {
			err = json.Unmarshal(raw, &out)
		}
		if err != nil {
			slog.Warn("work: the tips of a whole-change review request cannot be read; its target is taken as the main project's tip", "target", target, "err", err)
			out = nil
		}
	}
	if len(out) == 0 && target != "" {
		return []RepoTip{{Tip: target}}
	}
	return out
}

// needsIntegrationReview says whether the whole change gets a reviewer of its own: only when the
// graph has two or more pieces (a single piece was reviewed as a whole already).
func needsIntegrationReview(gx *ExecGraph) bool {
	return gx != nil && len(gx.Graph.Pieces) >= 2
}

// integrationReviewOf is the whole-change review of exactly this tip.
func (s *Service) integrationReviewOf(workID, tip string) (ReviewView, bool) {
	for _, v := range s.Reviews(workID, "") {
		if v.Integration && v.Tip == tip {
			return v, true
		}
	}
	return ReviewView{}, false
}

// RequestIntegrationReview writes the request for the review of the integration branches at tips
// (once per target, see IntegrationTarget) and returns it.
func (s *Service) RequestIntegrationReview(w store.Work, gx *ExecGraph, tips []RepoTip) (store.WorkEntry, error) {
	tip := integrationTarget(w, tips)
	key := fmt.Sprintf("intreview:%s:%s", w.ID, tip)
	if e, ok, _ := s.Store.EntryByIdem(key); ok {
		return e, nil
	}
	checks, ready := s.integrationChecks(w, tips)
	if !ready {
		return store.WorkEntry{}, errChecksRunning
	}
	defer s.lock(w.ID)()
	if e, ok, _ := s.Store.EntryByIdem(key); ok {
		return e, nil
	}
	reqs, _ := s.Store.EntriesOfKind(w.ID, KindReviewRequested)
	round := 1
	for _, e := range reqs {
		if in, _ := e.Data["integration"].(bool); in {
			round++
		}
	}
	var prev *ReviewView
	if rs := s.Reviews(w.ID, ""); len(rs) > 0 {
		prev = &rs[len(rs)-1]
	}
	var accept []string
	for _, p := range gx.Graph.Pieces {
		for _, a := range p.Acceptance {
			accept = append(accept, p.ID+": "+a)
		}
	}
	body := ReviewRequestText(ReviewRequest{Round: round, Integration: true, Piece: BuilderPiece{Title: w.Title, Acceptance: accept, Base: w.IntegrationBranch}, Branch: w.IntegrationBranch,
		Items: integrationItems(w), Library: RubricsOf(w).Library, Checks: checks, Previous: prev, Tip: tip, Tips: tipLines(w, tips), QualityBar: policyOf(w).QualityBarText()})
	e, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindReviewRequested, FromRole: RoleSystem, ToRole: RoleReviewer, Title: fmt.Sprintf("Review the whole change, round %d", round), Body: body,
		Data: map[string]any{"piece": "", "integration": true, "round": round, "tip": tip, "tips": tips, "branch": w.IntegrationBranch}, IdemKey: key})
	return e, err
}

// --- the reviewer's tools ---

// reviewerPlan is get_plan for a reviewer: the plan, what is being reviewed, the items to answer
// and the earlier rounds' findings.
func (s *Service) reviewerPlan(w store.Work, pieceID string, integration bool) (any, error) {
	base, err := s.getPlan(w.ID, "")
	if err != nil {
		return nil, err
	}
	out := base.(map[string]any)
	if integration {
		gx, err := s.ExecGraph(w)
		if err != nil || gx == nil {
			return nil, errors.New("this work item has no plan graph")
		}
		pieces := []map[string]any{}
		for _, r := range gx.Rows {
			pieces = append(pieces, s.pieceBrief(w, gx, r))
		}
		out["pieces"], out["integration_branch"] = pieces, w.IntegrationBranch
		out["items"], out["previous_rounds"] = itemViews(integrationItems(w)), s.Reviews(w.ID, "")
		return out, nil
	}
	gx, row, err := s.pieceOf(w, pieceID)
	if err != nil {
		return nil, err
	}
	out["piece"] = s.pieceBrief(w, gx, row)
	piece, _ := gx.Graph.Piece(pieceID)
	reqs := []map[string]any{}
	for _, it := range factory.RequirementItems(piece.Review) {
		reqs = append(reqs, map[string]any{"id": it.ID, "requirement": it.Question})
	}
	out["review"] = map[string]any{"round": row.ReviewRound, "requirements": reqs, "items": itemViews(s.pieceReviewItems(w, gx, row)), "previous_rounds": s.Reviews(w.ID, pieceID)}
	return out, nil
}

func itemViews(items []factory.ReviewItem) []map[string]any {
	out := []map[string]any{}
	for _, it := range items {
		out = append(out, map[string]any{"id": it.ID, "question": it.Question, "required": it.Required})
	}
	return out
}

type reviewArgs struct {
	Items    []factory.ItemResult `json:"items"`
	Findings []factory.Finding    `json:"findings"`
	Summary  string               `json:"summary"`
}

// parseReviewArgs reads submit_review's arguments, reporting what cannot be read.
func parseReviewArgs(args map[string]any) (reviewArgs, []string) {
	var ra reviewArgs
	raw, err := json.Marshal(map[string]any{"items": args["items"], "findings": args["findings"], "summary": args["summary"]})
	if err == nil {
		err = json.Unmarshal(raw, &ra)
	}
	if err != nil {
		return ra, []string{"the review could not be read: items must be a list of {id, result, evidence}, findings a list of {severity, file, line, requirement, what, fix} and summary a string (" + err.Error() + ")"}
	}
	var problems []string
	if args["items"] == nil {
		problems = append(problems, "items is required: one result for every item of the review")
	}
	if strings.TrimSpace(ra.Summary) == "" {
		problems = append(problems, "summary is required: two or three sentences for the planner")
	}
	return ra, problems
}

func problemsError(problems []string) error {
	return fmt.Errorf("the review was not accepted; fix every problem below and call submit_review again:\n- %s", strings.Join(problems, "\n- "))
}

// reviewerModel is the model the reviewer session was started with.
func (s *Service) reviewerModel(workID, session string) string {
	if e, ok, _ := s.Store.EntryByIdem("reviewstarted:" + session); ok {
		m, _ := e.Data["model"].(string)
		return m
	}
	return ""
}

func (s *Service) submitReview(w store.Work, args map[string]any, idem string) (any, error) {
	pieceID, integration := str(args, pieceArg), str(args, integrationArg) != ""
	session := str(args, sessionArg)
	ra, problems := parseReviewArgs(args)
	if integration {
		return s.submitIntegrationReview(w, session, ra, problems)
	}
	gx, row, err := s.pieceOf(w, pieceID)
	if err != nil {
		return nil, err
	}
	switch row.Status {
	case store.PieceStatusReviewing:
	default:
		if v, ok := s.reviewOfRound(w.ID, pieceID, row.ReviewRound); ok && row.ReviewRound > 0 {
			return map[string]any{"status": "submitted", "verdict": v.Verdict, "note": "This round was reviewed already. End your turn."}, nil
		}
		return nil, fmt.Errorf("no review is requested for piece %q now (it is %s): a review request arrives as a message", pieceID, row.Status)
	}
	items := s.pieceReviewItems(w, gx, row)
	verdict, more := factory.Verdict(items, ra.Items, ra.Findings)
	if problems = append(problems, more...); len(problems) > 0 {
		return nil, problemsError(problems)
	}
	checks, _ := s.recordedChecks(s.pieceChecksKey(w.ID, pieceID, row.ReviewRound))
	if len(failedChecks(checks)) > 0 {
		verdict = factory.VerdictChangesRequested // code decided: a failed check is final
	}
	piece, _ := gx.Graph.Piece(pieceID)
	data := map[string]any{"piece": pieceID, "round": row.ReviewRound, "verdict": verdict, "items": ra.Items, "findings": nonNilFindings(ra.Findings), "summary": ra.Summary,
		"reviewer_session": row.ReviewerSession, "model": s.reviewerModel(w.ID, row.ReviewerSession)}
	v := ReviewView{Piece: pieceID, Round: row.ReviewRound, Verdict: verdict, Items: ra.Items, Findings: ra.Findings, Summary: ra.Summary, Checks: checks}
	if len(checks) > 0 {
		data["checks"] = checks
	}
	v.Unverified, v.UnverifiedRequired = factory.Unverified(items, ra.Items)
	if len(v.Unverified) > 0 {
		data["unverified"], data["unverified_required"] = v.Unverified, v.UnverifiedRequired
	}
	e, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindReview, FromRole: RoleReviewer, ToRole: RoleManager,
		Title: fmt.Sprintf("Review of %s, round %d: %s", pieceID, row.ReviewRound, verdict),
		Body:  ReviewResultText(pieceID, piece.Title, v, s.reviewRoundsLeft(w, row)), Data: data,
		IdemKey: fmt.Sprintf("review:%s:%s:%d", w.ID, pieceID, row.ReviewRound)})
	if err != nil {
		return nil, err
	}
	// The verdict is recorded first (idempotent by its key) and the piece moves on second: a failure
	// between the two leaves the piece under review, so the reviewer's retry finishes the job instead
	// of finding a piece that waits for a verdict nobody can send any more.
	if _, changed, err := s.changePiece(w, gx, pieceID, []string{store.PieceStatusReviewing}, func(p *store.WorkPiece) bool { p.Status = store.PieceStatusVerifying; return true }); err != nil {
		return nil, err
	} else if !changed {
		return nil, errors.New("the piece is no longer under review")
	}
	s.changed(w.ID)
	s.wake(w.ID)
	return map[string]any{"status": "submitted", "entry": e.ID, "verdict": verdict, "note": "The planner decides what happens next. End your turn: if another round is needed you get a new request as a message."}, nil
}

func nonNilFindings(f []factory.Finding) []factory.Finding {
	if f == nil {
		return []factory.Finding{}
	}
	return f
}

// reviewRoundsLeft is how many more send-backs the piece's builder gets before it moves to a
// stronger one.
func (s *Service) reviewRoundsLeft(w store.Work, row store.WorkPiece) int {
	return max(s.reviewRounds(w)-row.Rejections, 0)
}

func (s *Service) submitIntegrationReview(w store.Work, session string, ra reviewArgs, problems []string) (any, error) {
	reqs, _ := s.Store.EntriesOfKind(w.ID, KindReviewRequested)
	var req store.WorkEntry
	for _, e := range reqs {
		if in, _ := e.Data["integration"].(bool); in && e.ID > req.ID {
			req = e
		}
	}
	if req.ID == 0 {
		return nil, errors.New("no review of the whole change is requested now")
	}
	tip, _ := req.Data["tip"].(string)
	if v, ok := s.integrationReviewOf(w.ID, tip); ok {
		return map[string]any{"status": "submitted", "verdict": v.Verdict, "note": "This change was reviewed already. End your turn."}, nil
	}
	verdict, more := factory.Verdict(integrationItems(w), ra.Items, ra.Findings)
	if problems = append(problems, more...); len(problems) > 0 {
		return nil, problemsError(problems)
	}
	checks, _ := s.integrationChecks(w, tipsOf(req.Data["tips"], tip))
	if len(failedChecks(checks)) > 0 {
		verdict = factory.VerdictChangesRequested
	}
	round := 1
	if n, ok := req.Data["round"].(float64); ok {
		round = int(n)
	}
	v := ReviewView{Integration: true, Round: round, Verdict: verdict, Items: ra.Items, Findings: ra.Findings, Summary: ra.Summary, Tip: tip, Checks: checks}
	v.Unverified, v.UnverifiedRequired = factory.Unverified(integrationItems(w), ra.Items)
	data := map[string]any{"piece": "", "integration": true, "round": round, "tip": tip, "verdict": verdict, "items": ra.Items, "findings": nonNilFindings(ra.Findings), "summary": ra.Summary,
		"reviewer_session": session, "model": s.reviewerModel(w.ID, session)}
	if len(v.Unverified) > 0 {
		data["unverified"], data["unverified_required"] = v.Unverified, v.UnverifiedRequired
	}
	if len(checks) > 0 {
		data["checks"] = checks
	}
	e, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindReview, FromRole: RoleReviewer, ToRole: RoleManager,
		Title: fmt.Sprintf("Review of the whole change, round %d: %s", round, verdict),
		Body:  IntegrationResultText(v), Data: data,
		IdemKey: fmt.Sprintf("intreviewdone:%s:%s", w.ID, tip)})
	if err != nil {
		return nil, err
	}
	s.changed(w.ID)
	s.wake(w.ID)
	return map[string]any{"status": "submitted", "entry": e.ID, "verdict": verdict, "note": "The planner decides what happens next. End your turn."}, nil
}

// isReviewerConsult says a consult was asked by a reviewer, not by a builder.
func isReviewerConsult(e store.WorkEntry) bool {
	role, _ := e.Data["role"].(string)
	return role == RoleReviewer
}

// integrationItems are the items of the whole-change review under the rubrics of the work item,
// adjusted to its quality bar.
func integrationItems(w store.Work) []factory.ReviewItem {
	rub := RubricsOf(w)
	return qualityItems(w, append(factory.IntegrationReviewItemsOf(rub.Review), rub.LibraryItems()...))
}

// qualityItems adjusts rubric items to the code review and test level of the job's policy.
func qualityItems(w store.Work, items []factory.ReviewItem) []factory.ReviewItem {
	d := policyOf(w).Dials
	return factory.ApplyQualityBar(items, d.CodeReview, d.TestLevel)
}

// policyOf is the policy in force on a work item.
func policyOf(w store.Work) Policy { return ParsePolicy(w.PolicyJSON, w.Autonomy) }

// RenumberCollidedRound heals a piece under review whose round was already reviewed by another
// reviewer session. An earlier release counted the rounds from 1 again after the owner retried a
// piece, so the keys of its new request and verdict were those of the old round: the request was
// never written, the claimed reviewer never started and the piece waited for ever. The piece moves
// on to the first round that has no request or review yet, so the request is written afresh. A
// verdict by the piece's own reviewer is not a collision (the piece is about to move on), and is left
// alone. It reports whether it renumbered.
func (s *Service) RenumberCollidedRound(workID, pieceID string) (bool, error) {
	defer s.lock(workID)()
	w, err := s.open(workID)
	if err != nil {
		return false, err
	}
	gx, row, err := s.pieceOf(w, pieceID)
	if err != nil {
		return false, err
	}
	if row.Status != store.PieceStatusReviewing || row.ReviewRound == 0 {
		return false, nil
	}
	rv, ok := s.reviewOfRound(w.ID, pieceID, row.ReviewRound)
	if !ok || rv.Reviewer == row.ReviewerSession {
		return false, nil
	}
	next := row.ReviewRound
	for _, v := range s.Reviews(w.ID, pieceID) {
		next = max(next, v.Round)
	}
	reqs, _ := s.Store.EntriesOfKind(w.ID, KindReviewRequested)
	for _, e := range reqs {
		if p, _ := e.Data["piece"].(string); p != pieceID {
			continue
		}
		if in, _ := e.Data["integration"].(bool); in {
			continue
		}
		if n, ok := e.Data["round"].(float64); ok {
			next = max(next, int(n))
		}
	}
	next++
	_, changed, err := s.changePiece(w, gx, pieceID, []string{store.PieceStatusReviewing}, func(p *store.WorkPiece) bool {
		if p.ReviewRound != row.ReviewRound {
			return false
		}
		p.ReviewRound = next
		return true
	})
	if err != nil || !changed {
		return false, err
	}
	s.note(w, store.WorkEntry{Kind: KindProgress, FromRole: RoleSystem, ToRole: RoleOwner, Title: fmt.Sprintf("The review of %s starts again as round %d", pieceID, next),
		Body:    fmt.Sprintf("Round %d of piece %s had been reviewed already, so its new review could not start. It now runs as round %d.", row.ReviewRound, pieceID, next),
		Data:    map[string]any{"piece": pieceID, "round": next, "was": row.ReviewRound},
		IdemKey: fmt.Sprintf("reviewrenumber:%s:%s:%d", w.ID, pieceID, next)})
	s.changed(workID)
	s.wake(workID)
	return true, nil
}

// ReopenReview puts a piece that waits for the planner's decision on a review that was never
// recorded back under review, and asks its reviewer to submit it again. It reports whether it did.
// Nothing makes this state any more (the verdict is written before the piece moves on); it heals
// pieces an earlier release left in it.
func (s *Service) ReopenReview(workID, pieceID string) (bool, error) {
	defer s.lock(workID)()
	w, err := s.open(workID)
	if err != nil {
		return false, err
	}
	gx, row, err := s.pieceOf(w, pieceID)
	if err != nil {
		return false, err
	}
	if row.Status != store.PieceStatusVerifying || row.ReviewRound == 0 || row.Accepted || row.ReviewerSession == "" {
		return false, nil
	}
	if _, ok := s.reviewOfRound(w.ID, pieceID, row.ReviewRound); ok {
		return false, nil
	}
	_, changed, err := s.changePiece(w, gx, pieceID, []string{store.PieceStatusVerifying}, func(p *store.WorkPiece) bool { p.Status = store.PieceStatusReviewing; return true })
	if err != nil || !changed {
		return false, err
	}
	s.note(w, store.WorkEntry{Kind: KindDirective, FromRole: RoleSystem, ToRole: RoleReviewer, Title: "Your review was not recorded",
		Body:    fmt.Sprintf("Your review of piece %s, round %d, was not recorded. Submit it again with submit_review.", pieceID, row.ReviewRound),
		Data:    map[string]any{"piece": pieceID, "round": row.ReviewRound},
		IdemKey: fmt.Sprintf("reviewreopen:%s:%s:%d", w.ID, pieceID, row.ReviewRound)})
	s.changed(workID)
	s.wake(workID)
	return true, nil
}
