//go:build integration

package memory

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// tinyVocab is a hand-made WordPiece vocabulary with the classic split.
func tinyTokenizer(t *testing.T) *wordPiece {
	t.Helper()
	words := []string{"[PAD]", "[UNK]", "[CLS]", "[SEP]", "un", "##aff", "##able", "hello", "world", ",", "!", "cafe", "a", "##b", "the", "end"}
	vocab := map[string]int{}
	for i, w := range words {
		vocab[w] = i
	}
	raw, _ := json.Marshal(map[string]any{
		"normalizer": map[string]any{"type": "BertNormalizer", "lowercase": true},
		"model":      map[string]any{"type": "WordPiece", "unk_token": "[UNK]", "continuing_subword_prefix": "##", "max_input_chars_per_word": 100, "vocab": vocab},
	})
	path := filepath.Join(t.TempDir(), "tokenizer.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	tok, err := loadWordPiece(path)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func TestWordPieceSynthetic(t *testing.T) {
	tok := tinyTokenizer(t)
	cases := []struct {
		in   string
		want []int64
	}{
		{"hello world", []int64{2, 7, 8, 3}},
		{"Hello, WORLD!", []int64{2, 7, 9, 8, 10, 3}},
		{"unaffable", []int64{2, 4, 5, 6, 3}},
		{"Café", []int64{2, 11, 3}}, // accent stripped, lowercased
		{"zzz hello", []int64{2, 1, 7, 3}},
		{"unaffableX", []int64{2, 1, 3}}, // no split exists: the whole word is one [UNK]
		{"", []int64{2, 3}},
		{"  \t\n ", []int64{2, 3}},
		{"a\u0000b", []int64{2, 12, 13, 3}}, // control characters vanish; "ab" = a ##b
	}
	for _, c := range cases {
		if got := tok.encode(c.in, 512); !reflect.DeepEqual(got, c.want) {
			t.Errorf("encode(%q) = %v, want %v", c.in, got, c.want)
		}
	}
	// Truncation keeps [CLS] ... [SEP] within the limit.
	got := tok.encode(strings.Repeat("hello ", 100), 10)
	if len(got) != 10 || got[0] != 2 || got[9] != 3 {
		t.Errorf("truncated = %v", got)
	}
	if long := tok.encode(strings.Repeat("x", 500), 512); !reflect.DeepEqual(long, []int64{2, 1, 3}) {
		t.Errorf("over-long word = %v", long)
	}
}

// modelDirForTests finds the real model files, or "" when they are absent.
func modelDirForTests() string {
	for _, d := range []string{os.Getenv(modelDirEnv)} {
		if d != "" && modelPresent(d) {
			return d
		}
	}
	home, _ := os.UserHomeDir()
	d := filepath.Join(home, ".guild", "memory", "models", onnxModelName)
	if modelPresent(d) {
		return d
	}
	return ""
}

func TestWordPieceRealVocab(t *testing.T) {
	dir := modelDirForTests()
	if dir == "" {
		t.Skip("model files not present")
	}
	tok, err := loadWordPiece(filepath.Join(dir, tokenizerName))
	if err != nil {
		t.Fatal(err)
	}
	// Ids from bert-base-uncased, the vocabulary nomic-embed-text uses.
	cases := []struct {
		in   string
		want []int64
	}{
		{"hello world", []int64{101, 7592, 2088, 102}},
		{"Hello, World!", []int64{101, 7592, 1010, 2088, 999, 102}},
		{"search_query: what", []int64{101, 3945, 1035, 23032, 1024, 2054, 102}},
		{"The quick brown fox", []int64{101, 1996, 4248, 2829, 4419, 102}},
		{"embeddings", []int64{101, 7861, 8270, 4667, 2015, 102}},
		{"Café", []int64{101, 7668, 102}},
	}
	for _, c := range cases {
		if got := tok.encode(c.in, 512); !reflect.DeepEqual(got, c.want) {
			t.Errorf("encode(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestPoolNormalize(t *testing.T) {
	const tokens, width = 3, 768
	h := make([]float32, tokens*width)
	for i := range h {
		h[i] = float32(math.Sin(float64(i)))
	}
	v := poolNormalize(h, tokens, width)
	if len(v) != dim {
		t.Fatalf("len %d", len(v))
	}
	var sum float64
	for _, x := range v {
		sum += float64(x) * float64(x)
	}
	if math.Abs(sum-1) > 1e-4 {
		t.Fatalf("norm^2 = %f", sum)
	}
}

func TestRuntimeLookupOrder(t *testing.T) {
	t.Setenv(runtimeEnv, "/nonexistent/libonnxruntime.dylib")
	lib, searched := findRuntime()
	if searched[0] != "/nonexistent/libonnxruntime.dylib" {
		t.Fatalf("the environment variable must be searched first: %v", searched)
	}
	last := searched[len(searched)-1]
	if lib == "" && !strings.Contains(strings.Join(searched, " "), "/opt/homebrew/lib/libonnxruntime.dylib") {
		t.Fatalf("homebrew paths missing: %v (%s)", searched, last)
	}
	var bundle bool
	for _, c := range searched {
		bundle = bundle || strings.Contains(c, "Frameworks/libonnxruntime.dylib")
	}
	if !bundle {
		t.Fatalf("app bundle Frameworks path missing: %v", searched)
	}
}

func TestDownloadVerifiesChecksum(t *testing.T) {
	body := []byte(strings.Repeat("model bytes ", 100))
	sum := sha256.Sum256(body)
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	files := []modelFile{{remote: "a/m.bin", name: "m.bin", sha256: hex.EncodeToString(sum[:]), size: int64(len(body))}}

	dir := t.TempDir()
	var prog downloadProgress
	if err := downloadModel(t.Context(), dir, srv.URL, files, &prog); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "m.bin")); string(got) != string(body) {
		t.Fatal("file not stored")
	}
	if prog.done.Load() != int64(len(body)) {
		t.Fatalf("progress %d", prog.done.Load())
	}
	if err := downloadModel(t.Context(), dir, srv.URL, files, &prog); err != nil || hits != 1 {
		t.Fatalf("a present file must not download again: err=%v hits=%d", err, hits)
	}

	bad := []modelFile{{remote: "m.bin", name: "bad.bin", sha256: strings.Repeat("0", 64), size: int64(len(body))}}
	dir2 := t.TempDir()
	err := downloadModel(t.Context(), dir2, srv.URL, bad, &downloadProgress{})
	if err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("want checksum error, got %v", err)
	}
	if ents, _ := os.ReadDir(dir2); len(ents) != 0 {
		t.Fatalf("a corrupt download must leave nothing behind: %v", ents)
	}
}

// fakeEmbedder produces vectors unlike the hash embedder's, so a mixed
// comparison would be visible.
func fakeEmbedder(name string) *embedder {
	return &embedder{name: name, fn: func(text string, _ bool) ([]float32, error) {
		return hashEmbed("zz " + text + " zz"), nil
	}}
}

func TestEmbedderSwitchNeverMixesModels(t *testing.T) {
	s := openMem(t)
	for _, n := range []string{"Use sqlite for storage", "Prefer worktrees per session", "Cache invalidation lesson"} {
		if _, err := s.Record("record_decision", map[string]any{"name": n, "summary": n + " because it is simple"}); err != nil {
			t.Fatal(err)
		}
	}
	ix, _ := s.index()
	if len(ix.nodes) == 0 || ix.model != hashModelName {
		t.Fatalf("hash index = %d nodes, model %q", len(ix.nodes), ix.model)
	}

	s.activate(fakeEmbedder("fake-1"))
	// Existing hash vectors do not belong to the new model.
	ix, _ = s.index()
	if ix.model != "fake-1" || len(ix.nodes) != 3 {
		t.Fatalf("index = %d nodes, model %q", len(ix.nodes), ix.model)
	}
	for i, v := range ix.nvec {
		if v != nil {
			t.Fatalf("node %d kept a vector from another model", i)
		}
	}
	// Search still answers through full-text search meanwhile.
	hits, err := s.Search("sqlite", 5)
	if err != nil || len(hits) == 0 {
		t.Fatalf("search during re-embed: %v %v", hits, err)
	}
	// The background writer may already have re-embedded the rows, so only the
	// state that holds whatever its progress is asserted here.
	st := s.embedderStatus()
	if st["active"] != "fake-1" {
		t.Fatalf("status = %v", st)
	}
	s.queueReembed("fake-1")
	var jobs int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM jobs WHERE kind='reembed' AND status IN ('pending','running')`).Scan(&jobs)
	if jobs > 1 {
		t.Fatalf("queueReembed must not duplicate in-flight jobs, got %d", jobs)
	}

	deadline := time.Now().Add(15 * time.Second)
	for {
		st := s.embedderStatus()["vectors"].(map[string]int)
		if st["needs_reembed"] == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("re-embed did not finish: %v", st)
		}
		time.Sleep(50 * time.Millisecond)
	}
	ix, _ = s.index()
	for i, v := range ix.nvec {
		if v == nil {
			t.Fatalf("node %d has no vector after re-embed", i)
		}
	}
	var status string
	_ = s.db.QueryRow(`SELECT status FROM jobs WHERE kind='reembed'`).Scan(&status)
	if status != "done" {
		t.Fatalf("job status %q", status)
	}
}

func TestReembedKeepsConcurrentEdit(t *testing.T) {
	s := openMem(t)
	if _, err := s.Record("record_fact", map[string]any{"name": "Original fact", "summary": "old text"}); err != nil {
		t.Fatal(err)
	}
	e := fakeEmbedder("fake-2")
	s.es.active.Store(e)
	// An edit lands with the new model before the stale row is processed.
	if _, err := s.Record("record_fact", map[string]any{"name": "Original fact", "summary": "new text"}); err != nil {
		t.Fatal(err)
	}
	left, err := s.reembedStep(e)
	if err != nil || left != 0 {
		t.Fatalf("left=%d err=%v", left, err)
	}
	var model string
	_ = s.db.QueryRow(`SELECT emb_model FROM nodes WHERE name='Original fact'`).Scan(&model)
	if model != "fake-2" {
		t.Fatalf("model %q", model)
	}
}

func TestMigrationStampsExistingVectorsAsHash(t *testing.T) {
	path := filepath.Join(t.TempDir(), "memory.db")
	t.Setenv("GUILD_EMBEDDER", "hash")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Record("record_fact", map[string]any{"name": "Old row", "summary": "x"}); err != nil {
		t.Fatal(err)
	}
	// Simulate a v2 database: no emb_model column.
	for _, q := range []string{`ALTER TABLE nodes DROP COLUMN emb_model`, `ALTER TABLE excerpts DROP COLUMN emb_model`, `PRAGMA user_version=2`} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	_ = s.Close()
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var model string
	if err := s.db.QueryRow(`SELECT emb_model FROM nodes WHERE name='Old row'`).Scan(&model); err != nil || model != hashModelName {
		t.Fatalf("model %q err %v", model, err)
	}
}

func TestStatusReportsWhyHash(t *testing.T) {
	t.Setenv("GUILD_EMBEDDER", "")
	t.Setenv(runtimeEnv, "")
	t.Setenv(modelDirEnv, t.TempDir())
	s, err := Open(filepath.Join(t.TempDir(), "memory.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	_ = s.activeModel() // a short-lived process tries once, without downloading
	st := s.embedderStatus()
	if st["active"] != hashModelName || st["semantic"] != false {
		t.Fatalf("status %v", st)
	}
	reason, _ := st["reason"].(string)
	if _, searched := findRuntime(); !strings.Contains(reason, "not found") && !strings.Contains(reason, "not downloaded") {
		t.Fatalf("reason %q (searched %v)", reason, searched)
	}
}

// requireONNX skips unless the runtime library and model are present.
func requireONNX(tb testing.TB) *onnxEmbedder {
	tb.Helper()
	lib := os.Getenv(runtimeEnv)
	if lib == "" {
		tb.Skip(runtimeEnv + " not set")
	}
	dir := modelDirForTests()
	if dir == "" {
		tb.Skip("embedding model not present")
	}
	e, err := newONNXEmbedder(lib, dir)
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(e.close)
	return e
}

func TestONNXSemanticSimilarity(t *testing.T) {
	e := requireONNX(t)
	emb := func(s string, q bool) []float32 {
		v, err := e.embed(s, q)
		if err != nil {
			t.Fatal(err)
		}
		if len(v) != dim {
			t.Fatalf("dim %d", len(v))
		}
		return v
	}
	q := emb("how do I cancel my subscription", true)
	related := emb("Steps to terminate your membership and stop recurring billing", false)
	unrelated := emb("The mitochondria is the powerhouse of the cell", false)
	rs, us := cosine(q, related), cosine(q, unrelated)
	t.Logf("related %.3f unrelated %.3f", rs, us)
	if rs <= us+0.1 {
		t.Fatalf("related %.3f should clearly beat unrelated %.3f", rs, us)
	}
	if n := cosine(q, q); math.Abs(n-1) > 1e-3 {
		t.Fatalf("not unit length: %f", n)
	}
	// Paraphrases beat shared words: no word of the query appears in the related text.
	a := emb("database connection pool exhausted under load", false)
	b := emb("running out of sockets to the data store when traffic spikes", false)
	c := emb("chocolate cake recipe with raspberries", false)
	if cosine(a, b) <= cosine(a, c) {
		t.Fatalf("paraphrase %.3f <= unrelated %.3f", cosine(a, b), cosine(a, c))
	}
}

func TestONNXEndToEndSearch(t *testing.T) {
	e := requireONNX(t)
	s := openMem(t)
	s.activate(&embedder{name: onnxModelName, fn: e.embed})
	for _, r := range [][2]string{
		{"Rotate credentials quarterly", "API tokens and passwords must be changed every three months"},
		{"Use blue-green deploys", "Ship new versions beside the old ones and switch traffic over"},
		{"Prefer table tests", "Go tests are written as tables of cases"},
	} {
		if _, err := s.Record("record_decision", map[string]any{"name": r[0], "summary": r[1]}); err != nil {
			t.Fatal(err)
		}
	}
	hits, err := s.Search("how often should secrets be refreshed", 3)
	if err != nil || len(hits) == 0 || hits[0].Name != "Rotate credentials quarterly" {
		t.Fatalf("hits %+v err %v", hits, err)
	}
}

func BenchmarkONNXEmbedShort(b *testing.B) {
	e := requireONNX(b)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := e.embed("how do I cancel my subscription", true); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkONNXEmbedParagraph(b *testing.B) {
	e := requireONNX(b)
	text := strings.Repeat("We decided to use SQLite for the memory store because it is embedded and needs no server. ", 8)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := e.embed(text, false); err != nil {
			b.Fatal(err)
		}
	}
}

func TestSetEmbedderModeSwitchesAtRuntime(t *testing.T) {
	t.Setenv("GUILD_EMBEDDER", "")
	t.Setenv(modelDirEnv, t.TempDir())
	t.Setenv(downloadOffEnv, "1")
	s, err := Open(filepath.Join(t.TempDir(), "memory.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	stage := func() string {
		s.es.mu.Lock()
		defer s.es.mu.Unlock()
		return s.es.stage
	}
	waitFor := func(want string) {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			if stage() == want {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("stage %q, want %q", stage(), want)
	}
	s.StartEmbedderSetup()
	waitFor("failed") // no model on disk and downloads are off
	s.activate(fakeEmbedder("fake-1"))
	if s.liveModel() != "fake-1" {
		t.Fatal("fake embedder not live")
	}
	s.SetEmbedderMode("hash")
	waitFor("disabled")
	if s.liveModel() != hashModelName {
		t.Fatalf("live model after hash mode: %s", s.liveModel())
	}
	if st := s.embedderStatus(); !strings.Contains(st["reason"].(string), "setting") {
		t.Fatalf("reason %v", st["reason"])
	}
	s.SetEmbedderMode("auto")
	waitFor("failed") // setup ran again
}
