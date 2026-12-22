package memory

import (
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"time"
)

// Record is one project memory record as cloud sync exchanges it: what identifies it in its
// project (label and key) and what it says, without its local id, vector or links.
type Record struct {
	Label      string
	Key        string
	Name       string
	Summary    string
	Aliases    []string
	Props      map[string]any
	Status     string
	Confidence float64
	// CreatedAt and UpdatedAt are kept to the second, as the database keeps them. UpdatedAt moves on
	// every change, a change of status too, so the newer of two copies is the later edit.
	CreatedAt time.Time
	UpdatedAt time.Time
}

// setStatus changes a record's status. It is an edit like any other, so it moves updated_at on (by
// a second at least, the database's precision), and a copy of the record elsewhere takes it.
func setStatus(q dbq, id int64, status string) error {
	_, err := q.Exec(`UPDATE nodes SET status=?, updated_at=MAX(?, updated_at+1) WHERE id=?`, status, time.Now().Unix(), id)
	return err
}

// aliasSep separates a record's aliases in its aliases column.
const aliasSep = "\n"

func splitAliases(s string) []string {
	out := []string{}
	for _, a := range strings.Split(s, aliasSep) {
		if a = strings.TrimSpace(a); a != "" {
			out = append(out, a)
		}
	}
	return out
}

// ProjectRecords lists the records of a project (scope project, project_key project), oldest
// first. Sources are left out: they stand for files on this Mac.
func (s *Service) ProjectRecords(project string) ([]Record, error) {
	rows, err := s.db.Query(`SELECT label, key, name, summary, aliases, props, status, confidence, created_at, updated_at
		FROM nodes WHERE scope='project' AND project_key=? AND label!='Source' ORDER BY id`, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Record{}
	for rows.Next() {
		r, err := scanRecord(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func scanRecord(sc interface{ Scan(...any) error }) (Record, error) {
	var r Record
	var aliases, props string
	var created, updated int64
	if err := sc.Scan(&r.Label, &r.Key, &r.Name, &r.Summary, &aliases, &props, &r.Status, &r.Confidence, &created, &updated); err != nil {
		return Record{}, err
	}
	r.Aliases = splitAliases(aliases)
	r.Props = map[string]any{}
	_ = json.Unmarshal([]byte(props), &r.Props) // a row's props are always an object; a broken one reads as none
	r.CreatedAt, r.UpdatedAt = time.Unix(created, 0).UTC(), time.Unix(updated, 0).UTC()
	return r, nil
}

// ImportResult is what ImportRecord did with a record.
type ImportResult int

const (
	// Imported: the record was new here, or newer than (or as new as, but other than) the one kept.
	Imported ImportResult = iota
	// AlreadyKept: the record kept is the same.
	AlreadyKept
	// KeptNewer: the record kept was edited later, so it stays as it is.
	KeptNewer
)

// ImportRecord keeps a record of a project that came from elsewhere, keyed by its label and key:
// it is added, or replaces the one kept unless that one was edited later. Of two copies edited in
// the same second, the one coming in wins, so every copy settles on the one the cloud holds.
// Nothing is ever deleted, and the record keeps its own times.
func (s *Service) ImportRecord(project string, r Record) (ImportResult, error) {
	if project == "" || r.Label == "" || r.Key == "" || r.Label == "Source" {
		return 0, errors.New("a project memory record needs a project, a label and a key, and is not a source")
	}
	r = normalRecord(r)
	s.mu.Lock()
	defer s.mu.Unlock()
	result := Imported
	err := s.tx(func(q dbq) error {
		kept, err := scanRecord(q.QueryRow(`SELECT label, key, name, summary, aliases, props, status, confidence, created_at, updated_at
			FROM nodes WHERE label=? AND key=? AND project_key=?`, r.Label, r.Key, project))
		switch {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return err
		case kept.UpdatedAt.After(r.UpdatedAt):
			result = KeptNewer
			return nil
		case reflect.DeepEqual(kept, r):
			result = AlreadyKept
			return nil
		}
		return s.putRecord(q, project, r)
	})
	if err != nil || result != Imported {
		return result, err
	}
	// The vector index refreshes the rows edited since it was built; this row keeps an older time.
	s.idxMu.Lock()
	s.idx = nil
	s.idxMu.Unlock()
	return Imported, nil
}

// normalRecord is r as the database gives it back: times to the second, no nil lists or maps, and
// props as JSON reads them (numbers as float64).
func normalRecord(r Record) Record {
	r.CreatedAt, r.UpdatedAt = time.Unix(r.CreatedAt.Unix(), 0).UTC(), time.Unix(r.UpdatedAt.Unix(), 0).UTC()
	r.Aliases = splitAliases(strings.Join(r.Aliases, aliasSep))
	raw, _ := json.Marshal(r.Props)
	r.Props = map[string]any{}
	_ = json.Unmarshal(raw, &r.Props)
	if r.Status == "" {
		r.Status = "active"
	}
	return r
}

func (s *Service) putRecord(q dbq, project string, r Record) error {
	props, _ := json.Marshal(r.Props)
	aliases := strings.Join(r.Aliases, aliasSep)
	vec, model := s.embedDoc(r.Name + "\n" + r.Summary + "\n" + aliases)
	var id int64
	err := q.QueryRow(`INSERT INTO nodes(label, key, name, summary, aliases, props, status, confidence, scope, project_key, embedding, emb_model, created_at, updated_at)
		VALUES(?,?,?,?,?,?,?,?,'project',?,?,?,?,?)
		ON CONFLICT(label, key, project_key) DO UPDATE SET
		 name=excluded.name, summary=excluded.summary, aliases=excluded.aliases, props=excluded.props,
		 status=excluded.status, confidence=excluded.confidence, scope='project',
		 embedding=excluded.embedding, emb_model=excluded.emb_model, created_at=excluded.created_at, updated_at=excluded.updated_at
		RETURNING id`,
		r.Label, r.Key, r.Name, r.Summary, aliases, string(props), r.Status, r.Confidence, project, encodeVec(vec), model,
		r.CreatedAt.Unix(), r.UpdatedAt.Unix()).Scan(&id)
	if err != nil {
		return err
	}
	return ftsPut(q, id, r.Name, r.Summary, aliases)
}
