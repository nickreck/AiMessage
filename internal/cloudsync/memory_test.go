//go:build integration

package cloudsync

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/cloud/wire"
	"github.com/nickreck/guild/internal/memory"
)

const appProject = "github.com/acme/app"

func TestMemoryBodyKeys(t *testing.T) {
	b := newMemoryBody(memory.Record{Label: "Decision", Key: "k", Name: "n", Summary: "s", Aliases: []string{"a"},
		Props: map[string]any{"x": 1.0}, Status: "active", Confidence: 0.9, CreatedAt: at, UpdatedAt: at}, "alice")
	wantKeys(t, "memory", keysOf(t, b), "label", "key", "name", "summary", "aliases", "props", "status", "confidence",
		"created_at", "updated_at", "login")
	if raw, _ := json.Marshal(newMemoryBody(memory.Record{Label: "Fact", Key: "k"}, "")); !strings.Contains(string(raw), `"aliases":[]`) ||
		!strings.Contains(string(raw), `"props":{}`) {
		t.Errorf("empty lists and maps must not be null: %s", raw)
	}
}

func TestMemoryRecordIDIsTheHashOfLabelAndKey(t *testing.T) {
	sum := sha256.Sum256([]byte("Decision|abc"))
	if got := MemoryRecordID("Decision", "abc"); got != hex.EncodeToString(sum[:]) {
		t.Fatalf("id %s", got)
	}
}

// memMac is a Mac whose agent syncs the project memory of its repos.
type memMac struct {
	*mac
	mem *memory.Service
}

