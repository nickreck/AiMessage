// Package github runs the pull-request commands guild needs through gh.
package github

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// PR is a pull request associated with a session.
type PR struct {
	Number int    `json:"number"`
	URL    string `json:"url"`
	State  string `json:"state"`
	Title  string `json:"title"`
	Base   string `json:"base"`
	Head   string `json:"head"`
}

// errNoPRNumber is returned when a call needs a PR number and got none.
var errNoPRNumber = errors.New("no pull request number; open or attach one first")

// ghBin is the gh executable; tests point it at a stub.
var ghBin = "gh"

func gh(dir string, args ...string) (string, error) {
	cmd := exec.Command(ghBin, args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		return "", fmt.Errorf("gh %s: %s", args[0], msg)
	}
	return stdout.String(), nil
}

// Create opens a pull request and returns its number and URL. gh pr create
// prints the new PR's URL, so the details come from a follow-up view.
func Create(dir, base, title, body string) (PR, error) {
	return CreateDraft(dir, base, title, body, false)
}

// CreateDraft is Create, opening the pull request as a draft when draft is true.
func CreateDraft(dir, base, title, body string, draft bool) (PR, error) {
	args := []string{"pr", "create", "--base", base, "--title", title, "--body", body}
	if draft {
		args = append(args, "--draft")
	}
	out, err := gh(dir, args...)
	if err != nil {
		return PR{}, err
	}
	url := strings.TrimSpace(out)
	if i := strings.LastIndex(url, "\n"); i >= 0 {
		url = strings.TrimSpace(url[i+1:])
	}
	n, convErr := strconv.Atoi(url[strings.LastIndex(url, "/")+1:])
	if convErr != nil {
		return PR{URL: url, Title: title, Base: base, State: "OPEN"}, nil
	}
	pr, err := View(dir, n)
	if err != nil {
		return PR{Number: n, URL: url, Title: title, Base: base, State: "OPEN"}, nil
	}
	if pr.Base == "" {
		pr.Base = base
	}
	return pr, nil
}

// Find returns the open PR for a head branch, if there is one.
func Find(dir, branch string) (PR, bool, error) {
	out, err := gh(dir, "pr", "list", "--head", branch, "--json", "number,url,state,title,baseRefName,headRefName", "--limit", "1")
	if err != nil {
		return PR{}, false, err
	}
	var list []struct {
		Number int    `json:"number"`
		URL    string `json:"url"`
		State  string `json:"state"`
		Title  string `json:"title"`
		Base   string `json:"baseRefName"`
		Head   string `json:"headRefName"`
	}
	if err := json.Unmarshal([]byte(out), &list); err != nil {
		return PR{}, false, err
	}
	if len(list) == 0 {
		return PR{}, false, nil
	}
	item := list[0]
	return PR{Number: item.Number, URL: item.URL, State: item.State, Title: item.Title, Base: item.Base, Head: item.Head}, true, nil
}

// Merge merges a pull request. method is merge, squash, or rebase.
func Merge(dir string, number int, method string) error {
	if number <= 0 {
		return errNoPRNumber
	}
	flag := "--merge"
	switch method {
	case "squash":
		flag = "--squash"
	case "rebase":
		flag = "--rebase"
	case "", "merge":
	default:
		return fmt.Errorf("merge method must be merge, squash, or rebase")
	}
	_, err := gh(dir, "pr", "merge", strconv.Itoa(number), flag)
	return err
}

// Ready marks a draft pull request ready for review.
func Ready(dir string, number int) error {
	if number <= 0 {
		return errNoPRNumber
	}
	_, err := gh(dir, "pr", "ready", strconv.Itoa(number))
	return err
}

// AddLabels adds labels to a pull request in one call. An empty list does
// nothing.
func AddLabels(dir string, number int, labels []string) error {
	if number <= 0 {
		return errNoPRNumber
	}
	if len(labels) == 0 {
		return nil
	}
	_, err := gh(dir, "pr", "edit", strconv.Itoa(number), "--add-label", strings.Join(labels, ","))
	return err
}

// EditBody replaces the description of a pull request.
func EditBody(dir string, number int, body string) error {
	if number <= 0 {
		return errNoPRNumber
	}
	_, err := gh(dir, "pr", "edit", strconv.Itoa(number), "--body", body)
	return err
}

