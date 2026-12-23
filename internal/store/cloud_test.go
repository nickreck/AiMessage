//go:build integration

package store

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/cloud/wire"
)

func cloudRec(repo, kind, id string, seq int64, body string) CloudRecord {
	return CloudRecord{Repo: repo, Record: wire.Record{Kind: kind, ID: id, MachineID: "m1", Login: "alice", Version: seq * 10,
		Seq: seq, UpdatedAt: time.UnixMilli(1_700_000_000_000 + seq).UTC(), Body: json.RawMessage(body)}}
}

func TestCloudRecordsMirrorKeepsTheLatestSeq(t *testing.T) {
	s := openTest(t)
	for _, r := range []CloudRecord{
		cloudRec("acme/app", wire.KindWork, "w1", 1, `{"title":"one"}`),
		cloudRec("acme/app", wire.KindWork, "w1", 3, `{"title":"three"}`),
		cloudRec("acme/app", wire.KindWork, "w1", 2, `{"title":"two"}`), // a replay of an older write
		cloudRec("acme/app", wire.KindTodo, "t1", 4, `{"title":"todo"}`),
		cloudRec("acme/other", wire.KindWork, "w2", 1, `{"title":"other"}`),
	} {
		if err := s.PutCloudRecord(r); err != nil {
			t.Fatal(err)
		}
	}
	got, ok, err := s.GetCloudRecord("acme/app", wire.KindWork, "w1")
	if err != nil || !ok {
		t.Fatalf("get: %v %v", ok, err)
	}
	if got.Seq != 3 || string(got.Body) != `{"title":"three"}` || got.Version != 30 || got.Login != "alice" || got.MachineID != "m1" {
		t.Errorf("mirrored %+v, want the seq 3 write", got)
	}
	if !got.UpdatedAt.Equal(time.UnixMilli(1_700_000_000_003)) {
		t.Errorf("updated_at %v", got.UpdatedAt)
	}
	if _, ok, err := s.GetCloudRecord("acme/app", wire.KindWork, "nope"); ok || err != nil {
		t.Errorf("a missing record: %v %v", ok, err)
	}

	all, err := s.CloudRecords("", "")
	if err != nil || len(all) != 3 {
		t.Fatalf("all records %d %v", len(all), err)
	}
	app, _ := s.CloudRecords("acme/app", "")
	if len(app) != 2 || app[0].ID != "w1" || app[1].ID != "t1" {
		t.Errorf("acme/app in seq order: %+v", app)
	}
	work, _ := s.CloudRecords("", wire.KindWork)
	if len(work) != 2 || work[0].Repo != "acme/app" || work[1].Repo != "acme/other" {
		t.Errorf("work records: %+v", work)
	}

	del := cloudRec("acme/app", wire.KindWork, "w1", 5, "")
	del.Deleted = true
	if err := s.PutCloudRecord(del); err != nil {
		t.Fatal(err)
	}
	if app, _ := s.CloudRecords("acme/app", wire.KindWork); len(app) != 0 {
		t.Errorf("a deleted record is still listed: %+v", app)
	}
	if got, ok, _ := s.GetCloudRecord("acme/app", wire.KindWork, "w1"); !ok || !got.Deleted || string(got.Body) != "null" {
		t.Errorf("the deletion is kept as %+v", got)
	}
}

func TestCloudPushedAndCursor(t *testing.T) {
	s := openTest(t)
	if seq, err := s.CloudSeq("acme/app"); seq != 0 || err != nil {
		t.Fatalf("a new cursor is %d %v", seq, err)
	}
	for _, seq := range []int64{5, 3, 9} {
		if err := s.SetCloudSeq("acme/app", seq); err != nil {
			t.Fatal(err)
		}
	}
	if seq, _ := s.CloudSeq("acme/app"); seq != 9 {
		t.Errorf("cursor %d, want 9: it never moves back", seq)
	}

	p := CloudPushed{Kind: wire.KindWork, ID: "w1", Version: 100, Hash: "h1"}
	if err := s.SetCloudPushed("acme/app", p); err != nil {
		t.Fatal(err)
	}
	p.Version, p.Hash, p.Deleted = 200, "", true
	if err := s.SetCloudPushed("acme/app", p); err != nil {
		t.Fatal(err)
	}
	if err := s.SetCloudPushed("acme/other", CloudPushed{Kind: wire.KindTodo, ID: "t1", Version: 1, Hash: "x"}); err != nil {
		t.Fatal(err)
	}
	pushed, err := s.CloudPushedOf("acme/app")
	if err != nil || len(pushed) != 1 || pushed[0] != p {
		t.Fatalf("pushed %+v %v, want %+v", pushed, err, p)
	}

	if err := s.PutCloudRecord(cloudRec("acme/app", wire.KindWork, "w9", 1, `{}`)); err != nil {
		t.Fatal(err)
	}
	if err := s.ForgetCloudRepo("acme/app"); err != nil {
		t.Fatal(err)
	}
	if seq, _ := s.CloudSeq("acme/app"); seq != 0 {
		t.Errorf("cursor %d after forgetting", seq)
	}
	if pushed, _ := s.CloudPushedOf("acme/app"); len(pushed) != 0 {
		t.Errorf("pushed after forgetting: %+v", pushed)
	}
	if recs, _ := s.CloudRecords("acme/app", ""); len(recs) != 0 {
		t.Errorf("mirror after forgetting: %+v", recs)
	}
	if other, _ := s.CloudPushedOf("acme/other"); len(other) != 1 {
		t.Errorf("forgetting acme/app dropped acme/other: %+v", other)
	}
}

