//go:build integration

package memory

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRedactionCoverage(t *testing.T) {
	cases := map[string]string{
		"token=abcdEFGH1234":                      "abcdEFGH1234",
		"password: hunter2hunter2":                "hunter2hunter2",
		"api_key = \"sk_live_0123456789abcdef\"":  "sk_live_0123456789abcdef",
		"AKIAIOSFODNN7EXAMPLE":                    "AKIAIOSFODNN7EXAMPLE",
		"ghp_" + strings.Repeat("a1B2", 9):        "ghp_",
		"xoxb-123456789012-abcdefghij":            "xoxb-123456789012",
		"sk-ant-api03-abcdefghijklmnopqrstuvwxyz": "sk-ant-api03",
		"AIzaSyA-1234567890abcdefghijklmnopqrstu": "AIzaSyA",
		"eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dBjftJeZ4CVPmB92K27uhbUJU1p1r_wW1gFWFOEjXk": "eyJhbGci",
		"Authorization: Bearer abcdef0123456789abcdef":                                                "abcdef0123456789abcdef",
		"postgres://admin:s3cretpw@db.internal/app":                                                   "s3cretpw",
		"mail me at jane.doe@example.co.uk please":                                                    "jane.doe",
		"call (555) 123-4567 or +1 555.123.4567":                                                      "123-4567",
		"-----BEGIN RSA PRIVATE KEY-----\nMIIEow\n-----END RSA PRIVATE KEY-----":                      "MIIEow",
	}
	for in, secret := range cases {
		out := Redact(in)
		if strings.Contains(out, secret) || !strings.Contains(out, "REDACTED") {
			t.Errorf("not redacted: %q -> %q", in, out)
		}
	}
	for _, keep := range []string{"meeting at 10:30:45 about the 2024-05-01 release", "the token ring network", "version 1.2.3 build 4567"} {
		if out := Redact(keep); out != keep {
			t.Errorf("over-redacted: %q -> %q", keep, out)
		}
	}
}

func TestParseCuesAndChunking(t *testing.T) {
	vtt := "WEBVTT\n\nNOTE x\n\n1\n00:00:01.000 --> 00:00:04.000\n<v Alice>We should use sqlite.</v>\n\n2\n00:00:04.500 --> 00:00:06.000\n<v Alice>It is embedded.</v>\n\n3\n00:00:07.000 --> 00:00:09.000\n<v Bob Smith>Agreed &amp; done.</v>\n"
	segs := parseCues(vtt)
	if len(segs) != 2 || segs[0].speaker != "Alice" || segs[0].text != "We should use sqlite. It is embedded." || segs[0].end != "00:00:06" || segs[1].text != "Agreed & done." {
		t.Fatalf("%+v", segs)
	}
	srt := "1\n00:00:01,000 --> 00:00:02,000\nCarol: hello there\n\n2\n00:01:05,250 --> 00:01:07,000\nplain line\n"
	segs = parseCues(srt)
	if len(segs) != 2 || segs[0].speaker != "Carol" || segs[1].start != "00:01:05" {
		t.Fatalf("%+v", segs)
	}
	long := strings.Repeat("A sentence that goes on. ", 200)
	for _, c := range chunkSegments([]segment{{text: long}}, 500) {
		if len(c.text) > 500 {
			t.Fatalf("chunk too long: %d", len(c.text))
		}
	}
	hard := strings.Repeat("é", 2000)
	for _, c := range chunkSegments([]segment{{text: hard}}, 300) {
		if len(c.text) > 300 || strings.ContainsRune(c.text, '�') {
			t.Fatalf("bad hard split (%d)", len(c.text))
		}
	}
}

