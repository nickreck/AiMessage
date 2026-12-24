// Package recap records the commits and pull requests that belong to a
// session, keeps their CI state and comments current, and sums the lot up.
package recap

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/nickreck/guild/internal/github"
	"github.com/nickreck/guild/internal/gitx"
	"github.com/nickreck/guild/internal/headless"
	"github.com/nickreck/guild/internal/ship"
	"github.com/nickreck/guild/internal/store"
)

// CheapModel is the Claude alias used for summaries: the smallest, lowest
// priced model, which is plenty for a few sentences about a short digest.
const CheapModel = "haiku"

// Activity is everything recorded for one session.
type Activity struct {
	PRs     []store.SessionPR     `json:"prs"`
	Commits []store.SessionCommit `json:"commits"`
	// Line is the free one-line roll-up, always present.
	Line string `json:"line"`
	// NewlyClosed lists PRs this refresh saw go from open to closed or merged.
	NewlyClosed []int `json:"-"`
	// Error is why the last refresh could not reach GitHub or git; recorded data is still returned.
	Error string `json:"error,omitempty"`
}

// Load returns what is already recorded, without touching git or GitHub.
func Load(st store.API, id string) (Activity, error) {
	prs, err := st.ListPRs(id)
	if err != nil {
		return Activity{}, err
	}
	commits, err := st.ListCommits(id)
	if err != nil {
		return Activity{}, err
	}
	return Activity{PRs: prs, Commits: commits, Line: Line(prs, commits)}, nil
}

// Refresh records the session's current commits and pull requests, then
// returns everything recorded. dir is the session's working directory in its
// primary project; the folders of its extra projects come from the session.
// Commits are read from every folder, and pull requests are looked for on each
// folder's branches and kept by repository and number, so two projects' PR #5
// are both recorded. A failure to reach git or GitHub is reported in
// Activity.Error and leaves the stored data in place. Merged and closed pull
// requests that are already stored are not fetched again.
func Refresh(st store.API, sess store.Session, dir string) (Activity, error) {
	var problems []string
	known, err := st.ListPRs(sess.ID)
	if err != nil {
		return Activity{}, err
	}
	have := map[prKey]store.SessionPR{}
	// want maps each PR to the ref gh views it by: its URL when known, which works from any
	// directory, else its number in dir's repo.
	want := map[prKey]string{}
	for _, p := range known {
		have[keyOf(p)] = p
		want[keyOf(p)] = refFor(p.URL, p.Number)
	}
	if own := sessionPR(sess); own.number > 0 && !slices.ContainsFunc(known, func(p store.SessionPR) bool { return matches(p, own) }) {
		want[own] = refFor(sess.PRURL, own.number)
	}
	for i, t := range folders(sess, dir) {
		if t.dir == "" {
			continue
		}
		if t.branch != "" {
			if err := st.SaveCommits(sess.ID, Commits(t.dir, t.base)); err != nil {
				return Activity{}, err
			}
		}
		var heads []string
		if i == 0 {
			heads = recordedHeads(sess, known)
		}
		for _, branch := range prBranches(t, heads) {
			found, err := github.FindAll(t.dir, branch)
			if err != nil {
				problems = append(problems, err.Error())
				continue
			}
			for _, p := range found {
				k := prKey{store.PRRepo(p.URL), p.Number}
				if _, ok := want[k]; !ok {
					want[k] = refFor(p.URL, p.Number)
				}
			}
		}
	}
	// PRs the agent opened from somewhere else, such as a chat without a repo.
	for _, url := range transcriptPRs(sess) {
		if _, n, _, ok := github.ParsePRURL(url); ok {
			want[prKey{store.PRRepo(url), n}] = url
		}
	}
	// A session with no branch of its own is not finished by a PR it merely opened.
	canClose := sess.Branch != "" || sess.PRNumber > 0
	var newlyClosed []int
	for k, ref := range want {
		p, ok := have[k]
		if ok && (p.State == "MERGED" || p.State == "CLOSED") {
			continue
		}
		d, err := github.ViewDetailRef(dir, ref)
		if err != nil {
			problems = append(problems, err.Error())
			continue
		}
		if err := st.SavePR(sess.ID, toStore(d), toComments(d.Comments)); err != nil {
			return Activity{}, err
		}
		// Only a change seen here counts: a closed PR found for the first time
		// is history, not a reason to close the session.
		wasOpen := (ok && p.State == "OPEN") || (!ok && ownPR(sess, k) && sess.PRState == "OPEN")
		if canClose && wasOpen && (d.State == "CLOSED" || d.State == "MERGED") {
			newlyClosed = append(newlyClosed, k.number)
		}
	}
	a, err := Load(st, sess.ID)
	if err != nil {
		return Activity{}, err
	}
	a.NewlyClosed = newlyClosed
	if len(problems) > 0 {
		a.Error = problems[0]
	}
	return a, nil
}

