package work

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
)

// The deterministic half of the owner's rubrics: Python checks that code runs on a branch before
// its reviewer is asked. Their results are recorded in the ledger (KindChecksRun) and are final:
// a failed check makes the verdict changes_requested whatever the reviewer says.

// KindChecksRun is the ledger entry of a run of the rubrics' checks: data.piece (or
// data.integration and data.tip), data.round and data.results.
const KindChecksRun = "checks_run"

// ChecksTarget is what a run of checks is pointed at.
type ChecksTarget struct {
	// Repo is the project to run in, as pieces name it: "" for the work item's primary one. Its
	// rubrics are the ones checked.
	Repo string
	// Ref is the branch (a piece) or commit (the whole change) to run on.
	Ref string
	// Builder is the builder session whose uncommitted work is saved first; empty for the whole change.
	Builder string
}

// errChecksRunning says the checks of a review are not finished: the request is written when they are.
var errChecksRunning = errors.New("the rubric checks are still running")

func (s *Service) pieceChecksKey(workID, pieceID string, round int) string {
	return fmt.Sprintf("checks:%s:%s:%d", workID, pieceID, round)
}

// integrationChecksKey is the key of the checks of a project's tip; the primary project's keeps the
// key it had before projects had tips of their own.
func (s *Service) integrationChecksKey(workID string, t RepoTip) string {
	if t.Repo == "" {
		return fmt.Sprintf("checks:%s:~integration:%s", workID, t.Tip)
	}
	return fmt.Sprintf("checks:%s:~integration:%s:%s", workID, t.Repo, t.Tip)
}

// integrationChecks are the checks of the whole change: each project's on its tip, with its
// rubrics, and whether every run is recorded. With several projects each result's name says its
// project, so a failure in any project shows where it is.
func (s *Service) integrationChecks(w store.Work, tips []RepoTip) ([]factory.CheckResult, bool) {
	var out []factory.CheckResult
	ready := true
	for _, t := range tips {
		res, ok := s.checksFor(w, s.integrationChecksKey(w.ID, t), ChecksTarget{Repo: t.Repo, Ref: t.Tip}, map[string]any{"integration": true, "tip": t.Tip, "repo": t.Repo})
		ready = ready && ok
		out = append(out, checksInProject(w, tips, t, res)...)
	}
	return out, ready
}

// recordedIntegrationChecks are the recorded results of the whole change's checks at tips, read
// and never run. A project whose checks are due but not recorded gets a failed result saying so:
// checks that never ran do not count as passed.
func (s *Service) recordedIntegrationChecks(w store.Work, tips []RepoTip) []factory.CheckResult {
	var out []factory.CheckResult
	for _, t := range tips {
		res, ok := s.recordedChecks(s.integrationChecksKey(w.ID, t))
		if !ok && len(rubricsIn(w, t.Repo).Checks()) > 0 {
			res = []factory.CheckResult{{Name: "checks", Output: fmt.Sprintf("The checks of %s at %s were not recorded, so they cannot count as passed.", orDefault(t.Repo, w.Repo), t.Tip)}}
		}
		out = append(out, checksInProject(w, tips, t, res)...)
	}
	return out
}

// checksInProject names the project of t in each result's name when the whole change has several.
func checksInProject(w store.Work, tips []RepoTip, t RepoTip, res []factory.CheckResult) []factory.CheckResult {
	if len(tips) < 2 {
		return res
	}
	out := make([]factory.CheckResult, len(res))
	for i, r := range res {
		r.Name += " (" + orDefault(t.Repo, w.Repo) + ")"
		out[i] = r
	}
	return out
}

// recordedChecks are the results recorded under key, if the run finished.
func (s *Service) recordedChecks(key string) ([]factory.CheckResult, bool) {
	e, ok, _ := s.Store.EntryByIdem(key)
	if !ok {
		return nil, false
	}
	return checkResultsOf(e.Data["results"]), true
}

