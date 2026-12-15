// Package memory is the local knowledge graph, search index, and MCP tools.
package memory

import (
	"bufio"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	_ "modernc.org/sqlite"
)

const (
	dim           = 512
	schemaVersion = 3
)

// dbq is the part of *sql.DB and *sql.Tx that the graph code uses, so every
// write helper works inside or outside a transaction.
type dbq interface {
	Exec(query string, args ...any) (sql.Result, error)
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
}

var errSchemaNewer = errors.New("memory database was written by a newer aimessage")

// Service owns the memory database.
type Service struct {
	db   handle
	path string
	mu   sync.Mutex // serializes writers
	stop chan struct{}
	es   embedState

	gen atomic.Uint64 // bumped by every write; invalidates the vector index and context cache

	degMu    sync.Mutex
	degraded string // why writes are disabled; empty when read-write

	nameMu   sync.Mutex
	nameKeys map[string]nameEntry // bare project name -> stored project key

	idxMu sync.Mutex
	idx   *vecIndex

	cacheMu  sync.Mutex
	ctxCache map[string]ctxEntry

	latMu sync.Mutex
	lat   []float64 // recent search latencies in ms

	remindMu sync.Mutex
	reminded map[string]time.Time

	evMu   sync.RWMutex
	evSink func(Event) // where memory events are reported; nil when nobody listens

	captureReset sync.Once // requeues jobs a crashed daemon left running

	writerOnce sync.Once
	adopted    sync.Map    // remote keys already checked for old folder-name records
	recovering atomic.Bool // a recovery loop is running
}

// handle is the database connection pool. It can be swapped for a new pool
// when a read-only service becomes writable, without racing readers.
type handle struct{ p atomic.Pointer[sql.DB] }

func (h *handle) get() *sql.DB                                { return h.p.Load() }
func (h *handle) set(db *sql.DB)                              { h.p.Store(db) }
func (h *handle) Exec(q string, a ...any) (sql.Result, error) { return h.p.Load().Exec(q, a...) }
func (h *handle) Query(q string, a ...any) (*sql.Rows, error) { return h.p.Load().Query(q, a...) }
func (h *handle) QueryRow(q string, a ...any) *sql.Row        { return h.p.Load().QueryRow(q, a...) }
func (h *handle) Begin() (*sql.Tx, error)                     { return h.p.Load().Begin() }
func (h *handle) Close() error {
	if db := h.p.Load(); db != nil {
		return db.Close()
	}
	return nil
}

// recoverEvery is how often a read-only service checks whether it can write again.
var recoverEvery = 5 * time.Second

// Open creates the database, starts the job writer, and picks an embedder.
//
// If the database cannot be opened for writing (locked, read-only filesystem,
// full disk, or a schema from a newer build) and a database file exists, Open
// returns a read-only service: searches work, writes are spooled or refused
// with a clear degraded status, and Status reports why.
func Open(path string) (*Service, error) {
	dir := filepath.Dir(path)
	mkErr := os.MkdirAll(dir, 0o700)
	s := &Service{path: path, stop: make(chan struct{}), ctxCache: map[string]ctxEntry{}, es: embedState{wake: make(chan struct{}, 1)}}

	reason := ""
	if mkErr != nil {
		reason = "cannot create memory directory: " + mkErr.Error()
	} else if err := s.openRW(); err != nil {
		reason = describeOpenErr(err)
	}
	if reason == "" {
		s.requeueStale()
		s.replaySpool()
		_, _ = s.migrateProjectKeys()
		s.startWriter()
		return s, nil
	}
	if s.db.get() != nil {
		_ = s.db.Close()
		s.db.set(nil)
	}
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("memory database unavailable: %s", reason)
	}
	var db *sql.DB
	// A read-only mount cannot create the WAL index file, so fall back to an
	// immutable open (no locking, ignores a stale WAL).
	for _, q := range []string{"?mode=ro&_pragma=busy_timeout(5000)", "?mode=ro&immutable=1"} {
		cand, err := sql.Open("sqlite", "file:"+path+q)
		if err != nil {
			continue
		}
		cand.SetMaxOpenConns(2)
		var n int
		if cand.QueryRow(`SELECT COUNT(*) FROM sqlite_master`).Scan(&n) == nil {
			db = cand
			break
		}
		_ = cand.Close()
	}
	if db == nil {
		return nil, fmt.Errorf("memory database unavailable: %s", reason)
	}
	s.db.set(db)
	s.degraded = reason
	s.startRecovery()
	return s, nil
}

func (s *Service) startWriter() { s.writerOnce.Do(func() { go s.writer() }) }

