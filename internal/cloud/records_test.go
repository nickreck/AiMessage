//go:build integration

package cloud

import (
	"bytes"
	"fmt"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/nickreck/guild/cloudapi/wire"
)

func TestPutRecord(t *testing.T) {
	e := newEnv(t)
	e.bind(alice, "m1", repo)
	rec := e.mustPut(alice, "m1", wire.KindWork, "w1", 10, `{"title":"Fix"}`)
	want := wire.Record{Kind: wire.KindWork, ID: "w1", MachineID: "m1", Login: "Alice", Version: 10, Seq: 1,
		UpdatedAt: e.clock.Now()}
	if string(rec.Body) != `{"title":"Fix"}` {
		t.Fatalf("body %s", rec.Body)
	}
	rec.Body = nil
	if !reflect.DeepEqual(rec, want) {
		t.Fatalf("stored %+v, want %+v", rec, want)
	}
	// The owner writes it again.
	e.clock.Add(time.Second)
	if rec := e.mustPut(alice, "m1", wire.KindWork, "w1", 11, `{"title":"Fixed"}`); rec.Seq != 2 || rec.Version != 11 ||
		!rec.UpdatedAt.Equal(e.clock.Now()) {
		t.Fatalf("rewrite: %+v", rec)
	}
	// A chat id holds a slash.
	if rec := e.mustPut(alice, "m1", wire.KindChat, "s1/0", 1, `{"text":"hi"}`); rec.ID != "s1/0" {
		t.Fatalf("chat record id %q", rec.ID)
	}
	// A deletion keeps no body.
	var del wire.Record
	e.do(http.MethodPut, recordPath(repo, wire.KindWork, "w1"), alice,
		wire.RecordPut{MachineID: "m1", Version: 12, Deleted: true, Body: []byte(`{"title":"secret"}`)}).
		ok(t, http.StatusOK, &del)
	if !del.Deleted || string(del.Body) != "null" {
		t.Fatalf("deletion: %+v", del)
	}
}

func TestOwnedKindsBelongToTheFirstWriter(t *testing.T) {
	e := newEnv(t)
	e.bind(alice, "m1", repo)
	e.bind(alice, "m1b", repo)
	e.bind(bob, "m2", repo)
	for _, kind := range []string{wire.KindWork, wire.KindSession, wire.KindChat, wire.KindTodo} {
		t.Run(kind, func(t *testing.T) {
			e.mustPut(alice, "m1", kind, "x", 1, `{"v":1}`)
			e.put(bob, "m2", kind, "x", 2, `{"v":2}`).refused(t, http.StatusConflict, wire.CodeNotOwner)
			// Even the same account's other machine is refused.
			e.put(alice, "m1b", kind, "x", 3, `{"v":3}`).refused(t, http.StatusConflict, wire.CodeNotOwner)
			var page wire.RecordPage
			e.do(http.MethodGet, "/v1/repos/"+repo+"/records", alice, nil).ok(t, http.StatusOK, &page)
			for _, r := range page.Records {
				if r.Kind == kind && (r.MachineID != "m1" || string(r.Body) != `{"v":1}`) {
					t.Fatalf("a refused write changed the record: %+v", r)
				}
			}
		})
	}
}

func TestStaleVersionIsANoOp(t *testing.T) {
	e := newEnv(t)
	e.bind(alice, "m1", repo)
	stored := e.mustPut(alice, "m1", wire.KindTodo, "t1", 5, `{"title":"new"}`)
	e.clock.Add(time.Second)
	for _, v := range []int64{4, 5} {
		got := e.mustPut(alice, "m1", wire.KindTodo, "t1", v, `{"title":"old"}`)
		if got.Seq != stored.Seq || got.Version != 5 || string(got.Body) != `{"title":"new"}` || !got.UpdatedAt.Equal(stored.UpdatedAt) {
			t.Fatalf("version %d: %+v, want the stored record", v, got)
		}
	}
	if next := e.mustPut(alice, "m1", wire.KindTodo, "t2", 1, `{}`); next.Seq != 2 {
		t.Fatalf("seq %d after no-ops, want 2: a no-op took a seq", next.Seq)
	}
}

