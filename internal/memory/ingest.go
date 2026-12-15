package memory

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nickreck/aimessage/internal/paths"
)

type redactRule struct {
	name string
	re   *regexp.Regexp
	repl string
}

var secretRules = []redactRule{
	{"private_key", regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?-----END [A-Z ]*PRIVATE KEY-----`), "[REDACTED:private_key]"},
	{"aws_key", regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`), "[REDACTED:aws_key]"},
	{"github_token", regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{40,})`), "[REDACTED:github_token]"},
	{"slack_token", regexp.MustCompile(`\bxox[abprs]-[A-Za-z0-9-]{10,}`), "[REDACTED:slack_token]"},
	{"api_key", regexp.MustCompile(`\bsk-[A-Za-z0-9_\-]{20,}`), "[REDACTED:api_key]"},
	{"google_key", regexp.MustCompile(`\bAIza[0-9A-Za-z_\-]{35}\b`), "[REDACTED:google_key]"},
	{"jwt", regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{5,}`), "[REDACTED:jwt]"},
	{"bearer", regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/\-]{16,}=*`), "Bearer [REDACTED]"},
	{"url_password", regexp.MustCompile(`(://[^/\s:@]+:)[^@\s/]+@`), "${1}[REDACTED]@"},
	{"assignment", regexp.MustCompile(`(?i)\b(password|passwd|pwd|secret|api[_-]?key|access[_-]?token|auth[_-]?token|client[_-]?secret|token)\b(\s*[:=]\s*)(["']?)[^\s,;"']{4,}`), "${1}${2}${3}[REDACTED]"},
}

var piiRules = []redactRule{
	{"email", regexp.MustCompile(`\b[\w.+-]+@[\w-]+(?:\.[\w-]+)+\b`), "[REDACTED:email]"},
	{"phone", regexp.MustCompile(`(?:^|[^\d:])((?:\+?1[\s.-]?)?\(?\d{3}\)?[\s.-]\d{3}[\s.-]\d{4})(?:$|[^\d:])`), ""},
}

// Redact replaces secrets and contact details before anything is stored or embedded.
func Redact(s string) string {
	out, _ := redact(s, true)
	return out
}

func redact(s string, pii bool) (string, map[string]int) {
	counts := map[string]int{}
	apply := func(r redactRule) {
		if n := len(r.re.FindAllStringIndex(s, -1)); n > 0 {
			counts[r.name] += n
			s = r.re.ReplaceAllString(s, r.repl)
		}
	}
	for _, r := range secretRules {
		apply(r)
	}
	if pii {
		apply(piiRules[0])
		phone := piiRules[1].re
		if m := phone.FindAllStringSubmatchIndex(s, -1); len(m) > 0 {
			var b strings.Builder
			last := 0
			for _, x := range m {
				b.WriteString(s[last:x[2]])
				b.WriteString("[REDACTED:phone]")
				last = x[3]
			}
			b.WriteString(s[last:])
			s = b.String()
			counts["phone"] += len(m)
		}
	}
	return s, counts
}

type segment struct {
	text, speaker, start, end string
}

var (
	cueTiming = regexp.MustCompile(`((?:\d{1,2}:)?\d{1,2}:\d{2}[.,]\d{1,3})\s*-->\s*((?:\d{1,2}:)?\d{1,2}:\d{2}[.,]\d{1,3})`)
	voiceTag  = regexp.MustCompile(`(?s)<v(?:\.[\w.-]+)?\s+([^>]+)>(.*?)(?:</v>|$)`)
	anyTag    = regexp.MustCompile(`<[^>]+>`)
	speakerRe = regexp.MustCompile(`(?s)^([A-Z][\w .'\-]{0,40}?):\s+(\S.*)$`)
	blankLine = regexp.MustCompile(`\n\s*\n`)
)

func cleanText(s string) string {
	return strings.Join(strings.Fields(html.UnescapeString(anyTag.ReplaceAllString(s, ""))), " ")
}

func clock(raw string) string {
	raw = strings.Replace(raw, ",", ".", 1)
	raw, _, _ = strings.Cut(raw, ".")
	p := strings.Split(raw, ":")
	for len(p) < 3 {
		p = append([]string{"0"}, p...)
	}
	for i := range p {
		if len(p[i]) < 2 {
			p[i] = "0" + p[i]
		}
	}
	return strings.Join(p, ":")
}

