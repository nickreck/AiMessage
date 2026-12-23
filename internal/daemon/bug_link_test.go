//go:build integration

package daemon

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/events"
	"github.com/nickreck/guild/internal/naming"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/work"
)

// linkReplies is what the fake claude answers a link prompt with.
func (h *bugHarness) linkReplies(reply string) {
	h.t.Helper()
	if err := os.WriteFile(filepath.Join(h.home, "link.reply"), []byte(reply), 0o644); err != nil {
		h.t.Fatal(err)
	}
}

// linkTo has the model link the next bug to the candidate titled title, whatever its ref.
func (h *bugHarness) linkTo(title string) {
	h.t.Helper()
	if err := os.WriteFile(filepath.Join(h.home, "link.title"), []byte(title), 0o644); err != nil {
		h.t.Fatal(err)
	}
}

// saveErrand stores an errand of the harness's repo: no commission, a quick session, closed, with pull
// request #11 merged, started from base.
func (h *bugHarness) saveErrand(id, name, prompt, base string) store.Session {
	h.t.Helper()
	rec := store.Session{ID: id, Name: name, Repo: "proj", RepoPath: h.repo, Branch: "errand-" + id, BaseBranch: base, Prompt: prompt,
		Role: sessions.RoleQuick, Status: "exited", Closed: true, StartedAt: time.Now(), StateAt: time.Now(),
		PRNumber: 11, PRURL: "https://github.com/o/r/pull/11", PRState: "MERGED", PRHead: "errand-" + id}
	if err := h.srv.store.SaveSession(rec); err != nil {
		h.t.Fatal(err)
	}
	return rec
}

// attachNow files a bug on its own in repo and returns the reply, given before linking is done.
func (h *bugHarness) attachNow(desc, repo string) BugView {
	h.t.Helper()
	var b BugView
	h.want(200, "POST", "/v1/bugs", BugReportRequest{Description: desc, Repo: repo}, &b)
	return b
}

// attach files a bug on its own in the harness's repo and waits until it is linked and triaged.
func (h *bugHarness) attach(desc string) BugView {
	h.t.Helper()
	filed := h.attachNow(desc, h.repo)
	if filed.LinkState != store.LinkStatePending || filed.WorkID != "" || filed.SessionID != "" || eventKinds(filed) != "filed" {
		h.t.Fatalf("the reply comes before linking: %+v", filed.Bug)
	}
	return h.triaged(filed.ID)
}

// prompts are the prompts the fake claude was sent, linking ones and triage ones apart.
func (h *bugHarness) prompts() (link, triage string) {
	h.t.Helper()
	raw, _ := os.ReadFile(filepath.Join(h.home, "triage.log"))
	var cur *string
	for _, line := range strings.SplitAfter(string(raw), "\n") {
		switch {
		case strings.HasPrefix(line, "You link a bug report"):
			cur = &link
		case strings.HasPrefix(line, "You triage a bug report"):
			cur = &triage
		}
		if cur != nil {
			*cur += line
		}
	}
	return link, triage
}

// allBugEntries are the ledger entries pointing at bugs in every commission.
func (h *bugHarness) allBugEntries() []store.WorkEntry {
	h.t.Helper()
	items, err := h.srv.store.ListWork(true)
	if err != nil {
		h.t.Fatal(err)
	}
	var out []store.WorkEntry
	for _, wk := range items {
		out = append(out, h.bugEntries(wk.ID)...)
	}
	return out
}

// bugEventsSeen collects the bugs events published until the test ends.
func bugEventsSeen(t *testing.T, bus *events.Bus) func() []map[string]string {
	sub, unsub := bus.Subscribe()
	var mu sync.Mutex
	var seen []map[string]string
	done := make(chan struct{})
	go func() {
		defer close(done)
		for e := range sub {
			if e.Type != "bugs" {
				continue
			}
			if d, ok := e.Data.(map[string]string); ok {
				mu.Lock()
				seen = append(seen, d)
				mu.Unlock()
			}
		}
	}()
	t.Cleanup(func() {
		unsub()
		<-done
	})
	return func() []map[string]string {
		mu.Lock()
		defer mu.Unlock()
		return append([]map[string]string(nil), seen...)
	}
}