// MergeMethods picks the merge method the repository allows, preferring
// squash, then merge, then rebase.
func MergeMethods(dir string) (string, error) {
	out, err := gh(dir, "repo", "view", "--json", "squashMergeAllowed,mergeCommitAllowed,rebaseMergeAllowed")
	if err != nil {
		return "", err
	}
	var raw struct {
		Squash bool `json:"squashMergeAllowed"`
		Merge  bool `json:"mergeCommitAllowed"`
		Rebase bool `json:"rebaseMergeAllowed"`
	}
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		return "", err
	}
	switch {
	case raw.Squash:
		return "squash", nil
	case raw.Merge:
		return "merge", nil
	case raw.Rebase:
		return "rebase", nil
	}
	return "", fmt.Errorf("the repository allows no merge method")
}

// View refreshes one pull request.
func View(dir string, number int) (PR, error) {
	args := []string{"pr", "view"}
	if number > 0 {
		args = append(args, strconv.Itoa(number))
	}
	out, err := gh(dir, append(args, "--json", "number,url,state,title,baseRefName,headRefName")...)
	if err != nil {
		return PR{}, err
	}
	var raw struct {
		Number int    `json:"number"`
		URL    string `json:"url"`
		State  string `json:"state"`
		Title  string `json:"title"`
		Base   string `json:"baseRefName"`
		Head   string `json:"headRefName"`
	}
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		return PR{}, err
	}
	return PR{Number: raw.Number, URL: raw.URL, State: raw.State, Title: raw.Title, Base: raw.Base, Head: raw.Head}, nil
}

