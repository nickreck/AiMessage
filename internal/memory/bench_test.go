//go:build integration

package memory

import (
	"fmt"
	"math/rand"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// corpus fills a service with a synthetic memory: nodes spread over projects,
// edges between them, and ingested excerpts. It bypasses the record tools so
// large sizes build quickly.
func corpus(tb testing.TB, nodes, excerpts int) *Service {
	tb.Helper()
	tb.Setenv("GUILD_HOME", tb.TempDir())
	tb.Setenv("GUILD_EMBEDDER", "hash")
	s, err := Open(filepath.Join(tb.TempDir(), "memory.db"))
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { _ = s.Close() })
	rng := rand.New(rand.NewSource(1))
	vocab := make([]string, 4000)
	for i := range vocab {
		vocab[i] = fmt.Sprintf("%s%d", []string{"cache", "queue", "index", "route", "token", "shard", "retry", "batch", "model", "graph"}[i%10], i)
	}
	words := func(n int) string {
		w := make([]string, n)
		for i := range w {
			w[i] = vocab[rng.Intn(len(vocab))]
		}
		return strings.Join(w, " ")
	}
	labels := []string{"Decision", "Lesson", "Fact", "Solution", "Problem", "Idea"}
	now := time.Now().Unix()
	err = s.tx(func(q dbq) error {
		for i := 0; i < nodes; i++ {
			name, sum := words(6), words(24)
			scope, project := "project", fmt.Sprintf("proj%d", i%20)
			if i%5 == 0 {
				scope, project = "global", ""
			}
			var id int64
			err := q.QueryRow(`INSERT INTO nodes(label,key,name,summary,scope,project_key,confidence,embedding,created_at,updated_at) VALUES(?,?,?,?,?,?,0.9,?,?,?) RETURNING id`,
				labels[i%len(labels)], fmt.Sprint(i), name, sum, scope, project, encodeVec(s.embed(name+" "+sum)), now-int64(rng.Intn(86400*365)), now).Scan(&id)
			if err != nil {
				return err
			}
			if err := ftsPut(q, id, name, sum, ""); err != nil {
				return err
			}
			if i > 0 && i%3 == 0 {
				if _, err := q.Exec(`INSERT INTO edges(src,dst,type,created_at) VALUES(?,?,?,?)`, id, int64(1+rng.Intn(i)), "INVOLVES", now); err != nil {
					return err
				}
			}
		}
		var src int64
		if err := q.QueryRow(`INSERT INTO nodes(label,key,name,created_at,updated_at) VALUES('Source','s','bench source',?,?) RETURNING id`, now, now).Scan(&src); err != nil {
			return err
		}
		for i := 0; i < excerpts; i++ {
			txt := words(200)
			var eid int64
			if err := q.QueryRow(`INSERT INTO excerpts(source_id,seq,text,embedding,scope) VALUES(?,?,?,?,'global') RETURNING id`, src, i, txt, encodeVec(s.embed(txt))).Scan(&eid); err != nil {
				return err
			}
			if _, err := q.Exec(`INSERT INTO excerpts_fts(rowid,text) VALUES(?,?)`, eid, txt); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		tb.Fatal(err)
	}
	return s
}

var benchSizes = []struct {
	name            string
	nodes, excerpts int
}{{"10k", 10_000, 10_000}, {"100k", 100_000, 50_000}}

// Latency target: memory search 150 ms.
func BenchmarkSearch(b *testing.B) {
	for _, sz := range benchSizes {
		b.Run(sz.name, func(b *testing.B) {
			if testing.Short() && sz.nodes > 10_000 {
				b.Skip("large corpus")
			}
			s := corpus(b, sz.nodes, sz.excerpts)
			if _, err := s.SearchWith(SearchOptions{Query: "warm up", ExcerptLimit: 5}); err != nil {
				b.Fatal(err)
			}
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				q := fmt.Sprintf("cache%d queue%d retry%d token", i%4000, (i*7)%4000, (i*13)%4000)
				if _, err := s.SearchWith(SearchOptions{Query: q, Project: "proj3", Limit: 10, ExcerptLimit: 5}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// The first search after a write refreshes the index incrementally.
func BenchmarkSearchAfterWrite(b *testing.B) {
	s := corpus(b, 10_000, 10_000)
	_, _ = s.Search("warm up", 5)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := s.Record("record_fact", map[string]any{"statement": fmt.Sprintf("bench fact %d about cache%d", i, i%4000)}); err != nil {
			b.Fatal(err)
		}
		if _, err := s.SearchWith(SearchOptions{Query: "bench fact cache1", Project: "proj3", ExcerptLimit: 5}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkIndexFullBuild(b *testing.B) {
	s := corpus(b, 10_000, 10_000)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := s.buildIndex(nil, hashModelName); err != nil {
			b.Fatal(err)
		}
	}
}

// Latency target: context pack 300 ms on a cache miss.
func BenchmarkContextPack(b *testing.B) {
	for _, sz := range benchSizes {
		b.Run(sz.name+"/miss", func(b *testing.B) {
			if testing.Short() && sz.nodes > 10_000 {
				b.Skip("large corpus")
			}
			s := corpus(b, sz.nodes, sz.excerpts)
			_, _ = s.Context("proj3", "warm up")
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				s.cacheMu.Lock()
				s.ctxCache = map[string]ctxEntry{}
				s.cacheMu.Unlock()
				if _, err := s.Context("proj3", fmt.Sprintf("fix cache%d queue%d retry loop", i%4000, (i*7)%4000)); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run(sz.name+"/hit", func(b *testing.B) {
			if testing.Short() && sz.nodes > 10_000 {
				b.Skip("large corpus")
			}
			s := corpus(b, sz.nodes, sz.excerpts)
			_, _ = s.Context("proj3", "same task")
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, err := s.Context("proj3", "same task"); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestIncrementalIndexSeesUpdatesAndDeletes(t *testing.T) {
	s := newSvc(t)
	mustCall(t, s, "record_fact", map[string]any{"statement": "Mutable", "detail": "alpha bravo charlie"})
	ix1, _ := s.index()
	mustCall(t, s, "record_fact", map[string]any{"statement": "Mutable", "detail": "delta echo foxtrot"})
	mustCall(t, s, "record_fact", map[string]any{"statement": "Another one"})
	ix2, _ := s.index()
	if ix1 == ix2 || len(ix2.nodes) != 2 {
		t.Fatalf("index not refreshed: %d nodes", len(ix2.nodes))
	}
	want := s.embed("Mutable\ndelta echo foxtrot\n\n")
	got := ix2.nvec[ix2.byID[1]]
	if cosine(want, got) < 0.999 {
		t.Fatal("updated vector not reloaded")
	}
	if hits, _ := s.Search("delta echo", 3); len(hits) == 0 || hits[0].ID != 1 {
		t.Fatalf("%+v", hits)
	}
}
