package cloudsync

import (
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/nickreck/guild/internal/chat"
	"github.com/nickreck/guild/internal/cloud/wire"
)

// ChatBody is the body of a chat record: one message of a session's thread, its record id
// "<session>/<index>". Only text goes up: a thinking or tool part becomes a text part saying what
// it was, and an attachment is named by its base name, never by where it is kept.
type ChatBody struct {
	SessionID string     `json:"session_id"`
	Index     int        `json:"index"`
	Role      string     `json:"role"`
	At        time.Time  `json:"at"`
	Parts     []ChatPart `json:"parts"`
}

// ChatPart is one part of a chat message: {"type":"text","text"} or {"type":"attachment","name"}.
type ChatPart struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
	Name string `json:"name,omitempty"`
	// tool marks the text of a tool call, which a program wrote: its paths are cut to base names.
	tool bool
}

// withPathsScrubbed is the body with the paths of its tool parts scrubbed (scrubPaths); the text
// of its other parts is the person's or the agent's own, and clean only scrubs it.
func (b ChatBody) withPathsScrubbed(s scrubber) any {
	parts := make([]ChatPart, len(b.Parts))
	for i, p := range b.Parts {
		if p.tool {
			p.Text = s.scrubPaths(p.Text)
		}
		parts[i] = p
	}
	b.Parts = parts
	return b
}

// Chat part types.
const (
	ChatPartText       = "text"
	ChatPartAttachment = "attachment"
)

// Text bounds of a chat message, so one long answer stays well under the cloud's 1 MiB and a
// thought or a tool call reads as one line.
const (
	maxChatText    = 100_000
	maxChatSummary = 300
)

// ChatRecordID is the record id of a session's message at index.
func ChatRecordID(session string, index int) string {
	return session + "/" + strconv.Itoa(index)
}

// ChatSnapshots are the chat records of a session's thread, one per message, numbered by its
// place in the thread. A message still being written keeps its number as it grows, so it is
// updated, not sent again as another.
func ChatSnapshots(session string, msgs []chat.Message) []Snapshot {
	out := make([]Snapshot, 0, len(msgs))
	for i, m := range msgs {
		out = append(out, Snapshot{Kind: wire.KindChat, ID: ChatRecordID(session, i), Body: NewChatBody(session, i, m)})
	}
	return out
}

// NewChatBody makes the body of the message at index of a session's thread.
func NewChatBody(session string, index int, m chat.Message) ChatBody {
	b := ChatBody{SessionID: session, Index: index, Role: m.Role, At: m.At, Parts: []ChatPart{}}
	for _, p := range m.Parts {
		if cp, ok := chatPart(p); ok {
			b.Parts = append(b.Parts, cp)
		}
	}
	return b
}

// chatPart is what goes up of a part, and false for a part with nothing to show.
func chatPart(p chat.Part) (ChatPart, bool) {
	text := func(s string) (ChatPart, bool) {
		return ChatPart{Type: ChatPartText, Text: s}, strings.TrimSpace(s) != ""
	}
	switch p.Type {
	case chat.PartText:
		return text(truncate(p.Text, maxChatText))
	case chat.PartThinking:
		if strings.TrimSpace(p.Text) == "" {
			return ChatPart{}, false
		}
		return text("[thinking] " + oneLine(p.Text, maxChatSummary))
	case chat.PartTool:
		line := p.Tool
		if p.Summary != "" {
			line += ": " + p.Summary
		}
		if p.IsError {
			line += " (failed)"
		}
		part, ok := text("[tool " + oneLine(line, maxChatSummary) + "]")
		part.tool = true
		return part, ok
	case chat.PartImage, chat.PartFile:
		return ChatPart{Type: ChatPartAttachment, Name: attachmentName(p)}, true
	}
	return ChatPart{}, false
}

// attachmentName is the base name of an attachment: its name, else the file it is kept in.
func attachmentName(p chat.Part) string {
	for _, n := range []string{p.Name, p.Path} {
		if base := filepath.Base(strings.ReplaceAll(n, `\`, "/")); n != "" && base != "." && base != "/" {
			return base
		}
	}
	return p.Type
}

// oneLine joins s onto one line and cuts it to n runes.
func oneLine(s string, n int) string {
	return truncate(strings.Join(strings.Fields(s), " "), n)
}