func parseCues(raw string) []segment {
	raw = strings.TrimPrefix(strings.ReplaceAll(raw, "\r\n", "\n"), "\xef\xbb\xbf")
	var segs []segment
	for _, block := range blankLine.Split(raw, -1) {
		lines := strings.Split(strings.TrimSpace(block), "\n")
		if len(lines) == 0 || strings.HasPrefix(lines[0], "WEBVTT") || strings.HasPrefix(lines[0], "NOTE") || strings.HasPrefix(lines[0], "STYLE") || strings.HasPrefix(lines[0], "REGION") {
			continue
		}
		for i, l := range lines {
			m := cueTiming.FindStringSubmatch(l)
			if m == nil {
				continue
			}
			body := strings.Join(lines[i+1:], "\n")
			start, end := clock(m[1]), clock(m[2])
			if vs := voiceTag.FindAllStringSubmatch(body, -1); len(vs) > 0 {
				for _, v := range vs {
					if t := cleanText(v[2]); t != "" {
						segs = append(segs, segment{t, strings.TrimSpace(v[1]), start, end})
					}
				}
			} else if t := cleanText(body); t != "" {
				if sm := speakerRe.FindStringSubmatch(t); sm != nil {
					segs = append(segs, segment{strings.TrimSpace(sm[2]), strings.TrimSpace(sm[1]), start, end})
				} else {
					segs = append(segs, segment{text: t, start: start, end: end})
				}
			}
			break
		}
	}
	return mergeTurns(segs)
}

func parsePlain(raw string) []segment {
	raw = strings.TrimPrefix(strings.ReplaceAll(raw, "\r\n", "\n"), "\xef\xbb\xbf")
	var segs []segment
	for _, p := range blankLine.Split(raw, -1) {
		t := strings.Join(strings.Fields(p), " ")
		if t == "" {
			continue
		}
		// Markdown keeps its line structure inside a paragraph.
		if strings.HasPrefix(strings.TrimSpace(p), "#") || strings.Contains(p, "```") || strings.HasPrefix(strings.TrimSpace(p), "- ") {
			t = strings.TrimSpace(p)
		}
		if sm := speakerRe.FindStringSubmatch(t); sm != nil && !strings.ContainsAny(sm[1], "#`") {
			segs = append(segs, segment{text: sm[2], speaker: strings.TrimSpace(sm[1])})
		} else {
			segs = append(segs, segment{text: t})
		}
	}
	return mergeTurns(segs)
}

func mergeTurns(in []segment) []segment {
	var out []segment
	for _, s := range in {
		if n := len(out); n > 0 && s.speaker != "" && out[n-1].speaker == s.speaker {
			out[n-1].text += " " + s.text
			if s.end != "" {
				out[n-1].end = s.end
			}
			continue
		}
		out = append(out, s)
	}
	return out
}

type chunkOut struct {
	text       string
	speakers   []string
	start, end string
}

var sentenceEnd = regexp.MustCompile(`[.!?]\s+`)

// splitLong breaks an oversized segment on sentence ends, then hard.
func splitLong(seg segment, max int) []segment {
	if len(seg.text) <= max {
		return []segment{seg}
	}
	var parts []string
	buf := ""
	flush := func() {
		if buf != "" {
			parts = append(parts, buf)
			buf = ""
		}
	}
	add := func(sent string) {
		for len(sent) > max {
			cut := max
			for cut > 0 && !utf8.RuneStart(sent[cut]) {
				cut--
			}
			flush()
			parts = append(parts, sent[:cut])
			sent = sent[cut:]
		}
		if buf != "" && len(buf)+len(sent)+1 > max {
			flush()
		}
		if buf == "" {
			buf = sent
		} else {
			buf += " " + sent
		}
	}
	last := 0
	for _, loc := range sentenceEnd.FindAllStringIndex(seg.text, -1) {
		add(strings.TrimSpace(seg.text[last:loc[1]]))
		last = loc[1]
	}
	if last < len(seg.text) {
		add(strings.TrimSpace(seg.text[last:]))
	}
	flush()
	out := make([]segment, len(parts))
	for i, p := range parts {
		out[i] = segment{p, seg.speaker, seg.start, seg.end}
	}
	return out
}

// chunk groups segments into chunks of about max characters on turn boundaries.
func chunkSegments(segs []segment, max int) []chunkOut {
	var out []chunkOut
	var lines []string
	var group []segment
	size := 0
	flush := func() {
		if len(group) == 0 {
			return
		}
		var sp []string
		seen := map[string]bool{}
		for _, g := range group {
			if g.speaker != "" && !seen[g.speaker] {
				seen[g.speaker] = true
				sp = append(sp, g.speaker)
			}
		}
		out = append(out, chunkOut{strings.Join(lines, "\n"), sp, group[0].start, group[len(group)-1].end})
		lines, group, size = nil, nil, 0
	}
	for _, s := range segs {
		for _, p := range splitLong(s, max) {
			line := p.text
			if p.speaker != "" {
				line = p.speaker + ": " + p.text
			}
			if len(group) > 0 && size+len(line)+1 > max {
				flush()
			}
			lines = append(lines, line)
			group = append(group, p)
			size += len(line) + 1
		}
	}
	flush()
	return out
}