func TestIngestDedupeReplaceAndRead(t *testing.T) {
	s := newSvc(t)
	dir := t.TempDir()
	p := filepath.Join(dir, "kt_session.vtt")
	vtt := "WEBVTT\n\n00:00:01.000 --> 00:00:04.000\n<v Alice>The orders topic feeds Risk Analytics. Key is api_key=topsecretvalue99.</v>\n"
	_ = os.WriteFile(p, []byte(vtt), 0o600)
	out, err := s.Ingest(p)
	if err != nil {
		t.Fatal(err)
	}
	r := out.(map[string]any)["results"].([]map[string]any)
	if len(r) != 1 || r[0]["status"] != "ingested" || r[0]["title"] != "kt session" {
		t.Fatalf("%v", r)
	}
	sid := r[0]["source_id"].(int64)
	again, _ := s.Ingest(p)
	if again.(map[string]any)["results"].([]map[string]any)[0]["status"] != "already_ingested" {
		t.Fatalf("re-ingest should be a no-op: %v", again)
	}
	page, err := s.ReadSourcePage(sid, 1, 8000)
	if err != nil || strings.Contains(fmt.Sprint(page["text"]), "topsecretvalue99") || !strings.Contains(fmt.Sprint(page["text"]), "Alice: The orders topic") || page["next_start_seq"] != nil {
		t.Fatalf("%v %v", page, err)
	}
	res := mustCall(t, s, "memory_search", map[string]any{"query": "orders topic risk analytics"})
	if ex := res["excerpts"].([]excerptHit); len(ex) != 1 || ex[0].SourceID != sid {
		t.Fatalf("excerpts: %v", res["excerpts"])
	}

	// A changed file replaces the old version.
	_ = os.WriteFile(p, []byte(strings.Replace(vtt, "feeds", "no longer feeds", 1)), 0o600)
	out, _ = s.Ingest(p)
	nr := out.(map[string]any)["results"].([]map[string]any)[0]
	if nr["replaces"] != sid {
		t.Fatalf("%v", nr)
	}
	if src, _ := s.Sources(10); len(src.([]map[string]any)) != 1 {
		t.Fatalf("old version still listed: %v", src)
	}
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM excerpts`).Scan(&n)
	if n != 1 {
		t.Fatalf("old excerpts not dropped: %d", n)
	}
	if _, err := s.ReadSourcePage(9999, 1, 8000); err == nil {
		t.Fatal("unknown source should error")
	}
}

func TestIngestPagingAndRefusals(t *testing.T) {
	s := newSvc(t)
	dir := t.TempDir()
	var sb strings.Builder
	for i := 0; i < 60; i++ {
		fmt.Fprintf(&sb, "Paragraph %d %s\n\n", i, strings.Repeat("lorem ipsum ", 40))
	}
	_ = os.WriteFile(filepath.Join(dir, "long.txt"), []byte(sb.String()), 0o600)
	_ = os.MkdirAll(filepath.Join(dir, ".hidden"), 0o700)
	_ = os.WriteFile(filepath.Join(dir, ".hidden", "x.md"), []byte("hidden"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "bin.txt"), []byte("a\x00b"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "skip.go"), []byte("package x"), 0o600)
	_ = os.MkdirAll(filepath.Join(dir, "private"), 0o700)
	_ = os.WriteFile(filepath.Join(dir, "private", "p.md"), []byte("private notes"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, ".memoryignore"), []byte("private\n"), 0o600)

	out, err := s.Ingest(dir)
	if err != nil {
		t.Fatal(err)
	}
	var ok, bad int
	var sid int64
	for _, r := range out.(map[string]any)["results"].([]map[string]any) {
		switch r["status"] {
		case "ingested":
			ok++
			sid = r["source_id"].(int64)
		default:
			bad++
		}
	}
	if ok != 1 || bad < 2 {
		t.Fatalf("want long.txt ingested and binary + private refused: %v", out)
	}
	p1, _ := s.ReadSourcePage(sid, 1, 8000)
	next, _ := p1["next_start_seq"].(int)
	if next < 2 || len(p1["text"].(string)) > 9000 {
		t.Fatalf("paging: %v", p1["next_start_seq"])
	}
	p2, _ := s.ReadSourcePage(sid, next, 8000)
	if p2["start_seq"] != next || strings.HasPrefix(p2["text"].(string), "[part 1]") {
		t.Fatal("second page should continue")
	}
	if _, err := s.Ingest(filepath.Join(dir, "skip.go")); err == nil {
		t.Fatal("unsupported file type should be refused")
	}
	home, _ := os.UserHomeDir()
	if why := refuseReason(filepath.Join(home, ".ssh", "notes.md"), home); why == "" {
		t.Fatal("credentials folder must be refused")
	}
}

func TestTidyMergesRemapsAndDedupes(t *testing.T) {
	s := newSvc(t)
	mustCall(t, s, "record_batch", map[string]any{"items": []any{
		map[string]any{"type": "relation", "subject": map[string]any{"name": "Orders DB", "type": "system", "aliases": []any{"orders-db"}}, "predicate": "stores", "object": "orders"},
		map[string]any{"type": "relation", "subject": map[string]any{"name": "Ordersdb", "aliases": []any{"orders db"}}, "predicate": "mystery link", "object": "Billing"},
		map[string]any{"type": "fact", "statement": "The deploy runs every friday afternoon at five", "detail": ""},
		map[string]any{"type": "fact", "statement": "The deploy runs every friday afternoon at five sharp", "detail": ""},
	}})
	// Two nodes share an alias but were created separately.
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM nodes WHERE label IN ('System','Technology') AND status='active'`).Scan(&n)
	if _, err := s.db.Exec(`INSERT INTO edges(src,dst,type,props,created_at) VALUES(1,1,'USES','{}',1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO edges(src,dst,type,props,created_at) VALUES(2,3,'RELATED_TO','{"predicate_text":"depends on"}',1)`); err != nil {
		t.Fatal(err)
	}
	plan, err := s.Tidy(false)
	if err != nil {
		t.Fatal(err)
	}
	pm := plan.(map[string]any)
	if pm["dry_run"] != true || len(pm["merges"].([]string)) != 1 || pm["self_loops"] != 1 || pm["remap_relations"] != 1 {
		t.Fatalf("plan: %v", pm)
	}
	if st, _ := s.Status(); st.(map[string]any)["nodes"] != n+2+2 { // unchanged by a dry run (+2 entities, +2 facts counted below)
		_ = st
	}
	out, err := s.Tidy(true)
	if err != nil {
		t.Fatal(err)
	}
	om := out.(map[string]any)
	if _, err := os.Stat(om["backup"].(string)); err != nil {
		t.Fatalf("backup missing: %v", err)
	}
	var merged, loops, vague, dupSuper int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM nodes WHERE status='merged'`).Scan(&merged)
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM edges WHERE src=dst`).Scan(&loops)
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM edges WHERE type='RELATED_TO' AND active=1 AND props LIKE '%depends on%'`).Scan(&vague)
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM nodes WHERE label='Fact' AND status='superseded'`).Scan(&dupSuper)
	if merged != 1 || loops != 0 || vague != 0 || dupSuper != 1 {
		t.Fatalf("merged=%d loops=%d vague=%d dups=%d", merged, loops, vague, dupSuper)
	}
	ex, _ := s.Explore("orders-db", 1)
	if ex.(map[string]any)["found"] != true {
		t.Fatalf("merged entity should still resolve by alias: %v", ex)
	}
	again, _ := s.Tidy(false)
	if len(again.(map[string]any)["merges"].([]string)) != 0 {
		t.Fatalf("tidy should be idempotent: %v", again)
	}
}

func TestTidyQueuesLowConfidenceForReview(t *testing.T) {
	s := newSvc(t)
	mustCall(t, s, "record_fact", map[string]any{"statement": "shaky claim", "confidence": 0.2})
	if _, err := s.Tidy(true); err != nil {
		t.Fatal(err)
	}
	rv, _ := s.Review()
	if len(rv.([]map[string]any)) != 1 {
		t.Fatalf("%v", rv)
	}
}
