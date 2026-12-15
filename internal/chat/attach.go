package chat

import (
	"strings"
)

// maxInlineImage is the largest image sent to the model in the message itself; Claude takes
// about 5 MB. A bigger one is still saved and named by its path.
const maxInlineImage = 5 << 20

// Attachment is a file the user put on a message.
type Attachment struct {
	Name string
	Mime string
	// Path is where the daemon keeps it.
	Path string
	// Data is the contents, for an image that goes to the model inline.
	Data []byte
}

// IsImage reports whether the model can look at it.
func (a Attachment) IsImage() bool {
	switch a.Mime {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return true
	}
	return false
}

// withPaths adds the location of each attachment to the words, which is how an agent gets at a
// file it cannot be handed.
func withPaths(text string, atts []Attachment) string {
	if len(atts) == 0 {
		return text
	}
	var sb strings.Builder
	sb.WriteString(text)
	if text != "" {
		sb.WriteString("\n\n")
	}
	sb.WriteString("Attached files:")
	for _, a := range atts {
		sb.WriteString("\n- ")
		sb.WriteString(a.Path)
	}
	return sb.String()
}