// chunk splits plain text into pieces of about n bytes, preferring line breaks.
func chunk(s string, n int) []string {
	var out []string
	for _, c := range chunkSegments(parsePlain(s), n) {
		out = append(out, c.text)
	}
	return out
}

const (
	maxIngestFiles = 200
	maxIngestBytes = 20 << 20
	chunkChars     = 1500
	maxChunks      = 5000
)

var ingestSuffixes = map[string]string{".vtt": "transcript", ".srt": "transcript", ".txt": "document", ".md": "document", ".markdown": "document"}

var sensitiveHomeDirs = []string{".ssh", ".aws", ".gnupg", ".kube", ".docker", ".config/gcloud", ".azure", "Library/Keychains", "Library/Cookies"}

func refuseReason(path, root string) string {
	if _, ok := ingestSuffixes[strings.ToLower(filepath.Ext(path))]; !ok {
		return "unsupported file type " + filepath.Ext(path) + "; allowed: .vtt .srt .txt .md"
	}
	if home, err := os.UserHomeDir(); err == nil {
		for _, d := range sensitiveHomeDirs {
			if underPath(path, filepath.Join(home, d)) {
				return "path is in a protected credentials folder"
			}
		}
	}
	if underPath(path, paths.MemoryDir()) {
		return "path is inside memory's own data folder"
	}
	if rel, err := filepath.Rel(root, path); err == nil {
		for _, part := range strings.Split(rel, string(filepath.Separator)) {
			if strings.HasPrefix(part, ".") && part != "." && part != ".." {
				return "hidden files and folders are not ingested"
			}
		}
	}
	if PathIgnored(path) {
		return "excluded by .memoryignore or projects.toml"
	}
	return ""
}

type ingestFile struct {
	path string
	data []byte
	sum  string
}

func discover(target string, recursive bool) (files []string, skipped []map[string]any, err error) {
	target = expandHome(target)
	abs, err := filepath.Abs(target)
	if err != nil {
		return nil, nil, err
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, nil, fmt.Errorf("path does not exist")
	}
	st, err := os.Stat(real)
	if err != nil {
		return nil, nil, err
	}
	if !st.IsDir() {
		if why := refuseReason(real, filepath.Dir(real)); why != "" {
			return nil, nil, fmt.Errorf("%s", why)
		}
		return []string{real}, nil, nil
	}
	if strings.HasPrefix(filepath.Base(real), ".") {
		return nil, nil, fmt.Errorf("hidden files and folders are not ingested")
	}
	walk := func(dir string) error {
		return filepath.WalkDir(dir, func(p string, d os.DirEntry, werr error) error {
			if werr != nil {
				return nil
			}
			if d.IsDir() {
				if p != real && (strings.HasPrefix(d.Name(), ".") || !recursive) {
					return filepath.SkipDir
				}
				return nil
			}
			if _, ok := ingestSuffixes[strings.ToLower(filepath.Ext(p))]; !ok {
				return nil
			}
			if why := refuseReason(p, real); why != "" {
				skipped = append(skipped, map[string]any{"file": d.Name(), "status": "skipped", "detail": why})
				return nil
			}
			if len(files) >= maxIngestFiles {
				skipped = append(skipped, map[string]any{"file": "…", "status": "skipped", "detail": fmt.Sprintf("stopped at %d files per call", maxIngestFiles)})
				return filepath.SkipAll
			}
			files = append(files, p)
			return nil
		})
	}
	return files, skipped, walk(real)
}

func loadIngestFile(path string) (ingestFile, error) {
	st, err := os.Stat(path)
	if err != nil {
		return ingestFile{}, err
	}
	if st.Size() > maxIngestBytes {
		return ingestFile{}, fmt.Errorf("file is larger than %d MB", maxIngestBytes>>20)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return ingestFile{}, err
	}
	if bytes.IndexByte(b[:min(len(b), 8192)], 0) >= 0 {
		return ingestFile{}, fmt.Errorf("file looks binary")
	}
	sum := sha256.Sum256(b)
	return ingestFile{path: path, data: b, sum: hex.EncodeToString(sum[:])}, nil
}

