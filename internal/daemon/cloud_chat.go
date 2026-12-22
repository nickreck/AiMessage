package daemon

import (
	"github.com/nickreck/guild/internal/chat"
	"github.com/nickreck/guild/internal/cloud/wire"
	"github.com/nickreck/guild/internal/cloudsync"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/usage"
)

// sessionSnapshots are the records of a session that syncs: the session, with what it costs (from
// the usage events), the branch it works on and what its chat says of the permissions it waits on,
// its context and its permission mode, and one chat record per message of its thread as it is now,
// a message still being written included. Snapshots leaves private sessions out before this is
// called, so a private thread is never read for the cloud.
func (l cloudLocal) sessionSnapshots(sess store.Session, events []store.Usage) []cloudsync.Snapshot {
	read := l.conversation
	if read == nil {
		read = l.liveConversation
	}
	in := cloudsync.SessionWith{Session: sess, Chat: read(sess.ID), Branch: l.branchOf(sess)}
	if c := usage.Session(sess.ID, events); c.CostMicros != nil {
		in.CostUSD = float64(*c.CostMicros) / 1e6
	}
	return append([]cloudsync.Snapshot{{Kind: wire.KindSession, ID: sess.ID, Body: cloudsync.NewSessionBody(in)}},
		cloudsync.ChatSnapshots(sess.ID, in.Chat.Messages)...)
}

// liveConversation is one snapshot of a session's running chat, so its thread, waiting permissions
// and context agree; a session not running has its saved thread and nothing else.
func (l cloudLocal) liveConversation(session string) chat.Snapshot {
	if ch, err := l.s.sess.Chat(session); err == nil {
		return ch.Snapshot()
	}
	return chat.Snapshot{Messages: l.s.sess.Thread(session)}
}

// branchOf is the branch a session works on: as its git status last said while it runs, else as
// it was stored.
func (l cloudLocal) branchOf(sess store.Session) string {
	if row, err := l.s.sess.Get(sess.ID); err == nil && row.Git.Branch != "" {
		return row.Git.Branch
	}
	return sess.Branch
}