func TestSharedKindsKeepTheHighestVersion(t *testing.T) {
	e := newEnv(t)
	e.bind(alice, "m1", repo)
	e.bind(bob, "m2", repo)
	for _, kind := range []string{wire.KindMemory, wire.KindRepoSettings} {
		t.Run(kind, func(t *testing.T) {
			e.mustPut(alice, "m1", kind, "settings", 10, `{"by":"alice"}`)
			won := e.mustPut(bob, "m2", kind, "settings", 20, `{"by":"bob"}`)
			if won.MachineID != "m2" || won.Login != "bob" || string(won.Body) != `{"by":"bob"}` {
				t.Fatalf("higher version from another machine: %+v", won)
			}
			lost := e.mustPut(alice, "m1", kind, "settings", 15, `{"by":"alice again"}`)
			if lost.Seq != won.Seq || lost.Login != "bob" || lost.Version != 20 {
				t.Fatalf("lower version: %+v, want bob's version 20", lost)
			}
		})
	}
}

func TestSeqCountsPerRepo(t *testing.T) {
	e := newEnv(t)
	e.bind(alice, "m1", repo)
	for i := 1; i <= 3; i++ {
		if rec := e.mustPut(alice, "m1", wire.KindTodo, fmt.Sprint("t", i), 1, `{}`); rec.Seq != int64(i) {
			t.Fatalf("write %d got seq %d", i, rec.Seq)
		}
	}
	var other wire.Record
	e.do(http.MethodPut, recordPath("acme/other", wire.KindTodo, "t1"), alice, wire.RecordPut{MachineID: "m1", Version: 1, Body: []byte(`{}`)}).
		ok(t, http.StatusOK, &other)
	if other.Seq != 1 {
		t.Fatalf("first write in another repo got seq %d", other.Seq)
	}
	var page wire.RecordPage
	e.do(http.MethodGet, "/v1/repos/acme/other/records", alice, nil).ok(t, http.StatusOK, &page)
	if len(page.Records) != 1 {
		t.Fatalf("acme/other has %d records: repos are mixed", len(page.Records))
	}
}

func TestRecordPaging(t *testing.T) {
	e := newEnv(t)
	e.bind(alice, "m1", repo)
	for i := 1; i <= 5; i++ {
		e.mustPut(alice, "m1", wire.KindTodo, fmt.Sprint("t", i), 1, `{}`)
	}
	page := func(query string) (seqs []int64, next int64) {
		t.Helper()
		var p wire.RecordPage
		e.do(http.MethodGet, "/v1/repos/"+repo+"/records"+query, carol, nil).ok(t, http.StatusOK, &p)
		for _, r := range p.Records {
			seqs = append(seqs, r.Seq)
		}
		return seqs, p.Next
	}
	for _, tc := range []struct {
		query string
		want  string
		next  int64
	}{
		{"", "[1 2 3 4 5]", 5},
		{"?limit=2", "[1 2]", 2},
		{"?after=2&limit=2", "[3 4]", 4},
		{"?after=4&limit=2", "[5]", 5},
		{"?after=5", "[]", 5},
		{"?after=99", "[]", 99},
	} {
		seqs, next := page(tc.query)
		if fmt.Sprint(seqs) != tc.want || next != tc.next {
			t.Errorf("%s: %v next %d, want %s next %d", tc.query, seqs, next, tc.want, tc.next)
		}
	}
	for _, q := range []string{"?limit=0", "?limit=501", "?limit=x", "?after=-1", "?after=x"} {
		e.do(http.MethodGet, "/v1/repos/"+repo+"/records"+q, alice, nil).refused(t, http.StatusBadRequest, wire.CodeBadRequest)
	}
	r := e.do(http.MethodGet, "/v1/repos/acme/other/records", alice, nil)
	if r.status != http.StatusOK || string(r.body) != `{"records":[],"next":0}`+"\n" {
		t.Fatalf("empty repo: %d %s", r.status, r.body)
	}
}

func TestDefaultPageIs200(t *testing.T) {
	e := newEnv(t)
	e.bind(alice, "m1", repo)
	for i := range wire.DefaultRecordPage + 1 {
		e.mustPut(alice, "m1", wire.KindTodo, fmt.Sprint("t", i), 1, `{}`)
	}
	var p wire.RecordPage
	e.do(http.MethodGet, "/v1/repos/"+repo+"/records", alice, nil).ok(t, http.StatusOK, &p)
	if len(p.Records) != wire.DefaultRecordPage || p.Next != wire.DefaultRecordPage {
		t.Fatalf("%d records next %d, want %d", len(p.Records), p.Next, wire.DefaultRecordPage)
	}
}

