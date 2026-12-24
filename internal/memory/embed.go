package memory

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

// embedder turns text into a unit vector. name is stored with every vector,
// and vectors from different names are never compared with each other.
type embedder struct {
	name string
	fn   func(text string, query bool) ([]float32, error)
	stop func()
}

var hashEmbedder = &embedder{name: hashModelName, fn: func(text string, _ bool) ([]float32, error) { return hashEmbed(text), nil }}

// embedState is the live embedder and the story of how it got there.
type embedState struct {
	active atomic.Pointer[embedder] // nil means the hash embedder
	once   sync.Once
	bg     atomic.Bool   // the daemon started background setup (download, retry)
	wake   chan struct{} // nudges the setup loop after a mode change

	mu       sync.Mutex
	mode     string // the embedder setting: auto, onnx or hash
	reason   string // why ONNX is not active; empty when it is
	stage    string // idle, downloading, loading, active, disabled, failed
	runtime  string
	progress *downloadProgress
}

// current returns the embedder to use now. A short-lived process loads the
// model (if it is already on disk) on first use; the daemon sets up in the
// background and meanwhile serves with the hash embedder.
func (s *Service) current() *embedder {
	if e := s.es.active.Load(); e != nil {
		return e
	}
	s.es.once.Do(func() { s.setupEmbedder(false) })
	if e := s.es.active.Load(); e != nil {
		return e
	}
	return hashEmbedder
}

// StartEmbedderSetup is called by the long-running daemon: it downloads the
// model if needed (never blocking a search or hook), loads it, and keeps
// retrying while the runtime or model is missing. Calling it twice is safe.
func (s *Service) StartEmbedderSetup() {
	s.es.once.Do(func() {
		s.es.bg.Store(true)
		go s.embedderLoop()
	})
}

// embedderLoop keeps the live embedder matching the setting: it brings ONNX
// up (retrying while the runtime or model is missing), re-queues vectors other
// processes stored with the hash embedder, and drops ONNX when the mode turns
// to hash.
func (s *Service) embedderLoop() {
	const retry, recheck = 10 * time.Minute, 3 * time.Minute
	for {
		wait := retry
		switch off, _ := s.embedderOff(); {
		case off:
			s.deactivate()
			wait = 24 * time.Hour
		case s.es.active.Load() != nil:
			s.queueReembed(s.es.active.Load().name)
			wait = recheck
		case s.setupEmbedder(true):
			wait = recheck
		}
		select {
		case <-s.stop:
			return
		case <-s.es.wake:
		case <-time.After(wait):
		}
	}
}

// SetEmbedderMode applies the embedder setting: "hash" turns the semantic
// embedder off, "auto" and "onnx" bring it up when the runtime and model are
// available. GUILD_EMBEDDER=hash overrides the setting. Safe to call
// whenever the setting changes.
func (s *Service) SetEmbedderMode(mode string) {
	s.es.mu.Lock()
	changed := s.es.mode != mode
	s.es.mode = mode
	s.es.mu.Unlock()
	if !changed {
		return
	}
	select {
	case s.es.wake <- struct{}{}:
	default:
	}
}

// embedderOff reports whether semantic embeddings are switched off, and why.
func (s *Service) embedderOff() (bool, string) {
	if os.Getenv("GUILD_EMBEDDER") == "hash" {
		return true, "GUILD_EMBEDDER=hash"
	}
	s.es.mu.Lock()
	mode := s.es.mode
	s.es.mu.Unlock()
	if mode == "hash" {
		return true, "the embedder setting is hash"
	}
	return false, ""
}

// deactivate switches to hash embeddings. The ONNX session is released after
// a delay so a call that already holds it can finish.
func (s *Service) deactivate() {
	_, reason := s.embedderOff()
	if old := s.es.active.Swap(nil); old != nil {
		if old.stop != nil {
			time.AfterFunc(30*time.Second, old.stop)
		}
		s.idxMu.Lock()
		s.idx = nil
		s.idxMu.Unlock()
		s.gen.Add(1)
	}
	s.setEmbedStatus("disabled", reason)
}

func (s *Service) setEmbedStatus(stage, reason string) {
	s.es.mu.Lock()
	s.es.stage, s.es.reason = stage, reason
	s.es.mu.Unlock()
}

