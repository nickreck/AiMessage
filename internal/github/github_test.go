package github

import "testing"

func TestParsePRURL(t *testing.T) {
	repo, n, url, ok := ParsePRURL("remote: done\nhttps://github.com/nickreck/AiMessage/pull/115\n")
	if !ok || repo != "nickreck/AiMessage" || n != 115 || url != "https://github.com/nickreck/AiMessage/pull/115" {
		t.Fatalf("got %q %d %q %v", repo, n, url, ok)
	}
	if _, _, _, ok := ParsePRURL("https://github.com/o/r/issues/4"); ok {
		t.Fatal("an issue URL is not a PR")
	}
}