// (a) The model links the bug to a commission: it becomes that commission's bug, as if filed there.
func TestAnAttachedBugLinkedToACommission(t *testing.T) {
	h := newBugHarness(t)
	seen := bugEventsSeen(t, h.srv.bus)
	h.triageReplies(goodTriage)
	h.linkTo("Fast search")
	b := h.attach("  Searching with an empty box shows an error page  ")
	switch {
	case b.WorkID != h.feature || b.SessionID != "" || b.Repo != h.repo || b.LinkState != store.LinkStateLinked:
		t.Fatalf("bug = %+v", b.Bug)
	case b.LinkReason != "It changed that part." || b.LinkModel != naming.CheapModel:
		t.Fatalf("link = %+v", b.Bug)
	case b.FeaturePRNumber != 3 || b.FeatureMergedAt == nil || !b.FeatureMergedAt.Equal(h.mergedAt) || b.FeatureChangedLines == nil || *b.FeatureChangedLines != 120:
		t.Fatalf("what the feature was: %+v", b.Bug)
	case eventKinds(b) != "filed,linked,triaged" || b.Events[1].Data["work_id"] != h.feature || b.Events[1].Data["model"] != naming.CheapModel:
		t.Fatalf("events = %+v", b.Events)
	case b.Title != "Search fails on empty input" || b.TriageState != store.TriageStateDone:
		t.Fatalf("triage = %+v", b.Bug)
	}
	es := h.bugEntries(h.feature)
	if len(es) != 1 || es[0].Data["bug_id"] != b.ID || es[0].Data["event"] != store.BugEventFiled {
		t.Fatalf("the commission's ledger does not point at the bug: %+v", es)
	}
	var list BugList
	h.want(200, "GET", "/v1/work/"+h.feature+"/bugs", nil, &list)
	if len(list.Bugs) != 1 || list.Bugs[0].ID != b.ID {
		t.Fatalf("the commission's bugs = %+v", list)
	}
	link, triage := h.prompts()
	if !strings.Contains(link, "Searching with an empty box") || !strings.Contains(link, "Fast search") {
		t.Fatalf("the link prompt:\n%s", link)
	}
	if !strings.Contains(triage, "Make the search endpoint fast.") {
		t.Fatalf("triage was not told the commission's objective:\n%s", triage)
	}
	waitFor(t, "a bugs event naming the commission", func() bool {
		for _, d := range seen() {
			if d["id"] == b.ID && d["work_id"] == h.feature {
				return true
			}
		}
		return false
	})
}

// (b) The model links the bug to an errand: it names the errand, takes its pull request, and no
// commission's ledger is written.
func TestAnAttachedBugLinkedToAnErrand(t *testing.T) {
	h := newBugHarness(t)
	seen := bugEventsSeen(t, h.srv.bus)
	h.triageReplies(goodTriage)
	e := h.saveErrand("e1", "Rewrite totals", "Make the totals row add up the visible rows.", "main")
	h.linkTo("Rewrite totals")
	b := h.attach("The totals row is off by one")
	switch {
	case b.SessionID != e.ID || b.WorkID != "" || b.LinkState != store.LinkStateLinked || b.LinkReason == "":
		t.Fatalf("bug = %+v", b.Bug)
	case b.FeaturePRNumber != 11 || b.FeaturePRURL != e.PRURL || b.FeatureMergedAt != nil || b.FeatureCostMicros != nil:
		t.Fatalf("the errand's pull request: %+v", b.Bug)
	case eventKinds(b) != "filed,linked,triaged" || b.Events[1].Data["session_id"] != e.ID:
		t.Fatalf("events = %+v", b.Events)
	}
	if es := h.allBugEntries(); len(es) != 0 {
		t.Fatalf("a bug of an errand wrote a commission's ledger: %+v", es)
	}
	if _, triage := h.prompts(); !strings.Contains(triage, "Make the totals row add up the visible rows.") {
		t.Fatalf("triage was not told the errand's prompt:\n%s", triage)
	}
	if got, err := h.srv.store.ListBugs(store.BugQuery{SessionID: e.ID}); err != nil || len(got) != 1 || got[0].ID != b.ID {
		t.Fatalf("the errand's bugs = %+v, %v", got, err)
	}
	waitFor(t, "a bugs event naming the errand", func() bool {
		for _, d := range seen() {
			if d["id"] == b.ID && d["session_id"] == e.ID && d["work_id"] == "" {
				return true
			}
		}
		return false
	})
}