// setupEmbedder tries to bring ONNX up. It reports true when the embedder is
// active or ONNX is disabled for good (nothing more to retry).
func (s *Service) setupEmbedder(download bool) bool {
	if off, reason := s.embedderOff(); off {
		s.setEmbedStatus("disabled", reason)
		return true
	}
	lib, searched := findRuntime()
	if lib == "" {
		s.setEmbedStatus("failed", fmt.Sprintf("ONNX Runtime library not found (set %s, or install libonnxruntime.dylib in the app bundle's Contents/Frameworks or Homebrew; looked in %v)", runtimeEnv, searched))
		return false
	}
	s.es.mu.Lock()
	s.es.runtime = lib
	s.es.mu.Unlock()
	dir := s.modelDir()
	if !modelPresent(dir) {
		if !download || os.Getenv(downloadOffEnv) != "" {
			why := "embedding model is not downloaded (the daemon downloads it on first use)"
			if os.Getenv(downloadOffEnv) != "" {
				why = "embedding model is not downloaded and downloads are off (" + downloadOffEnv + ")"
			}
			s.setEmbedStatus("failed", why)
			return false
		}
		prog := &downloadProgress{}
		s.es.mu.Lock()
		s.es.progress = prog
		s.es.mu.Unlock()
		s.setEmbedStatus("downloading", "downloading embedding model")
		base := os.Getenv(modelBaseEnv)
		if base == "" {
			base = modelRepoBase
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		go func() { // abort when the service closes
			select {
			case <-s.stop:
				cancel()
			case <-ctx.Done():
			}
		}()
		err := downloadModel(ctx, dir, base, modelFiles, prog)
		cancel()
		if err != nil {
			s.setEmbedStatus("failed", "embedding model download failed: "+err.Error())
			return false
		}
	}
	s.setEmbedStatus("loading", "loading embedding model")
	oe, err := newONNXEmbedder(lib, dir)
	if err != nil {
		s.setEmbedStatus("failed", "cannot start ONNX embedder: "+err.Error())
		return false
	}
	e := &embedder{name: onnxModelName, stop: oe.close, fn: oe.embed}
	s.activate(e)
	return true
}

// activate makes e the live embedder, drops vector caches built for the old
// one, and queues a background re-embed for rows stored under another model.
func (s *Service) activate(e *embedder) {
	s.es.active.Store(e)
	s.setEmbedStatus("active", "")
	s.idxMu.Lock()
	s.idx = nil
	s.idxMu.Unlock()
	s.gen.Add(1)
	s.queueReembed(e.name)
}

// embedDoc embeds text for storage and reports which model produced it.
func (s *Service) embedDoc(text string) ([]float32, string) { return s.embedWith(text, false) }

// embedQuery embeds a search query; the model name selects the vector index.
func (s *Service) embedQuery(text string) ([]float32, string) { return s.embedWith(text, true) }

func (s *Service) embedWith(text string, query bool) ([]float32, string) {
	e := s.current()
	if v, err := e.fn(text, query); err == nil && len(v) == dim {
		return v, e.name
	}
	return hashEmbed(text), hashModelName
}

// embed is the stored-document embedding without its model name.
func (s *Service) embed(text string) []float32 {
	v, _ := s.embedDoc(text)
	return v
}

// activeModel is the name of the live embedder, loading it if this process has not tried yet.
func (s *Service) activeModel() string { return s.current().name }

// liveModel is the name of the embedder that is live right now, without starting anything.
func (s *Service) liveModel() string {
	if e := s.es.active.Load(); e != nil {
		return e.name
	}
	return hashModelName
}

// embedderStatus describes the live embedder for memory_status.
func (s *Service) embedderStatus() map[string]any {
	name := hashModelName
	if e := s.es.active.Load(); e != nil {
		name = e.name
	}
	s.es.mu.Lock()
	stage, reason, rt, prog := s.es.stage, s.es.reason, s.es.runtime, s.es.progress
	s.es.mu.Unlock()
	if stage == "" {
		stage = "idle"
		if name == hashModelName {
			if s.es.bg.Load() {
				stage = "starting"
			} else {
				reason = "not started in this process (the daemon loads it); run a search to try loading it here"
			}
		}
	}
	out := map[string]any{"active": name, "semantic": name != hashModelName, "stage": stage}
	if reason != "" {
		out["reason"] = reason
	}
	if rt != "" {
		out["runtime"] = rt
	}
	if prog != nil && stage == "downloading" {
		out["download"] = prog.describe()
	}
	var stale, current int
	count := func(q string, args ...any) {
		var n int
		if s.db.QueryRow(q, args...).Scan(&n) == nil {
			stale += n
		}
	}
	count(`SELECT COUNT(*) FROM nodes WHERE emb_model!=? AND label NOT IN `+entityLabelList, name)
	count(`SELECT COUNT(*) FROM excerpts WHERE emb_model!=?`, name)
	_ = s.db.QueryRow(`SELECT (SELECT COUNT(*) FROM nodes WHERE emb_model=? AND label NOT IN `+entityLabelList+`)+(SELECT COUNT(*) FROM excerpts WHERE emb_model=?)`, name, name).Scan(&current)
	out["vectors"] = map[string]int{"current_model": current, "needs_reembed": stale}
	return out
}

// embedderNote is the one-line summary for memory_status.
func (s *Service) embedderNote() string {
	st := s.embedderStatus()
	if st["semantic"] == true {
		note := "semantic embeddings (" + st["active"].(string) + ")"
		if v := st["vectors"].(map[string]int); v["needs_reembed"] > 0 {
			note += fmt.Sprintf("; %d older vectors are being re-embedded in the background and are matched by full-text search until then", v["needs_reembed"])
		}
		return note
	}
	note := "hash embeddings: they match shared words, not meaning; full-text search carries exact terms"
	if r, _ := st["reason"].(string); r != "" {
		note += "; semantic (ONNX) embeddings are not live: " + r
	}
	return note
}

// closeEmbedder releases the ONNX session.
func (s *Service) closeEmbedder() {
	if e := s.es.active.Load(); e != nil && e.stop != nil {
		e.stop()
	}
}

// reembedPayload is the exact job payload for a model, so a job for an old
// model is recognizable and a process running another model leaves it alone.
func reembedPayload(model string) string { return fmt.Sprintf(`{"model":%q}`, model) }

// queueReembed enqueues one job to re-embed rows stored under another model.
func (s *Service) queueReembed(model string) {
	if s.Degraded() != "" {
		return
	}
	var stale int
	_ = s.db.QueryRow(`SELECT (SELECT COUNT(*) FROM nodes WHERE emb_model!=? AND label NOT IN `+entityLabelList+`)+(SELECT COUNT(*) FROM excerpts WHERE emb_model!=?)`, model, model).Scan(&stale)
	if stale == 0 {
		return
	}
	// Jobs for other models are obsolete once this model is live.
	_, _ = s.db.Exec(`UPDATE jobs SET status='done', error='superseded' WHERE kind='reembed' AND status IN ('pending','running') AND payload!=?`, reembedPayload(model))
	var have int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM jobs WHERE kind='reembed' AND status IN ('pending','running') AND payload=?`, reembedPayload(model)).Scan(&have)
	if have > 0 {
		return
	}
	_, _ = s.db.Exec(`INSERT INTO jobs(kind, payload, created_at) VALUES('reembed',?,?)`, reembedPayload(model), time.Now().Unix())
}

const reembedBatch = 48

// reembedStep re-embeds one batch of rows stored under a model other than
// model, and returns how many remain. Each row is replaced only if it has
// not changed since it was read, so a concurrent edit is never overwritten
// with a stale vector.
func (s *Service) reembedStep(e *embedder) (remaining int, err error) {
	type row struct {
		id      int64
		text    string
		updated int64
	}
	nodes, err := queryAll(&s.db, "nodes to re-embed", func(rows *sql.Rows) (r row, err error) {
		err = rows.Scan(&r.id, &r.text, &r.updated)
		return r, err
	}, `SELECT id, name||char(10)||summary||char(10)||aliases, updated_at FROM nodes WHERE emb_model!=? AND label NOT IN `+entityLabelList+` LIMIT ?`, e.name, reembedBatch)
	if err != nil {
		return 0, err
	}
	var excs []row
	if room := reembedBatch - len(nodes); room > 0 {
		excs, err = queryAll(&s.db, "excerpts to re-embed", func(rows *sql.Rows) (r row, err error) {
			err = rows.Scan(&r.id, &r.text)
			return r, err
		}, `SELECT id, text FROM excerpts WHERE emb_model!=? LIMIT ?`, e.name, room)
		if err != nil {
			return 0, err
		}
	}
	type out struct {
		id, updated int64
		blob        []byte
	}
	embed := func(rs []row) ([]out, error) {
		var res []out
		for _, r := range rs {
			v, err := e.fn(r.text, false)
			if err != nil {
				return nil, err
			}
			res = append(res, out{r.id, r.updated, encodeVec(v)})
		}
		return res, nil
	}
	nv, err := embed(nodes)
	if err != nil {
		return 0, err
	}
	ev, err := embed(excs)
	if err != nil {
		return 0, err
	}
	err = s.tx(func(q dbq) error {
		for _, o := range nv {
			if _, err := q.Exec(`UPDATE nodes SET embedding=?, emb_model=? WHERE id=? AND updated_at=? AND emb_model!=?`, o.blob, e.name, o.id, o.updated, e.name); err != nil {
				return err
			}
		}
		for _, o := range ev {
			if _, err := q.Exec(`UPDATE excerpts SET embedding=?, emb_model=? WHERE id=? AND emb_model!=?`, o.blob, e.name, o.id, e.name); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	s.idxMu.Lock()
	s.idx = nil // new vectors appear in the next search
	s.idxMu.Unlock()
	// A node that changed under us stays stale and is picked up next batch,
	// where it is read fresh; count what is left.
	err = s.db.QueryRow(`SELECT (SELECT COUNT(*) FROM nodes WHERE emb_model!=? AND label NOT IN `+entityLabelList+`)+(SELECT COUNT(*) FROM excerpts WHERE emb_model!=?)`, e.name, e.name).Scan(&remaining)
	return remaining, err
}
