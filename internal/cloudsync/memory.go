package cloudsync

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"maps"
	"time"

	"github.com/nickreck/guild/internal/cloud/wire"
	"github.com/nickreck/guild/internal/memory"
	"github.com/nickreck/guild/internal/store"
)

// Memory is the memory a synced repo's project records are kept in (*memory.Service).
type Memory interface {
	// ProjectRecords lists the records of a project, by its project key.
	ProjectRecords(project string) ([]memory.Record, error)
	// ImportRecord keeps a record of the project from elsewhere, unless the one kept is newer.
	ImportRecord(project string, r memory.Record) (memory.ImportResult, error)
}

// MemoryBody is the body of a memory record: one project memory record of the repo, its record id
// MemoryRecordID(label, key). Every machine of the repo writes the same record, the copy edited
// last winning: its version is its updated_at.
type MemoryBody struct {
	Label      string         `json:"label"`
	Key        string         `json:"key"`
	Name       string         `json:"name"`
	Summary    string         `json:"summary"`
	Aliases    []string       `json:"aliases"`
	Props      map[string]any `json:"props"`
	Status     string         `json:"status"`
	Confidence float64        `json:"confidence"`
	CreatedAt  time.Time      `json:"created_at"`
	UpdatedAt  time.Time      `json:"updated_at"`
	// Login is the GitHub account that recorded it.
	Login string `json:"login"`
}

// originLogin is the prop an imported record keeps its author's login in.
const originLogin = "origin_login"

// MemoryRecordID is the record id of a memory record: the hex sha256 of "label|key".
func MemoryRecordID(label, key string) string {
	sum := sha256.Sum256([]byte(label + "|" + key))
	return hex.EncodeToString(sum[:])
}

// memoryProject is the project key the repo's memory is kept under.
func memoryProject(r Repo) string { return "github.com/" + r.Slug }

// memoryShared reports whether the repo's memory syncs: there is a memory, and neither
// .memoryignore nor projects.toml (or a rule shared for the repo) keeps the repo out of it.
func (a *Agent) memoryShared(r Repo) bool {
	return a.o.Memory != nil && !memory.ResolveProject(r.Path).Ignored
}

// newMemoryBody makes the body of a record. A record imported from a teammate keeps their login.
func newMemoryBody(rec memory.Record, login string) MemoryBody {
	props := maps.Clone(rec.Props)
	if props == nil {
		props = map[string]any{}
	}
	if origin, ok := props[originLogin].(string); ok {
		login = origin
	}
	delete(props, originLogin)
	aliases := rec.Aliases
	if aliases == nil {
		aliases = []string{}
	}
	return MemoryBody{Label: rec.Label, Key: rec.Key, Name: rec.Name, Summary: rec.Summary, Aliases: aliases, Props: props,
		Status: rec.Status, Confidence: rec.Confidence, CreatedAt: rec.CreatedAt.UTC(), UpdatedAt: rec.UpdatedAt.UTC(), Login: login}
}

// record is the memory record a body stands for. A teammate's keeps its author in its props; one
// of the account signed in here (from another of its Macs, or this one's own coming back) needs
// none.
func (b MemoryBody) record(login string) memory.Record {
	props := maps.Clone(b.Props)
	if props == nil {
		props = map[string]any{}
	}
	if b.Login != login {
		props[originLogin] = b.Login
	}
	return memory.Record{Label: b.Label, Key: b.Key, Name: b.Name, Summary: b.Summary, Aliases: b.Aliases, Props: props,
		Status: b.Status, Confidence: b.Confidence, CreatedAt: b.CreatedAt.Truncate(time.Second), UpdatedAt: b.UpdatedAt.Truncate(time.Second)}
}

// memorySnapshots are the repo's project memory records, each at its updated_at as its version.
// Global memory, other projects' and a repo kept out of memory are never among them.
func (a *Agent) memorySnapshots(r Repo) ([]Snapshot, error) {
	if !a.memoryShared(r) {
		return nil, nil
	}
	recs, err := a.o.Memory.ProjectRecords(memoryProject(r))
	if err != nil {
		return nil, err
	}
	login, _, err := a.o.Store.KVGet(loginKey)
	if err != nil {
		return nil, err
	}
	out := make([]Snapshot, 0, len(recs))
	for _, rec := range recs {
		out = append(out, Snapshot{Kind: wire.KindMemory, ID: MemoryRecordID(rec.Label, rec.Key), Body: newMemoryBody(rec, login),
			Version: rec.UpdatedAt.UnixNano()})
	}
	return out, nil
}

// importMemory takes the memory records the repo's mirror got since the last import into this
// Mac's memory, unless the copy kept here is newer. A record kept as it came is noted as pushed,
// so it is not pushed back. A record this Mac's copy is newer than is left for the next push to
// send over it. Nothing kept is ever deleted, and a repo kept out of memory imports nothing.
func (a *Agent) importMemory(r Repo) error {
	if !a.memoryShared(r) {
		return nil
	}
	after, err := a.o.Store.CloudImported(r.Slug)
	if err != nil {
		return err
	}
	recs, err := a.o.Store.CloudRecordsAfter(r.Slug, wire.KindMemory, after)
	if err != nil {
		return err
	}
	login, _, err := a.o.Store.KVGet(loginKey)
	if err != nil {
		return err
	}
	sc := a.scrubberFor(r)
	for _, rec := range recs {
		var b MemoryBody
		if err := json.Unmarshal(rec.Body, &b); err != nil || b.Label == "" || b.Key == "" || rec.ID != MemoryRecordID(b.Label, b.Key) {
			slog.Warn("cloud memory record is not one; skipped", "repo", r.Slug, "id", rec.ID, "err", err)
		} else if err := a.importMemoryRecord(r, sc, rec, b.record(login), login); err != nil {
			return err
		}
		if err := a.o.Store.SetCloudImported(r.Slug, rec.Seq); err != nil {
			return err
		}
	}
	return nil
}

// importMemoryRecord imports one record, and notes it as pushed when this Mac keeps it as it came:
// with the hash of the body this Mac would push of it, at the version the cloud holds.
func (a *Agent) importMemoryRecord(r Repo, sc scrubber, rec store.CloudRecord, in memory.Record, login string) error {
	got, err := a.o.Memory.ImportRecord(memoryProject(r), in)
	if err != nil || got == memory.KeptNewer {
		return err
	}
	_, hash, err := sc.clean(newMemoryBody(in, login))
	if err != nil {
		return err
	}
	return a.o.Store.SetCloudPushed(r.Slug, store.CloudPushed{Kind: wire.KindMemory, ID: rec.ID, Version: rec.Version, Hash: hash})
}
