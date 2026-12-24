//go:build integration

package cloudsynctest

import (
	"bytes"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/nickreck/guild/cloudapi/cloudtest"
	"github.com/nickreck/guild/cloudapi/forecast"
	"github.com/nickreck/guild/cloudapi/wire"
)

// send sends body as JSON with token and fails the test unless the cloud answers status.
func send(t *testing.T, c *Cloud, token, method, path string, body any, status int) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(method, c.URL+path, bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != status {
		t.Fatalf("%s %s: %d, want %d", method, path, resp.StatusCode, status)
	}
}

// The fake keeps each account's newest record of every key, and serves the model a test sets.
func TestFakeKeepsTheEstimateRecordsByAccount(t *testing.T) {
	c := NewCloud(t, time.Hour)
	c.User("tok-a", "alice", 1, cloudtest.Write)
	c.User("tok-b", "bob", 2, cloudtest.Write)
	send(t, c, "tok-a", http.MethodPost, "/v1/machines", wire.MachineBind{MachineID: "m1", Name: "m1"}, http.StatusOK)
	send(t, c, "tok-b", http.MethodPost, "/v1/machines", wire.MachineBind{MachineID: "m2", Name: "m2"}, http.StatusOK)
	piece := func(work, id string, micros int64) wire.PieceRecord {
		return wire.PieceRecord{WorkID: work, PieceID: id, Status: wire.PieceMerged, BuilderMicros: micros}
	}
	put := func(token, machine string, pieces ...wire.PieceRecord) {
		send(t, c, token, http.MethodPut, "/v1/estimates/records", wire.EstimateRecords{MachineID: machine, Pieces: pieces,
			Commissions: []wire.CommissionRecord{{WorkID: pieces[0].WorkID, Pieces: len(pieces)}}}, http.StatusNoContent)
	}
	put("tok-a", "m1", piece("w2", "p1", 1), piece("w1", "p2", 2))
	put("tok-a", "m1", piece("w1", "p2", 3))
	put("tok-b", "m2", piece("w1", "p1", 9))

	pieces, comms := c.EstimateRecords(1)
	if want := []wire.PieceRecord{piece("w1", "p2", 3), piece("w2", "p1", 1)}; !reflect.DeepEqual(pieces, want) {
		t.Errorf("alice's pieces %+v, want %+v", pieces, want)
	}
	if want := []wire.CommissionRecord{{WorkID: "w1", Pieces: 1}, {WorkID: "w2", Pieces: 2}}; !reflect.DeepEqual(comms, want) {
		t.Errorf("alice's commissions %+v, want %+v", comms, want)
	}
	if bobs, _ := c.EstimateRecords(2); len(bobs) != 1 || bobs[0].BuilderMicros != 9 {
		t.Errorf("bob's pieces %+v", bobs)
	}
	if n := c.EstimatePuts(); n != 3 {
		t.Errorf("%d puts, want 3", n)
	}

	var m wire.EstimateModel
	c.Get("tok-b", "/v1/estimates/model", &m)
	if !reflect.DeepEqual(m.Models, forecast.DefaultModels()) || m.Pieces != 3 || m.Commissions != 3 {
		t.Errorf("before a model is set: %+v", m)
	}
	set := wire.EstimateModel{Models: forecast.DefaultModels(), Pieces: 40, FittedAt: time.Unix(5, 0).UTC()}
	set.Models.Builder.Features = "mystery"
	c.SetEstimateModel(set)
	c.Get("tok-a", "/v1/estimates/model", &m)
	if !reflect.DeepEqual(m, set) {
		t.Errorf("got %+v, want what the test set, valid or not: %+v", m, set)
	}
}
