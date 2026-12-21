package daemon

import (
	"github.com/nickreck/guild/internal/cloudsync"
	"github.com/nickreck/guild/internal/store"
)

// chatSnapshots are the chat records of a session that syncs: one per message of its thread as it
// is now, a message still being written included. Snapshots leaves private sessions out before
// this is called, so a private thread is never read for the cloud.
func (l cloudLocal) chatSnapshots(sess store.Session) []cloudsync.Snapshot {
	thread := l.thread
	if thread == nil {
		thread = l.s.sess.Thread
	}
	return cloudsync.ChatSnapshots(sess.ID, thread(sess.ID))
}