// DefaultBranch asks GitHub for the repository's default branch name. It
// returns "" when gh cannot say.
func DefaultBranch(dir string) string {
	out, err := gh(dir, "repo", "view", "--json", "defaultBranchRef", "--jq", ".defaultBranchRef.name")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// Detail is a pull request with its CI checks and conversation.
type Detail struct {
	PR
	Draft  bool
	Body   string // the description
	Review string
	// MergeState is GitHub's mergeStateStatus: CLEAN, BLOCKED, BEHIND, DIRTY,
	// UNSTABLE, HAS_HOOKS or UNKNOWN.
	MergeState string
	HeadSHA    string
	// MergeSHA is the commit the merge made on the base branch; empty until it is merged.
	MergeSHA string
	CI       string
	Checks   []Check
	Comments []Comment
	// Lifecycle and size; zero when GitHub did not say.
	CreatedAt, MergedAt, ClosedAt time.Time
	Additions, Deletions          int
	ChangedFiles, CommitCount     int
	Author                        string
	Labels                        []string
}

// Check is one CI check. State is passing, failing, pending or skipped.
type Check struct {
	Name  string
	State string
	URL   string

	key string    // workflow and name, to tell reruns of one check apart
	at  time.Time // when this run started
}

// latestChecks keeps only the newest run of each check. GitHub's rollup lists
// every run, so a check that was rerun or re-triggered by a later push would
// otherwise show once per attempt, old failures included. Order of first
// appearance is kept.
func latestChecks(in []Check) []Check {
	idx := map[string]int{}
	var out []Check
	for _, c := range in {
		i, seen := idx[c.key]
		if !seen {
			idx[c.key] = len(out)
			out = append(out, c)
			continue
		}
		if !c.at.Before(out[i].at) {
			out[i] = c
		}
	}
	return out
}

// rawRollupEntry is one statusCheckRollup entry from gh: a check run or a
// commit status context.
type rawRollupEntry struct {
	Type       string    `json:"__typename"`
	Name       string    `json:"name"`
	Status     string    `json:"status"`
	Conclusion string    `json:"conclusion"`
	DetailsURL string    `json:"detailsUrl"`
	Context    string    `json:"context"`
	State      string    `json:"state"`
	TargetURL  string    `json:"targetUrl"`
	Workflow   string    `json:"workflowName"`
	StartedAt  time.Time `json:"startedAt"`
}

// checksFromRollup maps gh's rollup entries to checks, keeping only the newest
// run of each. ViewDetailRef and ListOpen share it so they never disagree.
func checksFromRollup(entries []rawRollupEntry) []Check {
	var checks []Check
	for _, c := range entries {
		ck := Check{Name: c.Name, URL: c.DetailsURL, key: c.Workflow + "\x00" + c.Name, at: c.StartedAt}
		if c.Type == "StatusContext" || (c.Name == "" && c.Context != "") {
			ck.Name, ck.URL = c.Context, c.TargetURL
			ck.key, ck.at = "ctx\x00"+c.Context, time.Time{}
			ck.State = contextState(c.State)
		} else {
			ck.State = checkRunState(c.Status, c.Conclusion)
		}
		checks = append(checks, ck)
	}
	return latestChecks(checks)
}

// Comment is a PR comment, a review, or an inline review comment.
type Comment struct {
	ID     string
	Author string
	Kind   string // comment, review or inline
	Body   string
	Path   string
	URL    string
	At     time.Time
}

type rawAuthor struct {
	Login string `json:"login"`
}

// FindAll returns every PR (open, merged or closed) whose head is the branch.
func FindAll(dir, branch string) ([]PR, error) {
	out, err := gh(dir, "pr", "list", "--head", branch, "--state", "all", "--json", "number,url,state,title,baseRefName,headRefName", "--limit", "30")
	if err != nil {
		return nil, err
	}
	var list []struct {
		Number int    `json:"number"`
		URL    string `json:"url"`
		State  string `json:"state"`
		Title  string `json:"title"`
		Base   string `json:"baseRefName"`
		Head   string `json:"headRefName"`
	}
	if err := json.Unmarshal([]byte(out), &list); err != nil {
		return nil, err
	}
	prs := make([]PR, 0, len(list))
	for _, it := range list {
		prs = append(prs, PR{Number: it.Number, URL: it.URL, State: it.State, Title: it.Title, Base: it.Base, Head: it.Head})
	}
	return prs, nil
}

// ViewDetail fetches one pull request with its checks, comments and reviews,
// and the inline review comments (a second gh call whose failure is ignored).
func ViewDetail(dir string, number int) (Detail, error) {
	return ViewDetailRef(dir, strconv.Itoa(number))
}

// ViewDetailRef is ViewDetail for a PR given as a number or a full URL. A URL
// works from any directory, so it finds PRs in repos other than dir's.
func ViewDetailRef(dir, ref string) (Detail, error) {
	out, err := gh(dir, "pr", "view", ref, "--json",
		"number,url,state,title,baseRefName,headRefName,isDraft,reviewDecision,statusCheckRollup,comments,reviews,"+
			"createdAt,closedAt,mergedAt,additions,deletions,changedFiles,commits,author,labels,body,mergeStateStatus,headRefOid,mergeCommit")
	if err != nil {
		return Detail{}, err
	}
	var raw struct {
		Number      int    `json:"number"`
		URL         string `json:"url"`
		State       string `json:"state"`
		Title       string `json:"title"`
		Base        string `json:"baseRefName"`
		Head        string `json:"headRefName"`
		IsDraft     bool   `json:"isDraft"`
		Body        string `json:"body"`
		MergeState  string `json:"mergeStateStatus"`
		HeadSHA     string `json:"headRefOid"`
		MergeCommit *struct {
			OID string `json:"oid"`
		} `json:"mergeCommit"`
		ReviewDecision string     `json:"reviewDecision"`
		CreatedAt      time.Time  `json:"createdAt"`
		ClosedAt       time.Time  `json:"closedAt"`
		MergedAt       time.Time  `json:"mergedAt"`
		Additions      int        `json:"additions"`
		Deletions      int        `json:"deletions"`
		ChangedFiles   int        `json:"changedFiles"`
		Commits        []struct{} `json:"commits"`
		Author         rawAuthor  `json:"author"`
		Labels         []struct {
			Name string `json:"name"`
		} `json:"labels"`
		Rollup   []rawRollupEntry `json:"statusCheckRollup"`
		Comments []struct {
			ID        string    `json:"id"`
			Author    rawAuthor `json:"author"`
			Body      string    `json:"body"`
			URL       string    `json:"url"`
			CreatedAt time.Time `json:"createdAt"`
		} `json:"comments"`
		Reviews []struct {
			ID          string    `json:"id"`
			Author      rawAuthor `json:"author"`
			Body        string    `json:"body"`
			State       string    `json:"state"`
			SubmittedAt time.Time `json:"submittedAt"`
		} `json:"reviews"`
	}
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		return Detail{}, err
	}
	d := Detail{
		PR:         PR{Number: raw.Number, URL: raw.URL, State: raw.State, Title: raw.Title, Base: raw.Base, Head: raw.Head},
		Draft:      raw.IsDraft,
		Body:       raw.Body,
		MergeState: raw.MergeState,
		HeadSHA:    raw.HeadSHA,
		Review:     raw.ReviewDecision,
		CreatedAt:  raw.CreatedAt, MergedAt: raw.MergedAt, ClosedAt: raw.ClosedAt,
		Additions: raw.Additions, Deletions: raw.Deletions, ChangedFiles: raw.ChangedFiles,
		CommitCount: len(raw.Commits), Author: raw.Author.Login,
	}
	if raw.MergeCommit != nil {
		d.MergeSHA = raw.MergeCommit.OID
	}
	for _, l := range raw.Labels {
		d.Labels = append(d.Labels, l.Name)
	}
	d.Checks = checksFromRollup(raw.Rollup)
	d.CI = Rollup(d.Checks)
	for _, c := range raw.Comments {
		d.Comments = append(d.Comments, Comment{ID: c.ID, Author: c.Author.Login, Kind: "comment", Body: c.Body, URL: c.URL, At: c.CreatedAt})
	}
	for _, r := range raw.Reviews {
		body := strings.TrimSpace(r.Body)
		if body == "" && r.State == "COMMENTED" {
			continue // a bare container for inline comments, listed below
		}
		label := strings.ToLower(strings.ReplaceAll(r.State, "_", " "))
		if body == "" {
			body = label
		} else {
			body = label + ": " + body
		}
		d.Comments = append(d.Comments, Comment{ID: r.ID, Author: r.Author.Login, Kind: "review", Body: body, URL: raw.URL, At: r.SubmittedAt})
	}
	// The repo comes from the PR's own URL, so a PR in another repo than dir's still gets its inline comments.
	repo := "{owner}/{repo}"
	if r, _, _, ok := ParsePRURL(raw.URL); ok {
		repo = r
	}
	if inline, err := gh(dir, "api", fmt.Sprintf("repos/%s/pulls/%d/comments", repo, raw.Number), "--paginate"); err == nil {
		var rc []struct {
			ID        int64     `json:"id"`
			User      rawAuthor `json:"user"`
			Body      string    `json:"body"`
			Path      string    `json:"path"`
			HTMLURL   string    `json:"html_url"`
			CreatedAt time.Time `json:"created_at"`
		}
		if json.Unmarshal([]byte(inline), &rc) == nil {
			for _, c := range rc {
				d.Comments = append(d.Comments, Comment{ID: "r" + strconv.FormatInt(c.ID, 10), Author: c.User.Login, Kind: "inline", Body: c.Body, Path: c.Path, URL: c.HTMLURL, At: c.CreatedAt})
			}
		}
	}
	sort.SliceStable(d.Comments, func(i, j int) bool { return d.Comments[i].At.Before(d.Comments[j].At) })
	return d, nil
}

