package githubx

import (
	"context"
	"testing"
)

func TestCreateAndDiscover(t *testing.T) {
	client := Client{Run: func(_ context.Context, dir, name string, args ...string) (string, string, error) {
		joined := name + " " + dir
		for _, arg := range args {
			joined += " " + arg
		}
		switch {
		case contains(args, "auth"):
			return "", "Logged in", nil
		case contains(args, "list"):
			return `[{"number":12,"url":"https://github.com/nickreck/promptctl/pull/12","state":"OPEN","headRefName":"feature","baseRefName":"main"}]`, "", nil
		case contains(args, "create"):
			return "https://github.com/nickreck/promptctl/pull/13\n", "", nil
		case contains(args, "view"):
			return `{"number":13,"url":"https://github.com/nickreck/promptctl/pull/13","state":"MERGED","headRefName":"agent/implement-memory","baseRefName":"main"}`, "", nil
		default:
			t.Fatalf("unexpected %s", joined)
			return "", "", nil
		}
	}}
	ok, _, err := client.Authenticated(context.Background())
	if err != nil || !ok {
		t.Fatalf("auth %v %v", ok, err)
	}
	pr, found, err := client.PRForBranch(context.Background(), "/repo", "feature")
	if err != nil || !found || pr.Number != 12 || pr.State != "open" {
		t.Fatalf("pr = %+v found=%v err=%v", pr, found, err)
	}
	created, err := client.Create(context.Background(), "/repo", "main", "agent/implement-memory", "title", "body")
	if err != nil || created.Number != 13 || created.State != "merged" {
		t.Fatalf("created = %+v err=%v", created, err)
	}
}

func contains(args []string, needle string) bool {
	for _, arg := range args {
		if arg == needle {
			return true
		}
	}
	return false
}