// prKey is how a session keeps its pull requests apart: by repository (owner/name, lower case,
// ” when unknown) and number.
type prKey struct {
	repo   string
	number int
}

func keyOf(p store.SessionPR) prKey {
	return prKey{cmp.Or(p.Repo, store.PRRepo(p.URL)), p.Number}
}

// sessionPR is the key of the pull request on the session's own row; zero when it has none.
func sessionPR(sess store.Session) prKey {
	return prKey{store.PRRepo(sess.PRURL), sess.PRNumber}
}

// ownPR reports whether k is the pull request on the session's own row. A row whose URL names no
// repository matches by number.
func ownPR(sess store.Session, k prKey) bool {
	own := sessionPR(sess)
	return k.number == own.number && (own.repo == "" || own.repo == k.repo)
}

// matches reports whether the recorded PR p is k. A key without a repository, a PR known only by
// its number, matches a recorded PR of that number in any repository.
func matches(p store.SessionPR, k prKey) bool {
	return keyOf(p) == k || (k.repo == "" && p.Number == k.number)
}

// folder is one of a session's working folders, with the branch it works on and its base.
type folder struct {
	dir, branch, base string
}

// folders are the session's working folders: dir for its primary project, then each extra
// project's worktree.
func folders(sess store.Session, dir string) []folder {
	out := []folder{{dir, sess.Branch, sess.BaseBranch}}
	for _, t := range sess.ExtraWorktrees {
		out = append(out, folder{t.Worktree, t.Branch, t.BaseBranch})
	}
	return out
}

// Commits are the commits of dir's checkout beyond base (the base branch as stored; empty for
// the repository's default branch), newest first.
func Commits(dir, base string) []store.SessionCommit {
	var commits []store.SessionCommit
	for _, c := range gitx.Log(dir, ship.ResolveBase(dir, "", base)) {
		commits = append(commits, store.SessionCommit{SHA: c.SHA, Subject: c.Subject, Author: c.Author, At: c.At,
			Additions: c.Additions, Deletions: c.Deletions, Files: c.Files})
	}
	return commits
}

// recordedHeads are the head branches of the pull requests already recorded for the session.
func recordedHeads(sess store.Session, known []store.SessionPR) []string {
	heads := []string{sess.PRHead}
	for _, p := range known {
		heads = append(heads, p.Head)
	}
	return heads
}

// prBranches lists the branches whose pull requests in folder f belong to the
// session: the one it started on, the one the folder has checked out now (an
// agent may switch to a new branch for a second PR), and heads, the heads of
// PRs already recorded. The base branch is never included, since PRs from it
// are not the session's.
func prBranches(f folder, heads []string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(b string) {
		b = strings.TrimSpace(b)
		if b == "" || b == "HEAD" || seen[b] {
			return
		}
		if b == f.base || b == "main" || b == "master" {
			return
		}
		seen[b] = true
		out = append(out, b)
	}
	add(f.branch)
	if cur, err := gitx.Run(f.dir, "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
		add(cur)
	}
	for _, h := range heads {
		add(h)
	}
	return out
}

// ShouldClose reports whether the session is finished because its PR was
// closed or merged: one just ended and none of its PRs is still open.
func ShouldClose(a Activity) bool {
	if len(a.NewlyClosed) == 0 {
		return false
	}
	for _, p := range a.PRs {
		if p.State == "OPEN" {
			return false
		}
	}
	return true
}

// HasOpenPR reports whether the session has a recorded PR that is still open,
// which is when polling GitHub for it is worth a call.
func HasOpenPR(st store.API, id string) bool {
	prs, err := st.ListPRs(id)
	if err != nil {
		return false
	}
	for _, p := range prs {
		if p.State == "OPEN" {
			return true
		}
	}
	return false
}

