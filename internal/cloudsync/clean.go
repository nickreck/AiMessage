package cloudsync

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"

	"github.com/nickreck/guild/internal/memory"
)

// root is a local folder and what a body says in its place.
type root struct {
	path, as string
}

// scrubber replaces local folders in text, so no body names a path on this Mac.
type scrubber struct {
	roots []root // longest first, so a folder inside another is replaced as itself
}

// newScrubber replaces each of the roots that is set. Relative and root ("/") folders are skipped:
// they name nothing of this Mac.
func newScrubber(roots ...root) scrubber {
	var s scrubber
	for _, r := range roots {
		p := filepath.Clean(r.path)
		if r.path == "" || !filepath.IsAbs(p) || p == "/" {
			continue
		}
		s.roots = append(s.roots, root{p, r.as})
	}
	sort.SliceStable(s.roots, func(i, j int) bool { return len(s.roots[i].path) > len(s.roots[j].path) })
	return s
}

// scrub replaces every whole occurrence of a root: one followed by the end of the text, a slash or
// a character that cannot go on a folder name, so /Users/ab is not taken for /Users/a.
func (s scrubber) scrub(text string) string {
	for _, r := range s.roots {
		if !strings.Contains(text, r.path) {
			continue
		}
		var b strings.Builder
		for {
			i := strings.Index(text, r.path)
			if i < 0 {
				break
			}
			end := i + len(r.path)
			b.WriteString(text[:i])
			if end == len(text) || !continuesName(text[end]) {
				b.WriteString(r.as)
			} else {
				b.WriteString(r.path)
			}
			text = text[end:]
		}
		b.WriteString(text)
		text = b.String()
	}
	return text
}

// continuesName reports whether c, right after a folder, makes it a longer name.
func continuesName(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' || c >= 0x80
}

// clean turns a body into the JSON sent: every string in it has its local folders replaced and
// its secrets and contact details redacted. It returns the JSON and its hash.
func (s scrubber) clean(body any) (json.RawMessage, string, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, "", err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber() // numbers go back out exactly as they came
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, "", err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false) // the placeholders' angle brackets stay as they are
	if err := enc.Encode(s.cleanValue(v)); err != nil {
		return nil, "", err
	}
	out := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	sum := sha256.Sum256(out)
	return out, hex.EncodeToString(sum[:]), nil
}

func (s scrubber) cleanValue(v any) any {
	switch t := v.(type) {
	case string:
		return memory.Redact(s.scrub(t))
	case []any:
		for i := range t {
			t[i] = s.cleanValue(t[i])
		}
	case map[string]any:
		for k := range t {
			t[k] = s.cleanValue(t[k])
		}
	}
	return v
}