func TestCloudPushedRecordAndRepos(t *testing.T) {
	s := openTest(t)
	if repos, err := s.CloudRepos(); err != nil || len(repos) != 0 {
		t.Fatalf("repos of a new store: %v %v", repos, err)
	}
	if _, ok, err := s.GetCloudPushed("acme/app", wire.KindWork, "w1"); ok || err != nil {
		t.Fatalf("a record never pushed: %v %v", ok, err)
	}
	p := CloudPushed{Kind: wire.KindWork, ID: "w1", Version: 7, Hash: "h", Deleted: true}
	if err := s.SetCloudPushed("acme/app", p); err != nil {
		t.Fatal(err)
	}
	if got, ok, err := s.GetCloudPushed("acme/app", wire.KindWork, "w1"); !ok || err != nil || got != p {
		t.Errorf("pushed %+v %v %v, want %+v", got, ok, err, p)
	}
	if err := s.PutCloudRecord(cloudRec("acme/mirror", wire.KindTodo, "t1", 1, `{}`)); err != nil {
		t.Fatal(err)
	}
	if err := s.SetCloudSeq("acme/cursor", 3); err != nil {
		t.Fatal(err)
	}
	if err := s.KVSet("cloud:machine_id", "m1"); err != nil { // not a repo
		t.Fatal(err)
	}
	repos, err := s.CloudRepos()
	if err != nil || len(repos) != 3 || repos[0] != "acme/app" || repos[1] != "acme/cursor" || repos[2] != "acme/mirror" {
		t.Errorf("repos %v %v", repos, err)
	}
}

func TestCloudResultsAreKeptUntilDropped(t *testing.T) {
	s := openTest(t)
	if _, ok, err := s.CloudResult("c1"); ok || err != nil {
		t.Fatalf("no result yet: %v %v", ok, err)
	}
	if err := s.SaveCloudResult("c1", `{"status":"done"}`); err != nil {
		t.Fatal(err)
	}
	if got, ok, _ := s.CloudResult("c1"); !ok || got != `{"status":"done"}` {
		t.Errorf("result %q %v", got, ok)
	}
	if started, err := s.CloudStarted("c1"); started || err != nil {
		t.Fatalf("a command never marked is started: %v %v", started, err)
	}
	if err := s.MarkCloudStarted("c1"); err != nil {
		t.Fatal(err)
	}
	if started, _ := s.CloudStarted("c1"); !started {
		t.Error("the started marker is not kept")
	}
	if err := s.DropCloudResult("c1"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.CloudResult("c1"); ok {
		t.Error("a dropped result is still kept")
	}
	if started, _ := s.CloudStarted("c1"); started {
		t.Error("the started marker outlives the delivered result")
	}
}

func TestCloudRecordsAfterAndImportCursor(t *testing.T) {
	s := openTest(t)
	for _, r := range []CloudRecord{
		cloudRec("acme/app", wire.KindMemory, "m1", 1, `{"name":"one"}`),
		cloudRec("acme/app", wire.KindWork, "w1", 2, `{}`),
		cloudRec("acme/app", wire.KindMemory, "m2", 3, `{"name":"two"}`),
		cloudRec("acme/site", wire.KindMemory, "m3", 4, `{}`),
	} {
		if err := s.PutCloudRecord(r); err != nil {
			t.Fatal(err)
		}
	}
	gone := cloudRec("acme/app", wire.KindMemory, "m4", 5, `null`)
	gone.Deleted = true
	if err := s.PutCloudRecord(gone); err != nil {
		t.Fatal(err)
	}
	got, err := s.CloudRecordsAfter("acme/app", wire.KindMemory, 1)
	if err != nil || len(got) != 1 || got[0].ID != "m2" {
		t.Fatalf("after 1: %+v %v", got, err)
	}
	if got, _ := s.CloudRecordsAfter("acme/app", wire.KindMemory, 0); len(got) != 2 || got[0].ID != "m1" {
		t.Fatalf("after 0: %+v", got)
	}

	if seq, err := s.CloudImported("acme/app"); seq != 0 || err != nil {
		t.Fatalf("a new cursor: %d %v", seq, err)
	}
	if err := s.SetCloudImported("acme/app", 3); err != nil {
		t.Fatal(err)
	}
	if seq, _ := s.CloudImported("acme/app"); seq != 3 {
		t.Fatalf("cursor %d", seq)
	}
	if repos, _ := s.CloudRepos(); len(repos) != 2 {
		t.Fatalf("the import cursor is no repo of its own: %v", repos)
	}
	if err := s.ForgetCloudRepo("acme/app"); err != nil {
		t.Fatal(err)
	}
	if seq, _ := s.CloudImported("acme/app"); seq != 0 {
		t.Fatalf("forgetting the repo kept its import cursor at %d", seq)
	}
}

func TestCloudApprovals(t *testing.T) {
	s := openTest(t)
	if set, err := s.CloudApprovedSet(); err != nil || len(set) != 0 {
		t.Fatalf("a new store: %v %v", set, err)
	}
	for range 2 {
		if err := s.ApproveCloud("aa", time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.ApproveCloud("bb", time.Now()); err != nil {
		t.Fatal(err)
	}
	if set, _ := s.CloudApprovedSet(); len(set) != 2 || !set["aa"] || !set["bb"] {
		t.Fatalf("approved %v", set)
	}
	if err := s.RevokeCloudApproval("aa"); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeCloudApproval("never"); err != nil {
		t.Fatal(err)
	}
	if set, _ := s.CloudApprovedSet(); len(set) != 1 || !set["bb"] {
		t.Fatalf("after revoking: %v", set)
	}
	if err := s.ForgetCloudRepo("acme/app"); err != nil {
		t.Fatal(err)
	}
	if set, _ := s.CloudApprovedSet(); !set["bb"] {
		t.Fatal("an approval is this Mac's own; turning a repo's sync off keeps it")
	}
}