// RecordPR stores a pull request that was just opened, attached or merged,
// without waiting for a refresh. Checks and comments already stored stay. A PR
// whose URL is unknown updates the recorded PR of its number.
func RecordPR(st store.API, sessionID string, pr github.PR) error {
	if pr.Number == 0 {
		return nil
	}
	cur := store.SessionPR{Number: pr.Number, URL: pr.URL, Title: pr.Title, State: pr.State, Base: pr.Base, Head: pr.Head, CI: ""}
	prs, err := st.ListPRs(sessionID)
	if err != nil {
		return err
	}
	k := prKey{store.PRRepo(pr.URL), pr.Number}
	for _, p := range prs {
		if matches(p, k) {
			cur = p
			cur.URL, cur.Title, cur.State, cur.Base, cur.Head = pick(pr.URL, p.URL), pick(pr.Title, p.Title), pr.State, pick(pr.Base, p.Base), pick(pr.Head, p.Head)
			break
		}
	}
	return st.SavePR(sessionID, cur, nil)
}

func pick(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func toStore(d github.Detail) store.SessionPR {
	pr := store.SessionPR{Number: d.Number, URL: d.URL, Title: d.Title, State: d.State, Base: d.Base, Head: d.Head,
		Draft: d.Draft, Review: d.Review, CI: d.CI, Checks: []store.Check{},
		CreatedAt: d.CreatedAt, MergedAt: d.MergedAt, ClosedAt: d.ClosedAt, Additions: d.Additions, Deletions: d.Deletions,
		ChangedFiles: d.ChangedFiles, CommitCount: d.CommitCount, Author: d.Author, Labels: d.Labels}
	for _, c := range d.Checks {
		pr.Checks = append(pr.Checks, store.Check{Name: c.Name, State: c.State, URL: c.URL})
	}
	return pr
}

func toComments(in []github.Comment) []store.PRComment {
	out := []store.PRComment{}
	for _, c := range in {
		out = append(out, store.PRComment{ID: c.ID, Author: c.Author, Kind: c.Kind, Body: c.Body, Path: c.Path, URL: c.URL, At: c.At})
	}
	return out
}

// Line is the free, deterministic one-line roll-up of a session's activity.
func Line(prs []store.SessionPR, commits []store.SessionCommit) string {
	if len(prs) == 0 && len(commits) == 0 {
		return "No commits or pull requests yet"
	}
	var parts []string
	if n := len(commits); n > 0 {
		parts = append(parts, plural(n, "commit"))
	}
	if len(prs) > 0 {
		count := map[string]int{}
		comments := 0
		var failing, pending []string
		for _, p := range prs {
			count[strings.ToLower(p.State)]++
			comments += len(p.Comments)
			if strings.EqualFold(p.State, "OPEN") {
				switch p.CI {
				case "failing":
					failing = append(failing, fmt.Sprintf("#%d", p.Number))
				case "pending":
					pending = append(pending, fmt.Sprintf("#%d", p.Number))
				}
			}
		}
		var states []string
		for _, s := range []string{"open", "merged", "closed"} {
			if count[s] > 0 {
				states = append(states, fmt.Sprintf("%d %s", count[s], s))
			}
		}
		parts = append(parts, plural(len(prs), "PR")+" ("+strings.Join(states, ", ")+")")
		if len(failing) > 0 {
			parts = append(parts, "CI failing on "+strings.Join(failing, ", "))
		}
		if len(pending) > 0 {
			parts = append(parts, "CI running on "+strings.Join(pending, ", "))
		}
		if len(failing) == 0 && len(pending) == 0 && count["open"] > 0 {
			parts = append(parts, "CI green")
		}
		if comments > 0 {
			parts = append(parts, plural(comments, "comment"))
		}
	}
	return strings.Join(parts, " · ")
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// Digest is the compact text a summary is written from: a few lines per PR
// and the latest comments and commit subjects, capped so the model reads a
// few hundred tokens rather than a transcript.
func Digest(sess store.Session, prs []store.SessionPR, commits []store.SessionCommit) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Session: %s (%s)\n", sess.Name, sess.Status)
	if p := strings.TrimSpace(sess.Prompt); p != "" {
		fmt.Fprintf(&b, "Task: %s\n", clip(p, 300))
	}
	if sess.Branch != "" {
		fmt.Fprintf(&b, "Branch: %s\n", sess.Branch)
	}
	sorted := append([]store.SessionPR(nil), prs...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Number < sorted[j].Number })
	for _, p := range sorted {
		fmt.Fprintf(&b, "\nPR #%d %q is %s", p.Number, clip(p.Title, 100), strings.ToLower(p.State))
		if p.Draft {
			b.WriteString(" (draft)")
		}
		if p.Review != "" {
			fmt.Fprintf(&b, ", review %s", strings.ToLower(strings.ReplaceAll(p.Review, "_", " ")))
		}
		fmt.Fprintf(&b, ", CI %s", orNone(p.CI))
		var bad []string
		for _, c := range p.Checks {
			if c.State == "failing" {
				bad = append(bad, c.Name)
			}
		}
		if len(bad) > 0 {
			fmt.Fprintf(&b, " (failing: %s)", clip(strings.Join(bad, ", "), 160))
		}
		b.WriteString("\n")
		recent := p.Comments
		if len(recent) > 5 {
			fmt.Fprintf(&b, "  %d earlier comments omitted\n", len(recent)-5)
			recent = recent[len(recent)-5:]
		}
		for _, c := range recent {
			fmt.Fprintf(&b, "  %s (%s): %s\n", c.Author, c.Kind, clip(oneLine(c.Body), 240))
		}
	}
	if len(commits) > 0 {
		fmt.Fprintf(&b, "\nCommits (%d, newest first):\n", len(commits))
		for i, c := range commits {
			if i == 15 {
				fmt.Fprintf(&b, "  and %d more\n", len(commits)-15)
				break
			}
			fmt.Fprintf(&b, "  %s\n", clip(c.Subject, 100))
		}
	}
	return b.String()
}

