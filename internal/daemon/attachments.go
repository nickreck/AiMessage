package daemon

import (
	"encoding/base64"
	"fmt"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nickreck/aimessage/internal/chat"
	"github.com/nickreck/aimessage/internal/paths"
)

// maxAttachmentBytes bounds one attached file.
const maxAttachmentBytes = 25 << 20

// maxChatSendBytes bounds a chat send body: four max-size attachments as base64 (4/3 of the
// raw bytes) plus 1 MB for the JSON around them. The 2 MB default in readJSON is far too small
// for a pasted screenshot.
const maxChatSendBytes = 4*maxAttachmentBytes*4/3 + 1<<20

// saveAttachments writes what the user attached to the session's folder under the state
// directory, so the agent can open it by path, and returns it for the message.
func saveAttachments(session string, in []ChatAttachment) ([]chat.Attachment, error) {
	if len(in) == 0 {
		return nil, nil
	}
	dir := filepath.Join(paths.StateDir(), "attachments", session)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	var out []chat.Attachment
	for i, a := range in {
		data, err := base64.StdEncoding.DecodeString(a.Data)
		if err != nil {
			return nil, fmt.Errorf("attachment %d is not valid base64", i+1)
		}
		if len(data) == 0 || len(data) > maxAttachmentBytes {
			return nil, fmt.Errorf("attachment %d is empty or over %d MB", i+1, maxAttachmentBytes>>20)
		}
		name := safeName(a.Name)
		mt := a.MediaType
		if mt == "" {
			mt = mime.TypeByExtension(strings.ToLower(filepath.Ext(name)))
		}
		path := filepath.Join(dir, fmt.Sprintf("%d-%d-%s", time.Now().UnixNano(), i, name))
		if err := os.WriteFile(path, data, 0o600); err != nil {
			return nil, err
		}
		out = append(out, chat.Attachment{Name: name, Mime: mt, Path: path, Data: data})
	}
	return out, nil
}

// removeAttachments deletes what saveAttachments wrote for a session that was never created.
func removeAttachments(session string) {
	if session != "" {
		_ = os.RemoveAll(filepath.Join(paths.StateDir(), "attachments", session))
	}
}

// safeName keeps only the last element of a name and drops what could climb out of the folder.
func safeName(n string) string {
	n = filepath.Base(strings.ReplaceAll(n, "\\", "/"))
	n = strings.Map(func(r rune) rune {
		if r < 32 || r == '/' {
			return '_'
		}
		return r
	}, n)
	if n == "" || n == "." || n == ".." {
		return "attachment"
	}
	return n
}