// (c) The model finds nothing related: the bug stays on its own, and is still triaged.
func TestAnAttachedBugLinkedToNothing(t *testing.T) {
	h := newBugHarness(t)
	h.triageReplies(goodTriage)
	h.saveErrand("e1", "Rewrite totals", "Make the totals row add up.", "main")
	h.linkReplies("```json\n{\"match\": \"none\", \"reason\": \"Nothing here touched login.\"}\n```")
	b := h.attach("Login fails after a password change")
	switch {
	case b.WorkID != "" || b.SessionID != "" || b.LinkState != store.LinkStateNone || b.LinkReason != "Nothing here touched login.":
		t.Fatalf("bug = %+v", b.Bug)
	case b.FeaturePRNumber != 0 || b.FeatureMergedAt != nil:
		t.Fatalf("a bug of nothing has a feature: %+v", b.Bug)
	case eventKinds(b) != "filed,linked,triaged" || b.Events[1].Data["none"] != true || b.Events[1].Data["reason"] != "Nothing here touched login.":
		t.Fatalf("events = %+v", b.Events)
	case b.TriageState != store.TriageStateDone || b.Title != "Search fails on empty input" || b.Severity != store.SeverityHigh:
		t.Fatalf("triage = %+v", b.Bug)
	}
	if _, triage := h.prompts(); !strings.Contains(triage, "No feature is known for this bug") || strings.Contains(triage, "<<<FEATURE") {
		t.Fatalf("triage of a bug of nothing:\n%s", triage)
	}
	if es := h.allBugEntries(); len(es) != 0 {
		t.Fatalf("a bug of nothing wrote a commission's ledger: %+v", es)
	}
}

// (d) A reply the model cannot be trusted with, or a model that fails, leaves the bug on its own as
// failed; triage still runs.
func TestAnAttachedBugWhoseLinkFails(t *testing.T) {
	for name, c := range map[string]struct {
		link, triage string
		wantTriage   string
	}{
		"an unknown ref":       {link: `{"match": "C99", "reason": "r"}`, triage: goodTriage, wantTriage: store.TriageStateDone},
		"a raw id":             {link: `{"match": "01JABCDEFG", "reason": "r"}`, triage: goodTriage, wantTriage: store.TriageStateDone},
		"prose":                {link: "It is C1, the search one.", triage: goodTriage, wantTriage: store.TriageStateDone},
		"claude fails":         {triage: goodTriage, wantTriage: store.TriageStateDone},
		"claude fails at both": {wantTriage: store.TriageStateFailed},
	} {
		t.Run(name, func(t *testing.T) {
			h := newBugHarness(t)
			if c.link != "" {
				h.linkReplies(c.link)
			}
			if c.triage != "" {
				h.triageReplies(c.triage)
			}
			b := h.attach("The export button does nothing")
			switch {
			case b.LinkState != store.LinkStateFailed || b.WorkID != "" || b.SessionID != "" || b.LinkReason != "" || b.LinkModel != naming.CheapModel:
				t.Fatalf("bug = %+v", b.Bug)
			case eventKinds(b) != "filed,linked,triaged" || b.Events[1].Data["failed"] != true || b.Events[1].Data["error"] == "":
				t.Fatalf("events = %+v", b.Events)
			case b.TriageState != c.wantTriage || b.Status != store.BugOpen:
				t.Fatalf("triage = %+v", b.Bug)
			}
			if es := h.allBugEntries(); len(es) != 0 {
				t.Fatalf("a failed link wrote a commission's ledger: %+v", es)
			}
		})
	}
}

