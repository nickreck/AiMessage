package work

import (
	"strconv"
	"testing"

	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/store/storetest"
)

// chatUnreadMock is a store mock holding work item w1 with the given ledger and read cursor
// (none when cursor is negative).
func chatUnreadMock(entries []store.WorkEntry, cursor int64) *storetest.Mock {
	m := storetest.New()
	m.GetWorkFunc = func(id string) (store.Work, error) {
		if id != "w1" {
			return store.Work{}, store.ErrNoWork
		}
		return store.Work{ID: "w1"}, nil
	}
	m.KVGetFunc = func(key string) (string, bool, error) {
		if key != chatReadKey("w1") || cursor < 0 {
			return "", false, nil
		}
		return strconv.FormatInt(cursor, 10), true, nil
	}
	m.ListEntriesFunc = func(workID string, after int64, limit int) ([]store.WorkEntry, error) {
		out := []store.WorkEntry{}
		if workID != "w1" {
			return out, nil
		}
		for _, e := range entries {
			if e.ID > after && (limit <= 0 || len(out) < limit) {
				out = append(out, e)
			}
		}
		return out, nil
	}
	return m
}

// ChatUnread counts what Chat counts, whatever is read and whatever the ledger holds besides the chat.
func TestChatUnreadEqualsChatUnread(t *testing.T) {
	entries := []store.WorkEntry{
		{ID: 1, Kind: KindDirective, FromRole: RoleOwner, Body: "start"},
		{ID: 2, Kind: KindPlannerReply, FromRole: RoleManager, Body: "on it"},
		{ID: 3, Kind: KindProgress, FromRole: RoleSystem, Title: "Piece started"},
		{ID: 4, Kind: KindCheckpoint, FromRole: RoleManager, Title: "halfway"},
		{ID: 5, Kind: KindCheckpoint, FromRole: RoleWorker, Title: "a builder's checkpoint is not chat"},
		{ID: 6, Kind: KindOwnerQuestion, FromRole: RoleManager, Title: "Which colour?"},
		{ID: 7, Kind: KindOwnerAnswer, FromRole: RoleOwner, Body: "Blue"},
		{ID: 8, Kind: KindDirective, FromRole: RoleOwner, Title: "Owner message to the worker", Body: "mirror"},
		{ID: 9, Kind: KindDecision, FromRole: RoleManager, Title: "Chose blue"},
		{ID: 10, Kind: KindConsult, FromRole: RoleWorker, Body: "Which file?"},
	}
	for _, c := range []struct {
		name   string
		cursor int64
		want   int
	}{
		{"no cursor", -1, 4},
		{"read up to the first reply", 2, 3},
		{"read up to a non-chat entry", 3, 3},
		{"read up to the question", 6, 1},
		{"all read", 10, 0},
		{"cursor past the ledger", 99, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := &Service{Store: chatUnreadMock(entries, c.cursor)}
			v, err := s.Chat("w1")
			if err != nil {
				t.Fatal(err)
			}
			if got := s.ChatUnread("w1"); got != v.Unread || got != c.want {
				t.Fatalf("ChatUnread = %d, Chat(w1).Unread = %d, want %d", got, v.Unread, c.want)
			}
		})
	}
}

// ChatUnread reads only the entries after the read cursor, so a long ledger is not read whole.
func TestChatUnreadReadsAfterTheCursor(t *testing.T) {
	m := chatUnreadMock([]store.WorkEntry{{ID: 1, Kind: KindPlannerReply, FromRole: RoleManager}}, 7)
	(&Service{Store: m}).ChatUnread("w1")
	calls := m.Calls("ListEntries")
	if len(calls) != 1 || calls[0][1] != int64(7) || calls[0][2] != 0 {
		t.Fatalf("ListEntries calls %v, want one after the cursor 7", calls)
	}
}

func TestChatUnreadOfAnUnknownWorkItemIsZero(t *testing.T) {
	s := &Service{Store: chatUnreadMock([]store.WorkEntry{{ID: 1, Kind: KindPlannerReply, FromRole: RoleManager}}, -1)}
	if got := s.ChatUnread("nope"); got != 0 {
		t.Fatalf("ChatUnread(nope) = %d, want 0", got)
	}
}