func checkRunState(status, conclusion string) string {
	if !strings.EqualFold(status, "COMPLETED") {
		return "pending"
	}
	switch strings.ToUpper(conclusion) {
	case "SUCCESS":
		return "passing"
	case "NEUTRAL", "SKIPPED":
		return "skipped"
	case "":
		return "pending"
	}
	return "failing" // failure, cancelled, timed out, action required, stale
}

func contextState(state string) string {
	switch strings.ToUpper(state) {
	case "SUCCESS":
		return "passing"
	case "FAILURE", "ERROR":
		return "failing"
	}
	return "pending"
}

// Rollup is the overall CI state of a set of checks: failing if any failed,
// else pending if any is running, else passing, or none when there are no
// checks that count.
func Rollup(checks []Check) string {
	state := "none"
	for _, c := range checks {
		switch c.State {
		case "failing":
			return "failing"
		case "pending":
			state = "pending"
		case "passing":
			if state == "none" {
				state = "passing"
			}
		}
	}
	return state
}

// Issue is a GitHub issue.
type Issue struct {
	Number int
	Title  string
	Body   string
	URL    string
	State  string // OPEN or CLOSED
	Labels []string
}

// Issues lists the repository's issues, open and closed, newest first. Pull
// requests are not issues here. It needs gh signed in; a repo without a GitHub
// remote returns an error.
func Issues(dir string) ([]Issue, error) {
	out, err := gh(dir, "issue", "list", "--state", "all", "--limit", "200",
		"--json", "number,title,body,url,state,labels")
	if err != nil {
		return nil, err
	}
	var raw []struct {
		Number int    `json:"number"`
		Title  string `json:"title"`
		Body   string `json:"body"`
		URL    string `json:"url"`
		State  string `json:"state"`
		Labels []struct {
			Name string `json:"name"`
		} `json:"labels"`
	}
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		return nil, err
	}
	list := make([]Issue, 0, len(raw))
	for _, it := range raw {
		is := Issue{Number: it.Number, Title: it.Title, Body: it.Body, URL: it.URL, State: strings.ToUpper(it.State)}
		for _, l := range it.Labels {
			is.Labels = append(is.Labels, l.Name)
		}
		list = append(list, is)
	}
	return list, nil
}