// startRecovery watches a read-only service and makes it writable, replaying
// the spool, as soon as the cause goes away (lock released, disk freed,
// newer-schema binary replaced).
func (s *Service) startRecovery() {
	if !s.recovering.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer s.recovering.Store(false)
		t := time.NewTicker(recoverEvery)
		defer t.Stop()
		for {
			select {
			case <-s.stop:
				return
			case <-t.C:
				if s.Degraded() == "" || s.tryRecover() {
					return
				}
			}
		}
	}()
}

// tryRecover reopens the database read-write. On success the degraded state
// clears, spooled writes replay, and the job writer runs.
func (s *Service) tryRecover() bool {
	prev := s.db.get()
	if err := s.openRW(); err != nil {
		if cand := s.db.get(); cand != prev {
			_ = cand.Close()
		}
		s.db.set(prev)
		return false
	}
	if prev != nil {
		_ = prev.Close()
	}
	s.degMu.Lock()
	s.degraded = ""
	s.degMu.Unlock()
	s.requeueStale()
	s.replaySpool()
	s.idxMu.Lock()
	s.idx = nil
	s.idxMu.Unlock()
	s.gen.Add(1)
	s.startWriter()
	return true
}

func describeOpenErr(err error) string {
	switch {
	case errors.Is(err, errSchemaNewer):
		return err.Error() + "; update aimessage to write"
	case isFullErr(err):
		return "disk is full"
	case isReadonlyErr(err):
		return "database or its folder is read-only"
	case isLockedErr(err):
		return "database is locked by another process"
	}
	return err.Error()
}

func isFullErr(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "database or disk is full")
}

func isReadonlyErr(err error) bool {
	if err == nil {
		return false
	}
	m := strings.ToLower(err.Error())
	return strings.Contains(m, "readonly") || strings.Contains(m, "read-only") || strings.Contains(m, "unable to open") || strings.Contains(m, "permission denied")
}

func isLockedErr(err error) bool {
	if err == nil {
		return false
	}
	m := strings.ToLower(err.Error())
	return strings.Contains(m, "locked") || strings.Contains(m, "busy")
}

func (s *Service) openRW() error {
	dsn := "file:" + s.path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return err
	}
	db.SetMaxOpenConns(1)
	s.db.set(db)
	if err := s.migrate(); err != nil {
		return err
	}
	// A cheap write probe: a read-only mount can still open the file.
	if _, err := db.Exec("BEGIN IMMEDIATE"); err != nil {
		return err
	}
	_, err = db.Exec("ROLLBACK")
	return err
}

// Degraded returns why the service is read-only, or "" when it can write.
func (s *Service) Degraded() string {
	s.degMu.Lock()
	defer s.degMu.Unlock()
	return s.degraded
}

// noteWriteErr flips the service to degraded when a write fails for a reason
// that will not fix itself soon (full disk, read-only). It returns err.
func (s *Service) noteWriteErr(err error) error {
	if err == nil {
		return nil
	}
	if isFullErr(err) || isReadonlyErr(err) {
		s.degMu.Lock()
		if s.degraded == "" {
			s.degraded = describeOpenErr(err)
		}
		s.degMu.Unlock()
		s.startRecovery()
	}
	return err
}

func degradedResult(reason, spooled string) map[string]any {
	out := map[string]any{
		"status":   "degraded",
		"saved":    false,
		"reason":   reason,
		"degraded": true,
	}
	if spooled != "" {
		out["status"] = "spooled"
		out["note"] = "memory is read-only right now; this write was saved to a spool and will apply when memory is writable again"
	} else {
		out["note"] = "memory is read-only right now (" + reason + "); this write was not saved. Reads still work."
	}
	return out
}

