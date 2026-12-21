package daemon

import (
	"github.com/nickreck/guild/internal/chat"
	"github.com/nickreck/guild/internal/cloud/wire"
	"github.com/nickreck/guild/internal/cloudsync"
	"github.com/nickreck/guild/internal/store"
)

// sessionSnapshots are the records of a session that syncs: the session, with the permissions it
// waits on, and one chat record per message of its thread as it is now, a message still being
// written included. Snapshots leaves private sessions out before this is called, so a private
// thread is never read for the cloud.
func (l cloudLocal) sessionSnapshots(sess store.Session) []cloudsync.Snapshot {
	read := l.conversation
	if read == nil {
		read = l.liveConversation
	}
	msgs, waiting := read(sess.ID)
	return append([]cloudsync.Snapshot{{Kind: wire.KindSession, ID: sess.ID, Body: cloudsync.NewSessionBody(sess, waiting)}},
		cloudsync.ChatSnapshots(sess.ID, msgs)...)
}

// liveConversation is a session's thread and waiting permissions from one snapshot of its running
// chat, so the two agree; a session not running has its saved thread and waits on nothing.
func (l cloudLocal) liveConversation(session string) ([]chat.Message, []chat.Permission) {
	if ch, err := l.s.sess.Chat(session); err == nil {
		snap := ch.Snapshot()
		return snap.Messages, snap.Permissions
	}
	return l.s.sess.Thread(session), nil
}