// newGitRepo makes a git repository named name with one commit, outside the harness's repos.
func newGitRepo(t *testing.T, name string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	for _, args := range [][]string{{"init", "-q", "-b", "main", dir}, {"-C", dir, "commit", "-q", "--allow-empty", "-m", "init"}} {
		cmd := exec.Command("git", args...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@x", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@x")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	return dir
}

// (e) A project with no commissions and no errands links the bug to nothing without asking the model.
func TestAnAttachedBugOfAProjectWithNothingInIt(t *testing.T) {
	h := newBugHarness(t)
	h.triageReplies(goodTriage)
	h.linkReplies(`{"match": "C1", "reason": "r"}`)
	lonely := newGitRepo(t, "lonely")
	filed := h.attachNow("The page is blank", lonely)
	b := h.triaged(filed.ID)
	if b.LinkState != store.LinkStateNone || b.WorkID != "" || b.Repo != lonely || b.LinkReason == "" || eventKinds(b) != "filed,linked,triaged" {
		t.Fatalf("bug = %+v", b.Bug)
	}
	link, triage := h.prompts()
	if link != "" || !strings.Contains(triage, "The page is blank") {
		t.Fatalf("the model was asked to link with nothing to pick from:\n%s", link)
	}
}

// (f) Only the project's commissions and errands are candidates: never another project's, nor the
// agents of a commission, nor a session of no project.
func TestOnlyTheProjectsWorkIsACandidate(t *testing.T) {
	h := newBugHarness(t)
	other := newGitRepo(t, "other")
	if err := h.srv.store.SaveWork(store.Work{ID: "elsewhere", Title: "Other project feature", Repo: other, Objective: "x", Phase: work.PhaseMerged, Closed: true}); err != nil {
		t.Fatal(err)
	}
	h.saveErrand("e-here", "Rewrite totals", "Make the totals add up.", "main")
	if err := h.srv.store.SaveSession(store.Session{ID: "e-there", Name: "Other project errand", Repo: "other", RepoPath: other,
		Role: sessions.RoleQuick, Status: "exited", Closed: true, StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	h.newSession("a session of no project")
	h.linkReplies(`{"match": "none", "reason": "No fit."}`)
	b := h.attach("Totals are off")
	if b.LinkState != store.LinkStateNone {
		t.Fatalf("bug = %+v", b.Bug)
	}
	cands, targets, err := h.srv.linkCandidates(h.repo)
	if err != nil {
		t.Fatal(err)
	}
	var commissions []string
	for _, c := range cands {
		tgt := targets[c.Ref]
		switch {
		case c.Kind == naming.LinkCommission && tgt.work != nil && strings.HasPrefix(c.Ref, "C"):
			commissions = append(commissions, tgt.work.ID)
		case c.Kind == naming.LinkErrand && tgt.errand != nil && c.Ref == "E1" && tgt.errand.ID == "e-here":
		default:
			t.Fatalf("candidate %+v is %+v", c, tgt)
		}
	}
	slices.Sort(commissions)
	want := []string{h.feature, h.work}
	slices.Sort(want)
	if len(cands) != 3 || !slices.Equal(commissions, want) {
		t.Fatalf("candidates = %+v", cands)
	}
	link, _ := h.prompts()
	for _, absent := range []string{"Other project", "a session of no project", "elsewhere", "e-there", "e-here", h.feature, h.work} {
		if strings.Contains(link, absent) {
			t.Fatalf("the link prompt has %q:\n%s", absent, link)
		}
	}
	rows, err := h.srv.store.ListSessions(false)
	if err != nil {
		t.Fatal(err)
	}
	agents := 0
	for _, r := range rows {
		if r.WorkID != "" {
			agents++
			if strings.Contains(link, r.Name+"\n") || strings.Contains(link, r.Prompt) && r.Prompt != "" {
				t.Fatalf("the link prompt has the agent %q:\n%s", r.Name, link)
			}
		}
	}
	if agents == 0 {
		t.Fatal("the harness has no commission agents to leave out")
	}
}

// Each kind of candidate is capped, newest first.
func TestLinkCandidatesAreCapped(t *testing.T) {
	h := newHarness(t)
	repo := newGitRepo(t, "busy")
	base := time.Now().Add(-time.Hour)
	for i := range maxLinkCandidates + 3 {
		at := base.Add(time.Duration(i) * time.Minute)
		if err := h.srv.store.SaveSession(store.Session{ID: fmt.Sprintf("e%02d", i), Name: fmt.Sprintf("Errand %02d", i), RepoPath: repo,
			Status: "exited", Closed: i%2 == 0, StartedAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	cands, targets, err := h.srv.linkCandidates(repo)
	if err != nil {
		t.Fatal(err)
	}
	if len(cands) != maxLinkCandidates || len(targets) != maxLinkCandidates {
		t.Fatalf("%d candidates, want %d", len(cands), maxLinkCandidates)
	}
	newest := maxLinkCandidates + 2
	if last := cands[len(cands)-1]; last.Ref != fmt.Sprintf("E%d", maxLinkCandidates) || last.Title != "Errand 03" {
		t.Fatalf("the last candidate = %+v", last)
	}
	if cands[0].Ref != "E1" || cands[0].Title != fmt.Sprintf("Errand %02d", newest) || targets["E1"].errand.ID != fmt.Sprintf("e%02d", newest) {
		t.Fatalf("the first candidate = %+v", cands[0])
	}
}

// (g) A bug filed on its own needs a description and a known project.
func TestAttachingABugIsValidated(t *testing.T) {
	h := newBugHarness(t)
	for name, req := range map[string]BugReportRequest{
		"nothing":        {},
		"blank":          {Description: "  \n ", Repo: h.repo},
		"too long":       {Description: strings.Repeat("a", maxBugText+1), Repo: h.repo},
		"no repo":        {Description: "It breaks"},
		"blank repo":     {Description: "It breaks", Repo: "  "},
		"unknown repo":   {Description: "It breaks", Repo: "no-such-project"},
		"not a git repo": {Description: "It breaks", Repo: t.TempDir()},
	} {
		if code := h.call("POST", "/v1/bugs", req, nil); code != 400 {
			t.Fatalf("%s: %d %s", name, code, h.lastBody)
		}
	}
	if code := h.call("POST", "/v1/bugs", "not an object", nil); code != 400 {
		t.Fatalf("a body that is not an object: %d", code)
	}
	if bugs, err := h.srv.store.ListBugs(store.BugQuery{}); err != nil || len(bugs) != 0 {
		t.Fatalf("a refused bug was written: %+v, %v", bugs, err)
	}
	// A known project's name works as well as its path.
	h.linkReplies(`{"match": "none", "reason": "No fit."}`)
	if b := h.attachNow("It breaks", "proj"); b.Repo != "proj" || b.LinkState != store.LinkStatePending {
		t.Fatalf("by name: %+v", b.Bug)
	}
}

// (h) The fix of a bug linked to nothing, or to an errand, starts as an errand or a commission, and
// is told what the bug came from.
func TestStartingTheFixOfAnAttachedBug(t *testing.T) {
	type origin struct {
		name string
		link func(h *bugHarness) store.Session
	}
	for _, o := range []origin{
		{"linked to nothing", func(h *bugHarness) store.Session {
			h.linkReplies(`{"match": "none", "reason": "No fit."}`)
			return store.Session{}
		}},
		{"linked to an errand", func(h *bugHarness) store.Session {
			gitOut(h.t, h.repo, "branch", "release")
			e := h.saveErrand("e1", "Rewrite totals", "Make the totals row add up the visible rows.", "release")
			h.linkTo("Rewrite totals")
			return e
		}},
	} {
		for _, as := range []string{store.BugFixErrand, store.BugFixCommission} {
			t.Run(o.name+" as "+as, func(t *testing.T) {
				h := newBugHarness(t)
				h.triageReplies(goodTriage)
				e := o.link(h)
				filed := h.attach("The totals row is off by one")
				if filed.SessionID != e.ID {
					t.Fatalf("bug = %+v", filed.Bug)
				}
				var b BugView
				h.want(200, "POST", "/v1/bugs/"+filed.ID+"/start", BugStartRequest{As: as, Model: "sonnet"}, &b)
				if b.Status != store.BugFixing || b.FixKind != as || eventKinds(b) != "filed,linked,triaged,fix_started" {
					t.Fatalf("bug = %+v", b.Bug)
				}
				var brief, base, repo string
				if as == store.BugFixErrand {
					row, err := h.srv.sess.Get(b.FixSessionID)
					if err != nil {
						t.Fatal(err)
					}
					if row.Role != sessions.RoleQuick || row.WorkID != "" || row.Name != "Fix: Search fails on empty input" {
						t.Fatalf("fix session = %+v", row.Session)
					}
					brief, base, repo = row.Prompt, row.BaseBranch, row.RepoPath
				} else {
					fix := h.detail(b.FixWorkID)
					brief, base, repo = fix.Work.Objective, fix.Work.Base, fix.Work.Repo
					fromFix := h.bugEntries(b.FixWorkID)
					if len(fromFix) != 1 || fromFix[0].Data["bug_id"] != b.ID || fromFix[0].Data["fixes_work_id"] != nil {
						t.Fatalf("the fix's ledger = %+v", fromFix)
					}
					if e.ID != "" && fromFix[0].Data["fixes_session_id"] != e.ID {
						t.Fatalf("the fix's ledger does not name the errand: %+v", fromFix)
					}
				}
				if canonPath(repo) != canonPath(h.repo) {
					t.Fatalf("the fix runs in %q, want %q", repo, h.repo)
				}
				if strings.Contains(brief, "had this objective") || !strings.Contains(brief, "The totals row is off by one") {
					t.Fatalf("the fix's brief:\n%s", brief)
				}
				if e.ID == "" {
					if !strings.Contains(brief, "Fix a bug found in the project.") || strings.Contains(brief, "errand") {
						t.Fatalf("the brief of a bug of nothing:\n%s", brief)
					}
					if as == store.BugFixErrand && base != "main" {
						t.Fatalf("a bug of nothing starts from %q, want the default branch", base)
					}
				} else {
					for _, want := range []string{`errand "Rewrite totals"`, "Make the totals row add up the visible rows.", "#11 https://github.com/o/r/pull/11 (branch errand-e1)"} {
						if !strings.Contains(brief, want) {
							t.Fatalf("the brief lacks %q:\n%s", want, brief)
						}
					}
					if base != "release" {
						t.Fatalf("a bug of an errand starts from %q, want the errand's base", base)
					}
				}
				if es := h.bugEntries(h.feature); len(es) != 0 {
					t.Fatalf("the fix wrote another commission's ledger: %+v", es)
				}
			})
		}
	}
}

// An errand fix of a bug of nothing that ends without merging returns it to open.
func TestTheFixOfAnUnlinkedBugSettles(t *testing.T) {
	h := newBugHarness(t)
	h.linkReplies(`{"match": "none", "reason": "No fit."}`)
	filed := h.attach("Totals are off by one")
	b, row := h.startErrand(filed.ID)
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/close", nil, nil)
	got := h.bug(b.ID)
	if got.Status != store.BugOpen || got.Events[len(got.Events)-1].Kind != store.BugEventFixAbandoned {
		t.Fatalf("bug = %+v", got)
	}
	if es := h.allBugEntries(); len(es) != 0 {
		t.Fatalf("a bug of nothing wrote a commission's ledger: %+v", es)
	}
}

// (i) Quitting while the model links a bug writes nothing: the bug stays pending.
func TestQuitLeavesALinkInProgressPending(t *testing.T) {
	h := newBugHarness(t)
	h.triageReplies(goodTriage)
	if err := os.WriteFile(filepath.Join(h.home, "link.slow"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	b := h.attachNow("Totals are off by one", h.repo)
	waitFor(t, "linking to ask the model", func() bool {
		link, _ := h.prompts()
		return strings.Contains(link, "Totals are off by one")
	})
	stopped := make(chan struct{})
	go func() {
		h.srv.triages.stop()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(15 * time.Second):
		t.Fatal("stopping did not end the running link")
	}
	got, err := h.srv.store.GetBug(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.LinkState != store.LinkStatePending || got.LinkModel != "" || got.TriageState != store.TriageStatePending || got.WorkID != "" {
		t.Fatalf("a link cut short wrote a result: %+v", got)
	}
	if evs, _ := h.srv.store.BugEvents(b.ID); len(evs) != 1 {
		t.Fatalf("events = %+v", evs)
	}
	if _, triage := h.prompts(); triage != "" {
		t.Fatalf("triage ran after a link cut short:\n%s", triage)
	}
}

// When the daemon starts, a bug whose link was cut short is linked then triaged, and bugs of an
// errand or of nothing waiting for triage are triaged against what they have.
func TestStartingTheDaemonLinksPendingBugs(t *testing.T) {
	h := newBugHarness(t)
	h.triageReplies(goodTriage)
	h.linkTo("Fast search")
	e := h.saveErrand("e1", "Rewrite totals", "Make the totals row add up the visible rows.", "main")
	file := func(b store.Bug) store.Bug {
		b.Repo, b.Title = h.repo, bugPlaceholder(b.Description)
		got, err := h.srv.store.FileBug(b)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	pending := file(store.Bug{ID: "pending", Description: "Searching with an empty box errors", LinkState: store.LinkStatePending})
	ofErrand := file(store.Bug{ID: "of-errand", Description: "Totals are wrong", SessionID: e.ID, LinkState: store.LinkStateLinked})
	ofNothing := file(store.Bug{ID: "of-nothing", Description: "Login is slow", LinkState: store.LinkStateNone})
	h.srv.retriagePending()
	got := h.triaged(pending.ID)
	if got.LinkState != store.LinkStateLinked || got.WorkID != h.feature || got.TriageState != store.TriageStateDone || eventKinds(got) != "filed,linked,triaged" {
		t.Fatalf("the pending bug after start: %+v", got)
	}
	for _, id := range []string{ofErrand.ID, ofNothing.ID} {
		if b := h.triaged(id); b.TriageState != store.TriageStateDone || eventKinds(b) != "filed,triaged" {
			t.Fatalf("%s after start: %+v", id, b)
		}
	}
	h.srv.triages.stop() // wait for the run to finish
	link, triage := h.prompts()
	if n := strings.Count(link, "<<<CANDIDATES"); n != 1 {
		t.Fatalf("%d link prompts, want 1 (only the pending bug):\n%s", n, link)
	}
	for _, want := range []string{"Make the search endpoint fast.", "Make the totals row add up the visible rows.", "No feature is known for this bug"} {
		if !strings.Contains(triage, want) {
			t.Fatalf("triage lacks %q:\n%s", want, triage)
		}
	}
	if es := h.bugEntries(h.feature); len(es) != 1 || es[0].Data["bug_id"] != pending.ID {
		t.Fatalf("the linked commission's ledger = %+v", es)
	}
}

// (j) Ending and reopening a bug of nothing writes no ledger and does not fail.
func TestEndingAndReopeningAnUnlinkedBug(t *testing.T) {
	h := newBugHarness(t)
	h.linkReplies(`{"match": "none", "reason": "No fit."}`)
	b := h.attach("Totals are off by one")
	other := h.attach("Totals are off again")
	var got BugView
	h.want(200, "PATCH", "/v1/bugs/"+b.ID, BugPatchRequest{Status: ptr(store.BugWontFix)}, nil)
	h.want(200, "POST", "/v1/bugs/"+b.ID+"/reopen", nil, &got)
	if got.Status != store.BugOpen || got.ReopenCount != 1 {
		t.Fatalf("after reopen: %+v", got.Bug)
	}
	h.want(200, "PATCH", "/v1/bugs/"+b.ID, BugPatchRequest{Status: ptr(store.BugDuplicate), DuplicateOf: ptr(other.ID)}, nil)
	h.want(200, "POST", "/v1/bugs/"+b.ID+"/reopen", nil, &got)
	if got.ReopenCount != 2 || eventKinds(got) != "filed,linked,triaged,wont_fix,reopened,duplicate,reopened" {
		t.Fatalf("bug = %+v", got)
	}
	if es := h.allBugEntries(); len(es) != 0 {
		t.Fatalf("a bug of nothing wrote a commission's ledger: %+v", es)
	}
	var stray int
	if err := h.srv.store.(*store.Store).DB.QueryRow(`SELECT COUNT(*) FROM work_entries WHERE work_id = ''`).Scan(&stray); err != nil || stray != 0 {
		t.Fatalf("%d ledger entries of no commission (%v)", stray, err)
	}
}