// spool appends a write to a file next to the database. It is replayed into
// the jobs table by the next read-write Open.
func (s *Service) spool(kind string, args map[string]any) error {
	f, err := os.OpenFile(s.spoolPath(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	return json.NewEncoder(f).Encode(map[string]any{"kind": kind, "args": args})
}

func (s *Service) spoolPath() string { return filepath.Join(filepath.Dir(s.path), "spool.jsonl") }

func (s *Service) replaySpool() {
	f, err := os.Open(s.spoolPath())
	if err != nil {
		return
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 8<<20)
	ok := true
	for sc.Scan() {
		var e struct {
			Kind string         `json:"kind"`
			Args map[string]any `json:"args"`
		}
		if json.Unmarshal(sc.Bytes(), &e) != nil || e.Kind == "" {
			continue
		}
		if _, err := s.Enqueue(e.Kind, e.Args); err != nil {
			ok = false
			break
		}
	}
	_ = f.Close()
	if ok {
		_ = os.Remove(s.spoolPath())
	}
}

// Close stops the writer and closes the database.
func (s *Service) Close() error {
	select {
	case <-s.stop:
	default:
		close(s.stop)
	}
	s.closeEmbedder()
	return s.db.Close()
}

// Tx runs fn in one transaction. Writers are serialized by s.mu.
func (s *Service) tx(fn func(q dbq) error) error {
	if r := s.Degraded(); r != "" {
		return fmt.Errorf("memory is read-only: %s", r)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return s.noteWriteErr(err)
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return s.noteWriteErr(err)
	}
	if err := tx.Commit(); err != nil {
		return s.noteWriteErr(err)
	}
	s.gen.Add(1)
	return nil
}

const baseSchema = `
CREATE TABLE IF NOT EXISTS nodes (
  id INTEGER PRIMARY KEY,
  label TEXT NOT NULL,
  key TEXT NOT NULL,
  name TEXT NOT NULL,
  summary TEXT NOT NULL DEFAULT '',
  aliases TEXT NOT NULL DEFAULT '',
  props TEXT NOT NULL DEFAULT '{}',
  status TEXT NOT NULL DEFAULT 'active',
  confidence REAL NOT NULL DEFAULT 0.7,
  scope TEXT NOT NULL DEFAULT 'global',
  project_key TEXT NOT NULL DEFAULT '',
  embedding BLOB,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  UNIQUE(label, key, project_key)
);
CREATE INDEX IF NOT EXISTS nodes_label_status ON nodes(label, status);
CREATE INDEX IF NOT EXISTS nodes_project ON nodes(project_key);
CREATE TABLE IF NOT EXISTS edges (
  id INTEGER PRIMARY KEY,
  src INTEGER NOT NULL,
  dst INTEGER NOT NULL,
  type TEXT NOT NULL,
  props TEXT NOT NULL DEFAULT '{}',
  active INTEGER NOT NULL DEFAULT 1,
  evidence_count INTEGER NOT NULL DEFAULT 1,
  created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS edges_src ON edges(src, type);
CREATE INDEX IF NOT EXISTS edges_dst ON edges(dst, type);
CREATE TABLE IF NOT EXISTS aliases (
  alias_norm TEXT NOT NULL,
  node_id INTEGER NOT NULL,
  PRIMARY KEY(alias_norm, node_id)
);
CREATE TABLE IF NOT EXISTS excerpts (
  id INTEGER PRIMARY KEY,
  source_id INTEGER NOT NULL,
  seq INTEGER NOT NULL,
  text TEXT NOT NULL,
  embedding BLOB,
  scope TEXT NOT NULL DEFAULT 'global',
  project_key TEXT NOT NULL DEFAULT '',
  speakers TEXT NOT NULL DEFAULT '',
  start_ts TEXT NOT NULL DEFAULT '',
  end_ts TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS excerpts_source ON excerpts(source_id, seq);
CREATE TABLE IF NOT EXISTS jobs (
  id INTEGER PRIMARY KEY,
  kind TEXT NOT NULL,
  payload TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'pending',
  error TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS review (
  id INTEGER PRIMARY KEY,
  node_id INTEGER NOT NULL,
  reason TEXT NOT NULL,
  created_at INTEGER NOT NULL
);
`

func (s *Service) migrate() error {
	var v int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return err
	}
	if v > schemaVersion {
		return errSchemaNewer
	}
	if _, err := s.db.Exec(baseSchema); err != nil {
		return err
	}
	if v >= schemaVersion {
		return nil
	}
	if v < 2 {
		if err := s.migrateV2(); err != nil {
			return err
		}
	}
	// v2 -> v3: every vector records the model that produced it. Rows that
	// already exist were written by the hash embedder.
	for _, c := range [][3]string{
		{"nodes", "emb_model", "TEXT NOT NULL DEFAULT 'hash'"},
		{"excerpts", "emb_model", "TEXT NOT NULL DEFAULT 'hash'"},
	} {
		if err := s.addColumn(c[0], c[1], c[2]); err != nil {
			return err
		}
	}
	_, err := s.db.Exec(fmt.Sprintf(`PRAGMA user_version=%d`, schemaVersion))
	return err
}

// migrateV2 adds the v2 columns, and full-text tables keyed by row id with stemming.
func (s *Service) migrateV2() error {
	for _, c := range [][3]string{
		{"edges", "evidence_count", "INTEGER NOT NULL DEFAULT 1"},
		{"excerpts", "scope", "TEXT NOT NULL DEFAULT 'global'"},
		{"excerpts", "project_key", "TEXT NOT NULL DEFAULT ''"},
		{"excerpts", "speakers", "TEXT NOT NULL DEFAULT ''"},
		{"excerpts", "start_ts", "TEXT NOT NULL DEFAULT ''"},
		{"excerpts", "end_ts", "TEXT NOT NULL DEFAULT ''"},
		{"jobs", "error", "TEXT NOT NULL DEFAULT ''"},
	} {
		if err := s.addColumn(c[0], c[1], c[2]); err != nil {
			return err
		}
	}
	steps := []string{
		`DROP TABLE IF EXISTS nodes_fts`,
		`DROP TABLE IF EXISTS excerpts_fts`,
		`CREATE VIRTUAL TABLE nodes_fts USING fts5(name, summary, aliases, tokenize='porter unicode61')`,
		`CREATE VIRTUAL TABLE excerpts_fts USING fts5(text, tokenize='porter unicode61')`,
		`INSERT INTO nodes_fts(rowid, name, summary, aliases) SELECT id, name, summary, aliases FROM nodes`,
		`INSERT INTO excerpts_fts(rowid, text) SELECT id, text FROM excerpts`,
		`INSERT OR IGNORE INTO aliases(alias_norm, node_id) SELECT lower(name), id FROM nodes WHERE label IN ('Entity','System','Technology','Team','Person')`,
	}
	for _, st := range steps {
		if _, err := s.db.Exec(st); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) addColumn(table, col, def string) error {
	rows, err := s.db.Query(`SELECT name FROM pragma_table_info(?)`, table)
	if err != nil {
		return err
	}
	has := false
	for rows.Next() {
		var n string
		_ = rows.Scan(&n)
		if n == col {
			has = true
		}
	}
	rows.Close()
	if has {
		return nil
	}
	_, err = s.db.Exec(fmt.Sprintf(`ALTER TABLE %s ADD COLUMN %s %s`, table, col, def))
	return err
}

func hashEmbed(text string) []float32 {
	v := make([]float32, dim)
	words := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
	if len(words) == 0 {
		words = []string{text}
	}
	for _, w := range words {
		h := fnv.New64a()
		_, _ = h.Write([]byte(stem(w)))
		n := h.Sum64()
		idx := int(n % dim)
		sign := float32(1)
		if n&1 == 1 {
			sign = -1
		}
		v[idx] += sign
	}
	var sum float64
	for _, x := range v {
		sum += float64(x) * float64(x)
	}
	if sum == 0 {
		return v
	}
	norm := float32(math.Sqrt(sum))
	for i := range v {
		v[i] /= norm
	}
	return v
}

// stem trims common English suffixes so "worktrees" and "worktree" hash alike.
func stem(w string) string {
	for _, suf := range []string{"ing", "ed", "es", "s"} {
		if len(w) > len(suf)+3 && strings.HasSuffix(w, suf) {
			return w[:len(w)-len(suf)]
		}
	}
	return w
}

func encodeVec(v []float32) []byte {
	b := make([]byte, len(v)*4)
	for i, x := range v {
		binary.LittleEndian.PutUint32(b[i*4:], math.Float32bits(x))
	}
	return b
}

func decodeVec(b []byte) []float32 {
	if len(b)%4 != 0 {
		return nil
	}
	v := make([]float32, len(b)/4)
	for i := range v {
		v[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
	}
	return v
}

func cosine(a, b []float32) float64 {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	var dot float32
	for i := 0; i < n; i++ {
		dot += a[i] * b[i]
	}
	return float64(dot)
}

func shaKey(s string) string {
	sum := sha256.Sum256([]byte(s))
	return fmt.Sprintf("%x", sum[:8])
}

// normKey lowercases and collapses punctuation so "Orders-Topic" and
// "orders topic" name the same entity.
func normKey(s string) string {
	var b strings.Builder
	sp := false
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			if sp && b.Len() > 0 {
				b.WriteByte(' ')
			}
			sp = false
			b.WriteRune(r)
		} else {
			sp = true
		}
	}
	return b.String()
}

// recordLatency keeps the last 200 search times for the p95 signal.
func (s *Service) recordLatency(d time.Duration) {
	s.latMu.Lock()
	defer s.latMu.Unlock()
	s.lat = append(s.lat, float64(d.Microseconds())/1000)
	if len(s.lat) > 200 {
		s.lat = s.lat[len(s.lat)-200:]
	}
}

func (s *Service) searchP95() (float64, bool) {
	s.latMu.Lock()
	defer s.latMu.Unlock()
	if len(s.lat) < 20 {
		return 0, false
	}
	c := append([]float64(nil), s.lat...)
	sort.Float64s(c)
	return c[len(c)*95/100], true
}