// checkResultsOf reads results from ledger data (typed, or decoded JSON).
func checkResultsOf(x any) []factory.CheckResult {
	if x == nil {
		return nil
	}
	raw, err := json.Marshal(x)
	if err != nil {
		return nil
	}
	var out []factory.CheckResult
	_ = json.Unmarshal(raw, &out)
	return out
}

// checksFor returns the results of the checks of a run, or (nil, false) when they are not recorded
// yet. When none are due it returns (nil, true) at once. The first call for a run starts it in the
// background and returns false; the entry it records wakes the orchestrator.
func (s *Service) checksFor(w store.Work, key string, t ChecksTarget, data map[string]any) ([]factory.CheckResult, bool) {
	checks := rubricsIn(w, t.Repo).Checks()
	if len(checks) == 0 {
		return nil, true
	}
	if res, ok := s.recordedChecks(key); ok {
		return res, true
	}
	s.mu.Lock()
	if s.checking == nil {
		s.checking = map[string]bool{}
	}
	if s.checking[key] {
		s.mu.Unlock()
		return nil, false
	}
	s.checking[key] = true
	s.mu.Unlock()
	go func() {
		defer func() {
			s.mu.Lock()
			delete(s.checking, key)
			s.mu.Unlock()
		}()
		var res []factory.CheckResult
		if s.RunChecks != nil {
			res = s.RunChecks(w, t, checks)
		} else {
			for _, c := range checks {
				res = append(res, factory.CheckResult{Rubric: rubricOfCheck(c.Name), Name: c.Name, Output: "no way to run checks here"})
			}
		}
		d := map[string]any{"results": res}
		for k, v := range data {
			d[k] = v
		}
		defer s.lock(w.ID)()
		if _, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindChecksRun, FromRole: RoleSystem, ToRole: RoleOwner,
			Title: "Rubric checks: " + checksSummary(res), Body: checksBody(res), Data: d, IdemKey: key}); err != nil {
			slog.Warn("work: recording the rubric checks", "work", w.ID, "err", err)
			return
		}
		s.changed(w.ID)
		s.wake(w.ID)
	}()
	return nil, false
}

// rubricOfCheck is the rubric part of a check name "<rubric>/<check>".
func rubricOfCheck(name string) string {
	r, _, _ := strings.Cut(name, "/")
	return r
}

func checksSummary(res []factory.CheckResult) string {
	failed := 0
	for _, r := range res {
		if !r.Passed {
			failed++
		}
	}
	if failed == 0 {
		return fmt.Sprintf("%d passed", len(res))
	}
	return fmt.Sprintf("%d of %d failed", failed, len(res))
}

func checksBody(res []factory.CheckResult) string {
	var b strings.Builder
	for _, r := range res {
		state := "passed"
		if !r.Passed {
			state = "FAILED"
		}
		fmt.Fprintf(&b, "- %s %s\n", r.Name, state)
	}
	return strings.TrimRight(b.String(), "\n")
}

// failedChecks lists the failed results.
func failedChecks(res []factory.CheckResult) []factory.CheckResult {
	var out []factory.CheckResult
	for _, r := range res {
		if !r.Passed {
			out = append(out, r)
		}
	}
	return out
}

// checkLines tells a reviewer or the planner what the checks did: every result for a reviewer, and
// for the planner the failures with their output.
func checkLines(res []factory.CheckResult, withOutput bool) string {
	if len(res) == 0 {
		return ""
	}
	var b strings.Builder
	for _, r := range res {
		switch {
		case r.Passed:
			fmt.Fprintf(&b, "- %s: passed\n", r.Name)
		case withOutput:
			fmt.Fprintf(&b, "- %s: FAILED\n%s\n", r.Name, indent(strings.TrimSpace(r.Output)))
		default:
			fmt.Fprintf(&b, "- %s: FAILED\n", r.Name)
		}
	}
	return b.String()
}

func indent(s string) string {
	if s == "" {
		return "    (no output)"
	}
	return "    " + strings.ReplaceAll(s, "\n", "\n    ")
}
