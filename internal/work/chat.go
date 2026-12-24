package work

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nickreck/guild/internal/store"
)

// Chat item authors and kinds.
const (
	ChatFromYou     = "you"
	ChatFromPlanner = "planner"

	ChatMessage  = "message"
	ChatReply    = "reply"
	ChatQuestion = "question"
	ChatAnswer   = "answer"
	ChatUpdate   = "update"
)

// ChatItem is one line of the owner's conversation with the planner.
type ChatItem struct {
	ID         int64     `json:"id"`
	At         time.Time `json:"at"`
	From       string    `json:"from"` // you or planner
	Kind       string    `json:"kind"` // message, reply, question, answer or update
	Title      string    `json:"title,omitempty"`
	Text       string    `json:"text"`
	ReplyTo    int64     `json:"reply_to,omitempty"`
	QuestionID int64     `json:"question_id,omitempty"`
	// Open is true for a question nobody answered yet.
	Open bool `json:"open,omitempty"`
	// Questions is the question's payload as the ledger entry has it: a list of
	// {question, header?, options?, multi_select?}.
	Questions any `json:"questions,omitempty"`
}

// ChatView is the owner-facing conversation of a work item, oldest first. Unread counts the
// planner's items after LastRead.
type ChatView struct {
	Messages []ChatItem `json:"messages"`
	Unread   int        `json:"unread"`
	LastRead int64      `json:"last_read"`
}

func chatReadKey(workID string) string { return "chatread:" + workID }

// isOwnerMessage reports whether a ledger entry is something the owner typed to the planner (not a
// shape correction or a mirror of what they told the builder).
func isOwnerMessage(e store.WorkEntry) bool {
	return e.Kind == KindDirective && e.FromRole == RoleOwner && e.Data["shape"] == nil && e.Title != "Owner message to the worker"
}

// chatItem maps a ledger entry to a chat item; ok is false for entries that are not part of the chat.
func chatItem(e store.WorkEntry) (ChatItem, bool) {
	it := ChatItem{ID: e.ID, At: e.At, Title: e.Title, Text: strings.TrimSpace(e.Body), ReplyTo: e.ReplyTo}
	switch {
	case isOwnerMessage(e):
		it.From, it.Kind, it.Title = ChatFromYou, ChatMessage, ""
	case e.Kind == KindPlannerReply:
		it.From, it.Kind, it.Title = ChatFromPlanner, ChatReply, ""
	case e.Kind == KindOwnerQuestion:
		it.From, it.Kind, it.ReplyTo = ChatFromPlanner, ChatQuestion, 0
		it.QuestionID, it.Open = e.ID, e.ResolvedAt == nil
		if qs, ok := e.Data["questions"]; ok {
			it.Questions = qs
		}
		if t := questionsText(e.Data["questions"]); t != "" {
			it.Text = t
		} else if it.Text == "" {
			it.Text = e.Title
		}
	case e.Kind == KindOwnerAnswer:
		it.From, it.Kind = ChatFromYou, ChatAnswer
	case (e.Kind == KindCheckpoint || e.Kind == KindDecision) && e.FromRole == RoleManager:
		it.From, it.Kind = ChatFromPlanner, ChatUpdate
	default:
		return ChatItem{}, false
	}
	return it, true
}

// questionsText renders an owner question's payload as plain text, one question per line.
func questionsText(v any) string {
	list, _ := v.([]any)
	var lines []string
	for _, q := range list {
		switch t := q.(type) {
		case string:
			lines = append(lines, strings.TrimSpace(t))
		case map[string]any:
			if text, _ := t["question"].(string); strings.TrimSpace(text) != "" {
				lines = append(lines, strings.TrimSpace(text))
			}
		}
	}
	return strings.Join(lines, "\n")
}

// Chat is the owner's conversation with the planner: their messages and answers, and the planner's
// replies, questions and updates, oldest first. It is a read model over the ledger.
func (s *Service) Chat(workID string) (ChatView, error) {
	if _, err := s.Store.GetWork(workID); err != nil {
		return ChatView{}, err
	}
	es, err := s.Store.ListEntries(workID, 0, 0)
	if err != nil {
		return ChatView{}, err
	}
	view := ChatView{Messages: []ChatItem{}, LastRead: s.chatRead(workID)}
	for _, e := range es {
		it, ok := chatItem(e)
		if !ok {
			continue
		}
		view.Messages = append(view.Messages, it)
		if it.From == ChatFromPlanner && it.ID > view.LastRead {
			view.Unread++
		}
	}
	return view, nil
}

// ChatUnread is the number of planner items in the chat the owner has not read, as Chat counts
// them. It reads only the ledger entries after the read cursor; an unknown work item has none.
func (s *Service) ChatUnread(workID string) int {
	es, err := s.Store.ListEntries(workID, s.chatRead(workID), 0)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range es {
		if it, ok := chatItem(e); ok && it.From == ChatFromPlanner {
			n++
		}
	}
	return n
}

func (s *Service) chatRead(workID string) int64 {
	v, ok, _ := s.Store.KVGet(chatReadKey(workID))
	if !ok {
		return 0
	}
	n, _ := strconv.ParseInt(v, 10, 64)
	return n
}

// MarkChatRead records that the owner has read the chat up to the entry upTo. It only moves forward.
func (s *Service) MarkChatRead(workID string, upTo int64) (ChatView, error) {
	if _, err := s.Store.GetWork(workID); err != nil {
		return ChatView{}, err
	}
	if upTo < 0 {
		return ChatView{}, fmt.Errorf("%w: up_to must not be negative", ErrBadRequest)
	}
	defer s.lock(workID)()
	if upTo > s.chatRead(workID) {
		if err := s.Store.KVSet(chatReadKey(workID), strconv.FormatInt(upTo, 10)); err != nil {
			return ChatView{}, err
		}
		s.changed(workID)
	}
	return s.Chat(workID)
}