func titleOf(path string) string {
	stem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	t := strings.Join(strings.Fields(strings.ReplaceAll(stem, "_", " ")), " ")
	if t == "" {
		t = filepath.Base(path)
	}
	if len(t) > 200 {
		t = oneLine(t, 200)
	}
	return t
}

// Ingest reads a file or directory of notes and transcripts.
func (s *Service) Ingest(path string) (any, error) {
	return s.ingestArgs(map[string]any{"path": path})
}

func (s *Service) ingestArgs(args map[string]any) (any, error) {
	path := first(args, "path")
	if path == "" {
		return nil, fmt.Errorf("path is required")
	}
	if r := s.Degraded(); r != "" {
		return s.degradedWrite("memory_ingest", args, r), nil
	}
	c := s.recContext(args, "global")
	if boolArg(args, "project_only") {
		c = s.recContext(map[string]any{"project_key": first(args, "project_key", "repo_path", "cwd", "project"), "scope": "project"}, "project")
	}
	if c.ignored {
		return skipped(), nil
	}
	recursive := true
	if v, ok := args["recursive"].(bool); ok {
		recursive = v
	}
	files, results, err := discover(path, recursive)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range files {
		r, err := s.ingestOne(f, str(args, "title"), len(files) == 1, c)
		if err != nil {
			results = append(results, map[string]any{"file": filepath.Base(f), "path": f, "status": "error", "error": err.Error()})
			continue
		}
		results = append(results, r)
	}
	if results == nil {
		results = []map[string]any{}
	}
	return map[string]any{"results": results, "files": results,
		"next_step": "Excerpts are searchable now. To make this part of memory: read the whole source with memory_read_source (follow next_start_seq to the end), then save relations, facts, decisions, questions and lessons with record_batch, passing source_ids=[source_id]. Never record secrets or contact details."}, nil
}

