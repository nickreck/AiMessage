// Package github runs the pull-request commands agentctl needs through gh.
package github

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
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
	out, err := gh(dir, "pr", "create", "--base", base, "--title", title, "--body", body)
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
		return fmt.Errorf("no pull request number; open or attach one first")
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
