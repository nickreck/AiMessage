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
	// cut is how clean shortens Text once it is cleaned, and label what it then puts around it: a
	// thought or a tool call reads as one bracketed line whose label is never what is cut.
	cut   cut
	label [2]string
}

// cleanedThenCut is the body with the text of each part cleaned, cut and labeled.
func (b ChatBody) cleanedThenCut(s scrubber) any {
	parts := make([]ChatPart, len(b.Parts))
	for i, p := range b.Parts {
		if p.cut.bytes > 0 {
			p.Text = p.label[0] + s.cleanThenCut(p.Text, p.cut) + p.label[1]
			p.cut, p.label = cut{}, [2]string{}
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

// How the texts of a chat message are cut. A tool call's summary, which a program wrote, has its
// paths cut to base names too; so has a permission's (see SessionBody).
var (
	textCut    = cut{bytes: maxChatText}
	thoughtCut = cut{bytes: maxChatSummary, line: true}
	toolCut    = cut{bytes: maxChatSummary, line: true, paths: true}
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

// NewChatBody makes the body of the message at index of a session's thread. Each text is kept
// whole: clean cuts it to its bound once it is cleaned.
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
	text := func(s string, c cut, before, after string) (ChatPart, bool) {
		return ChatPart{Type: ChatPartText, Text: s, cut: c, label: [2]string{before, after}}, strings.TrimSpace(s) != ""
	}
	switch p.Type {
	case chat.PartText:
		return text(p.Text, textCut, "", "")
	case chat.PartThinking:
		return text(p.Text, thoughtCut, "[thinking] ", "")
	case chat.PartTool:
		line := p.Tool
		if p.Summary != "" {
			line += ": " + p.Summary
		}
		if p.IsError {
			line += " (failed)"
		}
		return text(line, toolCut, "[tool ", "]")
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
