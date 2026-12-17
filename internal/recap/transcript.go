package recap

import (
	"encoding/json"
	"io"
	"os"
	"strings"
	"sync"

	"github.com/nickreck/aimessage/internal/agents"
	"github.com/nickreck/aimessage/internal/claudetranscript"
	"github.com/nickreck/aimessage/internal/github"
	"github.com/nickreck/aimessage/internal/store"
)

// transcriptPRs returns the URLs of pull requests the agent opened with `gh pr create`,
// read from its Claude transcript. A session that works outside its own branch (a chat
// started without a repo, or one that opens PRs from another checkout) has nothing to
// search GitHub by, so this is how its PRs are found. Only URLs printed by that command
// count: a link merely mentioned or pasted in the conversation is not the session's PR.
func transcriptPRs(sess store.Session) []string {
	if sess.Tool != agents.Claude {
		return nil
	}
	path := agents.ClaudeTranscript(sess.ProviderSession)
	if path == "" {
		return nil
	}
	return scanCached(path)
}

type scanned struct {
	size int64
	urls []string
}

var (
	scanMu    sync.Mutex
	scanCache = map[string]scanned{}
)

// scanCached rereads a transcript only when it has grown.
func scanCached(path string) []string {
	st, err := os.Stat(path)
	if err != nil {
		return nil
	}
	scanMu.Lock()
	c, ok := scanCache[path]
	scanMu.Unlock()
	if ok && c.size == st.Size() {
		return c.urls
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	urls := prURLsFromTranscript(f)
	scanMu.Lock()
	scanCache[path] = scanned{size: st.Size(), urls: urls}
	scanMu.Unlock()
	return urls
}

// ownsPR reports whether a shell command acts on a PR of the session's own: it creates one, or
// views or changes the current branch's PR (no PR argument, only flags). `gh pr view 99` or a
// pasted URL reads somebody else's, and is not the session's.
func ownsPR(command string) bool {
	if strings.Contains(command, "gh pr create") {
		return true
	}
	for _, verb := range []string{"view", "ready", "merge", "edit", "checks"} {
		cmd := command
		for {
			i := strings.Index(cmd, "gh pr "+verb)
			if i < 0 {
				break
			}
			cmd = cmd[i+len("gh pr "+verb):]
			rest := strings.Fields(cmd)
			if len(rest) == 0 || strings.HasPrefix(rest[0], "-") || strings.ContainsAny(rest[0][:1], "|;&)") {
				return true
			}
		}
	}
	return false
}

// prURLsFromTranscript finds the results of Bash calls that created or acted on the session's own PR.
func prURLsFromTranscript(r io.Reader) []string {
	creating := map[string]bool{} // tool_use ids of gh pr create commands
	var urls []string
	seen := map[string]bool{}
	_, _, _ = claudetranscript.ScanLines(r, claudetranscript.MaxLineBytes, func(b []byte) {
		var l struct {
			Message struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(b, &l) != nil {
			return
		}
		var blocks []struct {
			Type      string                   `json:"type"`
			ID        string                   `json:"id"`
			Name      string                   `json:"name"`
			Input     struct{ Command string } `json:"input"`
			ToolUseID string                   `json:"tool_use_id"`
			Content   json.RawMessage          `json:"content"`
		}
		if json.Unmarshal(l.Message.Content, &blocks) != nil {
			return
		}
		for _, blk := range blocks {
			switch blk.Type {
			case "tool_use":
				if blk.Name == "Bash" && ownsPR(blk.Input.Command) {
					creating[blk.ID] = true
				}
			case "tool_result":
				if !creating[blk.ToolUseID] {
					continue
				}
				if _, _, url, ok := github.ParsePRURL(resultText(blk.Content)); ok && !seen[url] {
					seen[url] = true
					urls = append(urls, url)
				}
			}
		}
	})
	return urls
}

// resultText is a tool result's text, which Claude writes as a string or a list of text blocks.
func resultText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) != nil {
		return ""
	}
	var b strings.Builder
	for _, p := range parts {
		b.WriteString(p.Text)
		b.WriteByte('\n')
	}
	return b.String()
}