func orNone(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// Summary is a session summary and where it came from.
type Summary struct {
	Text   string    `json:"text"`
	Source string    `json:"source"` // model, cache or local
	Model  string    `json:"model,omitempty"`
	At     time.Time `json:"at"`
}

type cached struct {
	Hash string  `json:"hash"`
	Sum  Summary `json:"summary"`
}

func kvKey(id string) string { return "recap:" + id }

// Cached returns the last stored summary, if any, and whether the recorded
// activity has changed since it was written.
func Cached(st store.API, sess store.Session, a Activity) (Summary, bool, bool) {
	raw, ok, err := st.KVGet(kvKey(sess.ID))
	if err != nil || !ok {
		return Summary{}, false, false
	}
	var c cached
	if json.Unmarshal([]byte(raw), &c) != nil {
		return Summary{}, false, false
	}
	return c.Sum, true, c.Hash != hash(Digest(sess, a.PRs, a.Commits))
}

func hash(digest string) string {
	sum := sha256.Sum256([]byte(digest))
	return hex.EncodeToString(sum[:8])
}

// Summarize sums the session up as cheaply as it can. With nothing recorded it
// answers locally. When the recorded activity is unchanged since the last
// summary it returns that one for free. Otherwise it sends the short digest
// to the cheapest Claude model, and falls back to the local roll-up when
// Claude is missing or fails. claudeBin is the claude binary, or "".
func Summarize(st store.API, sess store.Session, a Activity, claudeBin string, timeout time.Duration) (Summary, error) {
	digest := Digest(sess, a.PRs, a.Commits)
	h := hash(digest)
	if raw, ok, _ := st.KVGet(kvKey(sess.ID)); ok {
		var c cached
		if json.Unmarshal([]byte(raw), &c) == nil && c.Hash == h && c.Sum.Text != "" {
			s := c.Sum
			s.Source = "cache"
			return s, nil
		}
	}
	local := Summary{Text: a.Line, Source: "local", At: time.Now()}
	if len(a.PRs) == 0 && len(a.Commits) == 0 || claudeBin == "" {
		return local, nil
	}
	prompt := "You are writing a status line for a dashboard about one coding session. In at most three short sentences, " +
		"say what was done, the state of the pull requests and CI, and what needs attention (failing checks, unanswered review comments). " +
		"Use only the facts below. No preamble, no markdown.\n\n" + digest
	out, err := headless.RunModel("claude", claudeBin, CheapModel, prompt, timeout)
	if err != nil || strings.TrimSpace(out) == "" {
		return local, nil
	}
	s := Summary{Text: strings.TrimSpace(out), Source: "model", Model: CheapModel, At: time.Now()}
	if raw, err := json.Marshal(cached{Hash: h, Sum: s}); err == nil {
		_ = st.KVSet(kvKey(sess.ID), string(raw))
	}
	return s, nil
}

// refFor is how gh is told which PR to view: its URL when that is a GitHub PR URL, else its number.
func refFor(url string, number int) string {
	if _, _, u, ok := github.ParsePRURL(url); ok {
		return u
	}
	return strconv.Itoa(number)
}