func (w *world) newMemoryMac(login string) *memMac {
	t := w.t
	t.Helper()
	t.Setenv("GUILD_EMBEDDER", "hash")
	forgetProjects(t)
	m := w.newMac(login)
	mem, err := memory.Open(filepath.Join(t.TempDir(), "memory.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mem.Close() })
	m.Agent.o.Memory = mem
	return &memMac{mac: m, mem: mem}
}

// decide records a decision of acme/app in m's memory and returns its record and its local id.
func (m *memMac) decide(title, rationale string) (memory.Record, int64) {
	m.t.Helper()
	out, err := m.mem.Record("record_decision", map[string]any{"title": title, "rationale": rationale, "scope": "project",
		"project_key": appProject})
	if err != nil {
		m.t.Fatal(err)
	}
	id, _ := out.(map[string]any)["id"].(int64)
	if id == 0 {
		m.t.Fatalf("not saved: %v", out)
	}
	return m.record(title), id
}

// record is the record of acme/app named name in m's memory.
func (m *memMac) record(name string) memory.Record {
	m.t.Helper()
	recs, err := m.mem.ProjectRecords(appProject)
	if err != nil {
		m.t.Fatal(err)
	}
	for _, r := range recs {
		if r.Name == name {
			return r
		}
	}
	m.t.Fatalf("no record %q in %+v", name, recs)
	return memory.Record{}
}

// mirrored waits until m's mirror has the memory record id at version.
func (m *memMac) mirrored(id string, version int64) {
	m.t.Helper()
	waitUntil(m.t, "the memory record reaches the mirror", func() bool {
		r, ok, err := m.st.GetCloudRecord(appSlug, wire.KindMemory, id)
		return err == nil && ok && r.Version == version
	})
}

// lastSeq is the newest seq the cloud gave a record of acme/app.
func (w *world) lastSeq(m *mac) int64 {
	var seq int64
	for _, r := range w.cloud.Records(m.token(), appSlug) {
		seq = max(seq, r.Seq)
	}
	return seq
}

func memoryBodyOf(t *testing.T, r wire.Record) MemoryBody {
	t.Helper()
	var b MemoryBody
	if err := json.Unmarshal(r.Body, &b); err != nil {
		t.Fatalf("%s: %v", r.Body, err)
	}
	return b
}

func TestMemoryPushesOnlyTheReposProjectRecords(t *testing.T) {
	w := newWorld(t)
	a := w.newMemoryMac("alice")
	ours, _ := a.decide("Use SQLite", "one file; key AKIAIOSFODNN7EXAMPLE")
	if _, err := a.mem.Record("record_fact", map[string]any{"name": "Global fact", "summary": "everyone's", "scope": "global"}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.mem.Record("record_decision", map[string]any{"title": "Site decision", "scope": "project", "project_key": "github.com/acme/site"}); err != nil {
		t.Fatal(err)
	}
	a.sync()
	var mem []wire.Record
	for _, r := range w.cloud.Records(a.token(), appSlug) {
		if r.Kind == wire.KindMemory {
			mem = append(mem, r)
		}
	}
	if len(mem) != 1 {
		t.Fatalf("memory records %+v; want acme/app's one", mem)
	}
	r := mem[0]
	b := memoryBodyOf(t, r)
	if r.ID != MemoryRecordID(ours.Label, ours.Key) || b.Name != "Use SQLite" || b.Login != "alice" || b.Label != "Decision" {
		t.Errorf("record %s: %+v", r.ID, b)
	}
	if r.Version != ours.UpdatedAt.UnixNano() {
		t.Errorf("version %d; want its updated_at, %d", r.Version, ours.UpdatedAt.UnixNano())
	}
	if strings.Contains(string(r.Body), "AKIAIOSFODNN7EXAMPLE") {
		t.Errorf("a secret went up: %s", r.Body)
	}
	if recs := w.cloud.Records(a.token(), siteSlug); len(recs) != 0 {
		t.Errorf("a repo with sync off pushed %+v", recs)
	}
}

func TestMemoryOfAnIgnoredRepoStaysHome(t *testing.T) {
	w := newWorld(t)
	a := w.newMemoryMac("alice")
	if err := os.WriteFile(filepath.Join(a.app, ".memoryignore"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	insertProjectRecord(t, a.mem, "Secret plan")
	a.sync()
	for _, r := range w.cloud.Records(a.token(), appSlug) {
		if r.Kind == wire.KindMemory {
			t.Fatalf("an ignored repo's memory went up: %+v", r)
		}
	}
}

// forgetProjects drops the projects memory resolved before the test (they are kept process-wide
// for 30 seconds), and again after it.
func forgetProjects(t *testing.T) {
	memory.ForgetResolvedProjects()
	t.Cleanup(memory.ForgetResolvedProjects)
}

// insertProjectRecord keeps a record of acme/app in mem, as one made before the repo's memory rules
// changed would be.
func insertProjectRecord(t *testing.T, mem *memory.Service, name string) memory.Record {
	t.Helper()
	rec := memory.Record{Label: "Decision", Key: strings.ToLower(name), Name: name, Status: "active", Confidence: 0.9,
		CreatedAt: time.Unix(1_700_000_000, 0).UTC(), UpdatedAt: time.Unix(1_700_000_000, 0).UTC()}
	if _, err := mem.ImportRecord(appProject, rec); err != nil {
		t.Fatal(err)
	}
	return rec
}

func TestMemoryOfTeammatesIsImportedAndNotPushedBack(t *testing.T) {
	w := newWorld(t)
	a, b := w.newMemoryMac("alice"), w.newMemoryMac("bob")
	rec, _ := a.decide("Use SQLite", "one file")
	id := MemoryRecordID(rec.Label, rec.Key)
	a.sync()
	b.sync()
	b.mirrored(id, rec.UpdatedAt.UnixNano())
	b.sync()
	got := b.record("Use SQLite")
	if got.Props[originLogin] != "alice" || got.Summary != "one file" || !got.UpdatedAt.Equal(rec.UpdatedAt) || !got.CreatedAt.Equal(rec.CreatedAt) {
		t.Fatalf("bob's copy %+v", got)
	}
	seq := w.lastSeq(a.mac)
	b.sync()
	if after := w.lastSeq(a.mac); after != seq {
		t.Fatalf("bob pushed alice's record back: seq %d then %d", seq, after)
	}
	cloud, _ := w.cloudRecord(a.mac, wire.KindMemory, id)
	if cloud.Login != "alice" || memoryBodyOf(t, cloud).Login != "alice" {
		t.Errorf("the cloud's copy %+v", cloud)
	}
	// Alice's own record coming back changes nothing of hers.
	a.mirrored(id, rec.UpdatedAt.UnixNano())
	a.sync()
	if mine := a.record("Use SQLite"); mine.Props[originLogin] != nil {
		t.Errorf("alice's own record got an origin: %+v", mine)
	}
	if after := w.lastSeq(a.mac); after != seq {
		t.Fatalf("alice pushed her own record again: seq %d then %d", seq, after)
	}
}

// Two Macs that edit the same record settle on the copy edited last, whichever pushes first, and
// then stop writing.
func TestMemoryEditsConvergeOnTheNewerCopy(t *testing.T) {
	w := newWorld(t)
	a, b := w.newMemoryMac("alice"), w.newMemoryMac("bob")
	base, storeID := a.decide("Store", "undecided")
	id := MemoryRecordID(base.Label, base.Key)
	a.sync()
	b.sync()
	b.mirrored(id, base.UpdatedAt.UnixNano())
	b.sync()

	// Bob's edit is the later one, but alice pushes hers after it.
	bobs := b.record("Store")
	bobs.Summary, bobs.UpdatedAt = "Postgres", base.UpdatedAt.Add(20*time.Second)
	alices := base
	alices.Summary, alices.UpdatedAt = "SQLite", base.UpdatedAt.Add(10*time.Second)
	if _, err := b.mem.ImportRecord(appProject, bobs); err != nil {
		t.Fatal(err)
	}
	if _, err := a.mem.ImportRecord(appProject, alices); err != nil {
		t.Fatal(err)
	}
	b.sync()
	a.sync() // a lower version: the cloud keeps bob's
	if r, _ := w.cloudRecord(a.mac, wire.KindMemory, id); memoryBodyOf(t, r).Summary != "Postgres" {
		t.Fatalf("the cloud kept %s", r.Body)
	}
	a.mirrored(id, bobs.UpdatedAt.UnixNano())
	b.mirrored(id, bobs.UpdatedAt.UnixNano())
	a.sync()
	b.sync()
	// Bob's copy kept alice as its author, so hers is still her own.
	if got := a.record("Store"); got.Summary != "Postgres" || got.Props[originLogin] != nil {
		t.Fatalf("alice kept %+v; the newer copy is bob's", got)
	}
	settled := w.lastSeq(a.mac)
	a.sync()
	b.sync()
	if after := w.lastSeq(a.mac); after != settled {
		t.Fatalf("the Macs keep writing: seq %d then %d", settled, after)
	}

	// Alice supersedes it and flags its successor: status changes are edits, and bob takes them.
	_, v2ID := a.decide("Store v2", "SQLite again")
	if _, err := a.mem.Call("supersede", map[string]any{"old_id": storeID, "new_id": v2ID}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := a.mem.Call("flag_incorrect", map[string]any{"node_id": v2ID}, false); err != nil {
		t.Fatal(err)
	}
	superseded, flagged := a.record("Store"), a.record("Store v2")
	a.sync()
	b.mirrored(id, superseded.UpdatedAt.UnixNano())
	b.mirrored(MemoryRecordID(flagged.Label, flagged.Key), flagged.UpdatedAt.UnixNano())
	b.sync()
	if got := b.record("Store"); got.Status != "superseded" {
		t.Errorf("bob's copy is %s", got.Status)
	}
	if got := b.record("Store v2"); got.Status != "flagged" || got.Confidence > 0.2 {
		t.Errorf("bob's flagged copy %+v", got)
	}
	settled = w.lastSeq(a.mac)
	a.sync()
	b.sync()
	a.sync()
	if after := w.lastSeq(a.mac); after != settled {
		t.Fatalf("the Macs keep writing after the supersede: seq %d then %d", settled, after)
	}
}

func TestMemoryImportNeverDeletesAndSkipsAnIgnoredRepo(t *testing.T) {
	w := newWorld(t)
	a, b := w.newMemoryMac("alice"), w.newMemoryMac("bob")
	rec, _ := a.decide("Use SQLite", "one file")
	id := MemoryRecordID(rec.Label, rec.Key)
	a.sync()

	// Bob's Mac keeps acme/app out of memory: nothing is imported...
	ignore := filepath.Join(b.app, ".memoryignore")
	if err := os.WriteFile(ignore, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	b.sync()
	b.mirrored(id, rec.UpdatedAt.UnixNano())
	b.sync()
	if recs, _ := b.mem.ProjectRecords(appProject); len(recs) != 0 {
		t.Fatalf("an ignored repo imported %+v", recs)
	}
	// ...until it is let back in, when what came meanwhile is imported.
	if err := os.Remove(ignore); err != nil {
		t.Fatal(err)
	}
	memory.ForgetResolvedProjects()
	b.sync()
	b.record("Use SQLite")

	// Alice's repo goes out of memory: her record is deleted from the cloud, never from bob's Mac.
	if err := os.WriteFile(filepath.Join(a.app, ".memoryignore"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	memory.ForgetResolvedProjects()
	a.sync()
	waitUntil(t, "bob mirrors the deletion", func() bool {
		r, ok, _ := b.st.GetCloudRecord(appSlug, wire.KindMemory, id)
		return ok && r.Deleted
	})
	b.sync()
	b.record("Use SQLite")
}