// errNoIssueNumber is returned when a call needs an issue number and got none.
var errNoIssueNumber = errors.New("no issue number; create or pull the issue first")

var issueURL = regexp.MustCompile(`/issues/([0-9]+)$`)

// CreateIssue opens an issue in the repository and returns it, open. gh issue
// create prints the new issue's URL, which carries its number.
func CreateIssue(dir, title, body string) (Issue, error) {
	out, err := gh(dir, "issue", "create", "--title", title, "--body", body)
	if err != nil {
		return Issue{}, err
	}
	url := strings.TrimSpace(out)
	if i := strings.LastIndex(url, "\n"); i >= 0 {
		url = strings.TrimSpace(url[i+1:])
	}
	m := issueURL.FindStringSubmatch(url)
	if m == nil {
		return Issue{}, fmt.Errorf("gh issue create: the issue may have been created, but its number could not be read from %q", strings.TrimSpace(out))
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return Issue{}, fmt.Errorf("gh issue create: %w", err)
	}
	return Issue{Number: n, Title: title, Body: body, URL: url, State: "OPEN"}, nil
}

// SetIssueState closes an issue, or reopens it when open is true.
func SetIssueState(dir string, number int, open bool) error {
	if number <= 0 {
		return errNoIssueNumber
	}
	verb := "close"
	if open {
		verb = "reopen"
	}
	_, err := gh(dir, "issue", verb, strconv.Itoa(number))
	return err
}

// OpenPR is an open pull request with the state a list needs: the CI rollup
// (failing, pending, passing or none), gh's review decision (CHANGES_REQUESTED,
// APPROVED, REVIEW_REQUIRED or empty) and whether it is a draft.
type OpenPR struct {
	PR
	CI     string `json:"ci"`
	Review string `json:"review,omitempty"`
	Draft  bool   `json:"draft,omitempty"`
}

// ListOpen returns the repository's open pull requests, newest first.
func ListOpen(dir string) ([]OpenPR, error) {
	out, err := gh(dir, "pr", "list", "--state", "open", "--json",
		"number,url,state,title,baseRefName,headRefName,statusCheckRollup,reviewDecision,isDraft", "--limit", "100")
	if err != nil {
		return nil, err
	}
	var list []struct {
		Number         int              `json:"number"`
		URL            string           `json:"url"`
		State          string           `json:"state"`
		Title          string           `json:"title"`
		Base           string           `json:"baseRefName"`
		Head           string           `json:"headRefName"`
		IsDraft        bool             `json:"isDraft"`
		ReviewDecision string           `json:"reviewDecision"`
		Rollup         []rawRollupEntry `json:"statusCheckRollup"`
	}
	if err := json.Unmarshal([]byte(out), &list); err != nil {
		return nil, err
	}
	prs := make([]OpenPR, 0, len(list))
	for _, item := range list {
		prs = append(prs, OpenPR{
			PR:     PR{Number: item.Number, URL: item.URL, State: item.State, Title: item.Title, Base: item.Base, Head: item.Head},
			CI:     Rollup(checksFromRollup(item.Rollup)),
			Review: item.ReviewDecision,
			Draft:  item.IsDraft,
		})
	}
	sort.SliceStable(prs, func(i, j int) bool { return prs[i].Number > prs[j].Number })
	return prs, nil
}

