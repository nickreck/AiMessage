package cloudsync

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/nickreck/guild/internal/redact"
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

// absPath matches an absolute path that starts a word: /a/b, ~/a/b, C:\a\b or C:/a/b. A URL's
// "//host/..." follows its scheme's colon, which does not start a word, so it is left alone.
var absPath = regexp.MustCompile(`(^|[\s"'=(\[,])((?:~?/|[A-Za-z]:[\\/])[^\s"'<>|;,()\[\]]+)`)

// scrubPaths is scrub for text a program wrote (a tool call's summary): a path in a known folder
// becomes its placeholder form, and any other absolute path its base name. Text a person wrote
// is only scrubbed, since cutting every path there would mangle prose and code.
func (s scrubber) scrubPaths(text string) string {
	return absPath.ReplaceAllStringFunc(text, func(m string) string {
		at := absPath.FindStringSubmatchIndex(m)
		lead, path := m[:at[4]], m[at[4]:]
		if scrubbed := s.scrub(path); scrubbed != path {
			return lead + scrubbed
		}
		if base := pathBase(path); base != "" {
			return lead + base
		}
		return m
	})
}

// pathBase is the last name of a Unix or Windows path, "" for a path of folders alone ("/", "~/").
func pathBase(path string) string {
	parts := strings.FieldsFunc(path, func(r rune) bool { return r == '/' || r == '\\' })
	if len(parts) == 0 || len(parts) == 1 && (parts[0] == "~" || strings.HasSuffix(parts[0], ":")) {
		return ""
	}
	return parts[len(parts)-1]
}

// pathScrubbed is a body with text a program wrote in it, which clean scrubs with scrubPaths
// before it cleans the whole body.
type pathScrubbed interface {
	withPathsScrubbed(s scrubber) any
}

// continuesName reports whether c, right after a folder, makes it a longer name.
func continuesName(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' || c >= 0x80
}

// clean turns a body into the JSON sent: every string in it has its local folders replaced and
// its secrets and contact details redacted. It returns the JSON and its hash. A body cleaned
// before by a scrubber of the same folders is not cleaned again: a pass rebuilds every chat
// message of a synced session, and redacting them all each time would cost far more than the
// few that changed.
func (s scrubber) clean(body any) (json.RawMessage, string, error) {
	if p, ok := body.(pathScrubbed); ok {
		body = p.withPathsScrubbed(s)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, "", err
	}
	key := s.memoKey(raw)
	if c, ok := cleanedBodies.get(key); ok {
		return c.body, c.hash, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber() // numbers go back out exactly as they came
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, "", err
	}
	out, err := json.Marshal(s.cleanValue(v))
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(out)
	c := cleanedBody{body: out, hash: hex.EncodeToString(sum[:])}
	cleanedBodies.put(key, c)
	return c.body, c.hash, nil
}

// memoKey names a body as this scrubber cleans it: the same JSON cleaned with other folders comes
// out different.
func (s scrubber) memoKey(raw []byte) [sha256.Size]byte {
	h := sha256.New()
	for _, r := range s.roots {
		h.Write([]byte(r.path + "\x00" + r.as + "\x00"))
	}
	h.Write([]byte{1})
	h.Write(raw)
	var key [sha256.Size]byte
	h.Sum(key[:0])
	return key
}

// cleanedBody is what clean made of a body: the JSON sent and its hash.
type cleanedBody struct {
	body json.RawMessage
	hash string
}

// maxCleanMemo is how many bytes of cleaned bodies are remembered; past it the memo starts over.
const maxCleanMemo = 32 << 20

// cleanMemo remembers cleaned bodies by memoKey. What it holds is a pure function of the key, so
// every agent in a process can share it; it only saves work.
type cleanMemo struct {
	mu    sync.Mutex
	m     map[[sha256.Size]byte]cleanedBody
	bytes int
}

// cleanedBodies is the process's memo of clean; resetCleanMemo empties it.
var cleanedBodies = &cleanMemo{}

func (c *cleanMemo) get(key [sha256.Size]byte) (cleanedBody, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	b, ok := c.m[key]
	return b, ok
}

func (c *cleanMemo) put(key [sha256.Size]byte, b cleanedBody) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil || c.bytes+len(b.body) > maxCleanMemo {
		c.m, c.bytes = map[[sha256.Size]byte]cleanedBody{}, 0
	}
	c.m[key] = b
	c.bytes += len(b.body)
}

// resetCleanMemo forgets every cleaned body, for a test that counts the cleaning.
func resetCleanMemo() {
	cleanedBodies.mu.Lock()
	defer cleanedBodies.mu.Unlock()
	cleanedBodies.m, cleanedBodies.bytes = nil, 0
}

func (s scrubber) cleanValue(v any) any {
	switch t := v.(type) {
	case string:
		return redact.Text(s.scrub(t))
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
