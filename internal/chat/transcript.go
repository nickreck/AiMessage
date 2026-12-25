package chat

import (
	"bufio"
	"encoding/json"
	"io"
	"strings"
	"time"
)

// FromClaudeTranscript rebuilds a thread from the file Claude Code saves for a
// session, so a conversation that began in the terminal is already there when
// the session is opened as a chat. The lines have the same shape as the
// stream-json output, so they go through the same parser; the differences are
// that the user's own messages are in the file, and that some user lines are
// bookkeeping (hook feedback, slash command output) that was never a message.
func FromClaudeTranscript(r io.Reader) []Message {
	c := newConvo()
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), maxLine)
	for sc.Scan() {
		var l struct {
			Type        string          `json:"type"`
			IsMeta      bool            `json:"isMeta"`
			IsSidechain bool            `json:"isSidechain"`
			Timestamp   string          `json:"timestamp"`
			Message     json.RawMessage `json:"message"`
		}
		if json.Unmarshal(sc.Bytes(), &l) != nil || l.IsSidechain || l.IsMeta {
			continue
		}
		at, _ := time.Parse(time.RFC3339Nano, l.Timestamp)
		c.now = func() time.Time { return at }
		switch l.Type {
		case "assistant":
			c.assistant(l.Message, "") // sidechains are skipped above
		case "user":
			c.toolResults(l.Message)
			if text := userText(l.Message); text != "" {
				c.userSent(text, nil)
			}
		}
	}
	out := make([]Message, len(c.messages))
	for i, m := range c.messages {
		m.Streaming = false
		m.Delivered = m.Role == RoleUser // anything in the file was taken by the agent
		out[i] = m
	}
	return out
}

// userText is what the person typed in a transcript's user line: a plain string,
// or the text blocks of a list. Tool results and tool-generated notices are not.
func userText(raw json.RawMessage) string {
	var m struct {
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	var s string
	if json.Unmarshal(m.Content, &s) == nil {
		return visibleUserText(s)
	}
	var blocks []apiBlock
	if json.Unmarshal(m.Content, &blocks) != nil {
		return ""
	}
	var parts []string
	for _, b := range blocks {
		if b.Type == "text" {
			if t := visibleUserText(b.Text); t != "" {
				parts = append(parts, t)
			}
		}
	}
	return strings.Join(parts, "\n\n")
}

// visibleUserText drops the lines Claude Code writes as user turns that the
// person did not type.
func visibleUserText(s string) string {
	s = strings.TrimSpace(s)
	for _, skip := range []string{"Stop hook feedback:", "<command-name>", "<local-command", "<command-message>", "Caveat: The messages below"} {
		if strings.HasPrefix(s, skip) {
			return ""
		}
	}
	return s
}