var prURL = regexp.MustCompile(`https://github\.com/([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)/pull/([0-9]+)`)

// ParsePRURL splits a pull request URL found in text into "owner/name" and its number.
func ParsePRURL(s string) (repo string, number int, url string, ok bool) {
	m := prURL.FindStringSubmatch(s)
	if m == nil {
		return "", 0, "", false
	}
	n, err := strconv.Atoi(m[2])
	if err != nil {
		return "", 0, "", false
	}
	return m[1], n, m[0], true
}

// ActiveRuns is how many Actions runs for commit sha have not finished. The checks rollup lists only
// the jobs created so far, and a job that waits on another (needs:) is missing until it starts, so a
// green rollup alone can come while CI is still going.
func ActiveRuns(dir, sha string) (int, error) {
	out, err := gh(dir, "run", "list", "--commit", sha, "--json", "status", "--limit", "100")
	if err != nil {
		return 0, err
	}
	var runs []struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal([]byte(out), &runs); err != nil {
		return 0, fmt.Errorf("gh run list: %w", err)
	}
	n := 0
	for _, r := range runs {
		if r.Status != "completed" {
			n++
		}
	}
	return n, nil
}

// Run is one GitHub Actions workflow run, as of its latest attempt (1 for a run never re-run).
// Conclusion is success, failure, cancelled, timed_out and the like once it completed.
type Run struct {
	ID         int64
	Attempt    int
	HeadSHA    string
	Conclusion string
	URL        string
	// CreatedAt is when the run started and UpdatedAt when it last changed: when it finished, for a
	// completed run.
	CreatedAt, UpdatedAt time.Time
}

// WorkflowRuns lists the completed runs of workflow (a file name like deploy.yml, or its name) on
// branch, newest first.
func WorkflowRuns(dir, workflow, branch string) ([]Run, error) {
	out, err := gh(dir, "run", "list", "--workflow", workflow, "--branch", branch, "--status", "completed",
		"--json", "databaseId,attempt,headSha,conclusion,createdAt,updatedAt,url", "--limit", "50")
	if err != nil {
		return nil, err
	}
	var raw []struct {
		ID         int64     `json:"databaseId"`
		Attempt    int       `json:"attempt"`
		HeadSHA    string    `json:"headSha"`
		Conclusion string    `json:"conclusion"`
		CreatedAt  time.Time `json:"createdAt"`
		UpdatedAt  time.Time `json:"updatedAt"`
		URL        string    `json:"url"`
	}
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		return nil, fmt.Errorf("gh run list: %w", err)
	}
	runs := make([]Run, len(raw))
	for i, r := range raw {
		runs[i] = Run{ID: r.ID, Attempt: r.Attempt, HeadSHA: r.HeadSHA, Conclusion: r.Conclusion, URL: r.URL, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
	}
	sort.SliceStable(runs, func(i, j int) bool { return runs[i].CreatedAt.After(runs[j].CreatedAt) })
	return runs, nil
}

// AttemptURL is the page of the run's latest attempt: the run's own page for its first attempt, so
// each attempt has its own address.
func (r Run) AttemptURL() string {
	if r.Attempt <= 1 {
		return r.URL
	}
	return fmt.Sprintf("%s/attempts/%d", r.URL, r.Attempt)
}

// Contains reports whether commit head contains commit base: head is base or comes after it.
func Contains(dir, base, head string) (bool, error) {
	out, err := gh(dir, "api", fmt.Sprintf("repos/{owner}/{repo}/compare/%s...%s", base, head), "--jq", ".status")
	if err != nil {
		return false, err
	}
	switch status := strings.TrimSpace(out); status {
	case "identical", "ahead":
		return true, nil
	case "behind", "diverged":
		return false, nil
	default:
		return false, fmt.Errorf("gh api compare: unknown status %q", status)
	}
}