func TestBodyOverOneMiBIs413(t *testing.T) {
	e := newEnv(t)
	e.bind(alice, "m1", repo)
	big := append([]byte(`{"machine_id":"m1","version":1,"body":{"x":"`), bytes.Repeat([]byte("x"), wire.MaxBody)...)
	big = append(big, `"}}`...)
	e.do(http.MethodPut, recordPath(repo, wire.KindWork, "w1"), alice, big).refused(t, http.StatusRequestEntityTooLarge, wire.CodeTooLarge)
	e.send(alice, wire.CommandPost{Kind: wire.KindWork, ID: "w1", Action: wire.ActionWorkMessage,
		Args: append(append([]byte(`{"text":"`), bytes.Repeat([]byte("x"), wire.MaxBody)...), `"}`...), IdemKey: "k"}).
		refused(t, http.StatusRequestEntityTooLarge, wire.CodeTooLarge)
	// Just under the limit is fine.
	fits := append([]byte(`{"machine_id":"m1","version":1,"body":{"x":"`), bytes.Repeat([]byte("x"), wire.MaxBody-60)...)
	fits = append(fits, `"}}`...)
	e.do(http.MethodPut, recordPath(repo, wire.KindWork, "w1"), alice, fits).ok(t, http.StatusOK, nil)
}

func TestBadRecordWrites(t *testing.T) {
	e := newEnv(t)
	e.bind(alice, "m1", repo)
	e.bind(bob, "m2", repo)
	put := func(kind, id string, p wire.RecordPut) response {
		return e.do(http.MethodPut, recordPath(repo, kind, id), alice, p)
	}
	put("bug", "b1", wire.RecordPut{MachineID: "m1", Version: 1, Body: []byte(`{}`)}).refused(t, http.StatusBadRequest, wire.CodeBadRequest)
	put(wire.KindWork, "w1", wire.RecordPut{MachineID: "m1", Body: []byte(`{}`)}).refused(t, http.StatusBadRequest, wire.CodeBadRequest)
	put(wire.KindWork, "w1", wire.RecordPut{MachineID: "m1", Version: 1}).refused(t, http.StatusBadRequest, wire.CodeBadRequest)
	put(wire.KindWork, "w1", wire.RecordPut{MachineID: "m1", Version: 1, Body: []byte(`[1]`)}).refused(t, http.StatusBadRequest, wire.CodeBadRequest)
	put(wire.KindWork, "w%01", wire.RecordPut{MachineID: "m1", Version: 1, Body: []byte(`{}`)}).refused(t, http.StatusBadRequest, wire.CodeBadRequest)
	// The machine must be one of the caller's.
	put(wire.KindWork, "w1", wire.RecordPut{MachineID: "m2", Version: 1, Body: []byte(`{}`)}).refused(t, http.StatusForbidden, wire.CodeMachine)
	put(wire.KindWork, "w1", wire.RecordPut{MachineID: "nobody", Version: 1, Body: []byte(`{}`)}).refused(t, http.StatusForbidden, wire.CodeMachine)
	for _, trailing := range []string{`{}`, `}`, `x`} {
		e.do(http.MethodPut, recordPath(repo, wire.KindWork, "w1"), alice, []byte(`{"machine_id":"m1","version":1,"body":{}}`+trailing)).
			refused(t, http.StatusBadRequest, wire.CodeBadRequest)
	}
}

func TestRecordsOutliveARestart(t *testing.T) {
	e := newEnv(t)
	e.bind(alice, "m1", repo)
	e.mustPut(alice, "m1", wire.KindTodo, "t1", 1, `{"title":"kept"}`)
	st, err := openStore(e.dbPath) // a second process on the same file, as after a restart
	if err != nil {
		t.Fatal(err)
	}
	defer st.close()
	recs, err := st.recordsAfter(t.Context(), repo, 0, 10)
	if err != nil || len(recs) != 1 || string(recs[0].Body) != `{"title":"kept"}` {
		t.Fatalf("reopened store: %+v, %v", recs, err)
	}
	var version int
	if err := st.db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil || version != len(schema) {
		t.Fatalf("user_version %d, %v; want %d", version, err, len(schema))
	}
}