func (s *Service) ingestOne(path, title string, single bool, c recCtx) (map[string]any, error) {
	f, err := loadIngestFile(path)
	if err != nil {
		return nil, err
	}
	var same, older int64
	_ = s.db.QueryRow(`SELECT id FROM nodes WHERE label='Source' AND key=? AND status='active'`, f.sum).Scan(&same)
	if same != 0 {
		return map[string]any{"file": filepath.Base(path), "path": path, "status": "already_ingested", "source_id": same, "id": same}, nil
	}
	_ = s.db.QueryRow(`SELECT id FROM nodes WHERE label='Source' AND status='active' AND json_extract(props,'$.path')=? AND key!=?`, path, f.sum).Scan(&older)

	ext := strings.ToLower(filepath.Ext(path))
	text, counts := redact(string(f.data), true)
	var segs []segment
	if ext == ".vtt" || ext == ".srt" {
		segs = parseCues(text)
	} else {
		segs = parsePlain(text)
	}
	chunks := chunkSegments(segs, chunkChars)
	if len(chunks) == 0 {
		return map[string]any{"file": filepath.Base(path), "path": path, "status": "empty", "detail": "no text found in file"}, nil
	}
	if len(chunks) > maxChunks {
		chunks = chunks[:maxChunks]
	}
	if title == "" || !single {
		title = titleOf(path)
	}
	kind := ingestSuffixes[ext]
	var sid int64
	var chars int
	// Embedding is the slow part; do it before the write transaction opens.
	vecs := make([][]byte, len(chunks))
	models := make([]string, len(chunks))
	for i, ch := range chunks {
		v, m := s.embedDoc(ch.text)
		vecs[i], models[i] = encodeVec(v), m
	}
	err = s.tx(func(q dbq) error {
		n := node{Label: "Source", Key: f.sum, Name: title, Summary: fmt.Sprintf("%s %s, %d excerpts", kind, ext, len(chunks)),
			Scope: c.scope, Project: c.project, Confidence: 1,
			Props: map[string]any{"path": path, "sha256": f.sum, "kind": kind, "bytes": len(f.data), "excerpts": len(chunks), "redactions": counts}}
		id, err := s.upsert(q, n)
		if err != nil {
			return err
		}
		sid = id
		if _, err := q.Exec(`DELETE FROM excerpts_fts WHERE rowid IN (SELECT id FROM excerpts WHERE source_id=?)`, sid); err != nil {
			return err
		}
		if _, err := q.Exec(`DELETE FROM excerpts WHERE source_id=?`, sid); err != nil {
			return err
		}
		for i, ch := range chunks {
			chars += len(ch.text)
			var eid int64
			err := q.QueryRow(`INSERT INTO excerpts(source_id, seq, text, embedding, emb_model, scope, project_key, speakers, start_ts, end_ts) VALUES(?,?,?,?,?,?,?,?,?,?) RETURNING id`,
				sid, i, ch.text, vecs[i], models[i], c.scope, c.project, strings.Join(ch.speakers, ", "), ch.start, ch.end).Scan(&eid)
			if err != nil {
				return err
			}
			if _, err := q.Exec(`INSERT INTO excerpts_fts(rowid, text) VALUES(?,?)`, eid, ch.text); err != nil {
				return err
			}
		}
		if older != 0 {
			// The file changed: the old version stops answering searches.
			if _, err := q.Exec(`UPDATE nodes SET status='superseded' WHERE id=?`, older); err != nil {
				return err
			}
			if _, err := q.Exec(`DELETE FROM excerpts_fts WHERE rowid IN (SELECT id FROM excerpts WHERE source_id=?)`, older); err != nil {
				return err
			}
			if _, err := q.Exec(`DELETE FROM excerpts WHERE source_id=?`, older); err != nil {
				return err
			}
			return s.link(q, sid, older, "SUPERSEDES", map[string]any{"reason": "file changed and was re-ingested"}, true)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	out := map[string]any{"file": filepath.Base(path), "path": path, "status": "ingested", "source_id": sid, "id": sid, "title": title,
		"kind": kind, "chunks": len(chunks), "chars": chars, "redactions": counts, "at": time.Now().Unix()}
	if older != 0 {
		out["replaces"] = older
	}
	return out, nil
}

// Sources lists recent source nodes.
func (s *Service) Sources(limit int) (any, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.db.Query(`SELECT id, name, summary, props, created_at FROM nodes WHERE label='Source' AND status='active' ORDER BY created_at DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, at int64
		var name, summary, props string
		_ = rows.Scan(&id, &name, &summary, &props, &at)
		p := jsonMap(props)
		path, _ := p["path"].(string)
		out = append(out, map[string]any{"source_id": id, "id": id, "title": name, "name": name, "summary": summary, "path": path,
			"file": filepath.Base(path), "excerpts": p["excerpts"], "ingested": time.Unix(at, 0).UTC().Format(time.RFC3339)})
	}
	return out, nil
}

// ReadSourcePage returns one page (about maxChars) of a source's redacted text,
// starting at excerpt startSeq (1-based).
func (s *Service) ReadSourcePage(id int64, startSeq, maxChars int) (map[string]any, error) {
	if startSeq < 1 {
		startSeq = 1
	}
	if maxChars < 1000 || maxChars > 30000 {
		maxChars = 8000
	}
	var title, props string
	if err := s.db.QueryRow(`SELECT name, props FROM nodes WHERE id=? AND label='Source'`, id).Scan(&title, &props); err != nil {
		return nil, fmt.Errorf("no ingested source with id %d", id)
	}
	rows, err := s.db.Query(`SELECT seq, text, speakers, start_ts, end_ts FROM excerpts WHERE source_id=? AND seq>=? ORDER BY seq`, id, startSeq-1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var b strings.Builder
	last, next := startSeq-1, 0
	for rows.Next() {
		var seq int
		var text, sp, st, en string
		if rows.Scan(&seq, &text, &sp, &st, &en) != nil {
			continue
		}
		if b.Len() > 0 && b.Len()+len(text) > maxChars {
			next = seq + 1
			break
		}
		hdr := fmt.Sprintf("[part %d", seq+1)
		if st != "" {
			hdr += " · " + st + "–" + en
		}
		b.WriteString(hdr + "]\n" + text + "\n\n")
		last = seq + 1
	}
	total, _ := jsonMap(props)["excerpts"].(float64)
	res := map[string]any{"source_id": id, "title": title, "text": strings.TrimSpace(b.String()), "start_seq": startSeq, "end_seq": last, "total_parts": int(total), "next_start_seq": nil}
	if next > 0 {
		res["next_start_seq"] = next
	}
	return res, nil
}

// ReadSource returns a page of redacted excerpt text by byte offset.
func (s *Service) ReadSource(id int64, offset, limit int) (string, error) {
	if limit <= 0 || limit > 8000 {
		limit = 8000
	}
	rows, err := s.db.Query(`SELECT text FROM excerpts WHERE source_id=? ORDER BY seq`, id)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var b strings.Builder
	for rows.Next() {
		var t string
		_ = rows.Scan(&t)
		b.WriteString(t)
		b.WriteByte('\n')
	}
	text := b.String()
	if offset >= len(text) {
		return "", nil
	}
	for offset > 0 && !utf8.RuneStart(text[offset]) {
		offset++
	}
	end := min(offset+limit, len(text))
	for end < len(text) && !utf8.RuneStart(text[end]) {
		end--
	}
	return text[offset:end], nil
}
