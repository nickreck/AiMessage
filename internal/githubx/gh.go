package githubx

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
)

type PullRequest struct {
	Number     int    `json:"number"`
	URL        string `json:"url"`
	State      string `json:"state"`
	Head       string `json:"headRefName"`
	Base       string `json:"baseRefName"`
	Repository string `json:"repository"`
}

type Runner func(ctx context.Context, dir, name string, args ...string) (string, string, error)

type Client struct {
	Run Runner
}

func New() Client {
	return Client{Run: Exec}
}

func Exec(ctx context.Context, dir, name string, args ...string) (string, string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

func (c Client) run(ctx context.Context, dir string, args ...string) (string, string, error) {
	run := c.Run
	if run == nil {
		run = Exec
	}
	return run(ctx, dir, "gh", args...)
}

func (c Client) Authenticated(ctx context.Context) (bool, string, error) {
	_, stderr, err := c.run(ctx, "", "auth", "status")
	if err != nil {
		detail := strings.TrimSpace(stderr)
		if detail == "" {
			detail = err.Error()
		}
		return false, detail, nil
	}
	return true, "authenticated", nil
}

func (c Client) Repository(ctx context.Context, dir string) (string, error) {
	out, stderr, err := c.run(ctx, dir, "repo", "view", "--json", "nameWithOwner")
	if err != nil {
		return "", fmt.Errorf("gh repo view: %s", strings.TrimSpace(stderr))
	}
	var payload struct {
		Name string `json:"nameWithOwner"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		return "", err
	}
	return payload.Name, nil
}

func (c Client) PRForBranch(ctx context.Context, dir, branch string) (PullRequest, bool, error) {
	out, stderr, err := c.run(ctx, dir, "pr", "list", "--head", branch, "--json", "number,url,state,headRefName,baseRefName", "--limit", "1")
	if err != nil {
		return PullRequest{}, false, fmt.Errorf("gh pr list: %s", strings.TrimSpace(stderr))
	}
	prs, err := decodePRs(out)
	if err != nil {
		return PullRequest{}, false, err
	}
	if len(prs) == 0 {
		return PullRequest{}, false, nil
	}
	return prs[0], true, nil
}

func (c Client) View(ctx context.Context, dir string, number int) (PullRequest, error) {
	out, stderr, err := c.run(ctx, dir, "pr", "view", fmt.Sprintf("%d", number), "--json", "number,url,state,headRefName,baseRefName")
	if err != nil {
		return PullRequest{}, fmt.Errorf("gh pr view: %s", strings.TrimSpace(stderr))
	}
	var pr PullRequest
	if err := json.Unmarshal([]byte(out), &pr); err != nil {
		return PullRequest{}, err
	}
	pr.State = strings.ToLower(pr.State)
	return pr, nil
}

func (c Client) Create(ctx context.Context, dir, base, head, title, body string) (PullRequest, error) {
	out, stderr, err := c.run(ctx, dir, "pr", "create", "--base", base, "--head", head, "--title", title, "--body", body)
	if err != nil {
		return PullRequest{}, fmt.Errorf("gh pr create: %s", strings.TrimSpace(stderr))
	}
	url := strings.TrimSpace(out)
	number := numberFromURL(url)
	if number == 0 {
		return PullRequest{URL: url, Head: head, Base: base, State: "open"}, nil
	}
	pr, err := c.View(ctx, dir, number)
	if err != nil {
		return PullRequest{Number: number, URL: url, Head: head, Base: base, State: "open"}, nil
	}
	if pr.URL == "" {
		pr.URL = url
	}
	return pr, nil
}

func decodePRs(out string) ([]PullRequest, error) {
	var prs []PullRequest
	if err := json.Unmarshal([]byte(out), &prs); err != nil {
		return nil, err
	}
	for i := range prs {
		prs[i].State = strings.ToLower(prs[i].State)
	}
	return prs, nil
}

func numberFromURL(url string) int {
	url = strings.TrimSpace(url)
	i := strings.LastIndex(url, "/")
	if i < 0 {
		return 0
	}
	var n int
	fmt.Sscanf(url[i+1:], "%d", &n)
	return n
}
