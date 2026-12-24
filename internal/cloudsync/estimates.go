package cloudsync

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"time"

	"github.com/nickreck/guild/cloudapi/forecast"
	"github.com/nickreck/guild/cloudapi/wire"
)

// EstimateSource is what the cost history needs of the daemon.
type EstimateSource interface {
	// EstimateRecords are this Mac's cost records of finished pieces and of commissions, the
	// newest first, each one the cloud takes.
	EstimateRecords() ([]wire.PieceRecord, []wire.CommissionRecord, error)
}

// EstimatesPreview is the cost history part of TelemetryPreview: how many records this Mac would
// send now, when the cloud last took them, the estimate model this Mac holds and the newest
// records exactly as they are sent.
type EstimatesPreview struct {
	Pieces      int `json:"pieces"`
	Commissions int `json:"commissions"`
	// LastSentAt is absent when no records went through since the daemon started.
	LastSentAt *time.Time `json:"last_sent_at,omitempty"`
	// ModelFittedAt is when the cloud fitted the model this Mac estimates with; absent when it
	// holds none, or the cloud served its shipped defaults.
	ModelFittedAt *time.Time `json:"model_fitted_at,omitempty"`
	// ModelBasis is forecast.BasisHistory when the model was fitted on records, else
	// forecast.BasisDefaults.
	ModelBasis        string                 `json:"model_basis"`
	ExamplePiece      *wire.PieceRecord      `json:"example_piece,omitempty"`
	ExampleCommission *wire.CommissionRecord `json:"example_commission,omitempty"`
}

// estimateModelKey is the kv key of the estimate model the cloud last served.
const estimateModelKey = "cloud:estimate-model"

// estimatesState is the cost history's side of the agent, under stateMu.
type estimatesState struct {
	// target is the cloud and machine sent holds the hashes of; another one starts afresh.
	target string
	// sent is the hash of each record the cloud last took, by record key.
	sent map[string]string
	// passedAt is when a send and a fetch last went through, or the cloud last said it has no
	// such routes; the next is due TelemetryEvery later.
	passedAt time.Time
	// sentAt is when the cloud last took the records.
	sentAt time.Time
	// logged is the failure last logged since a pass went through.
	logged string
	// refused is the refusal of records last logged since the cloud took a send without one.
	refused string
	// model is the estimate model the cloud last served; loaded says whether kv was read for it.
	model  *wire.EstimateModel
	loaded bool
}

// sendEstimates sends the cost records that changed since the cloud last took them, then fetches
// the estimate model and keeps it, when the last pass that went through is TelemetryEvery ago or
// more. A failure is logged once until a pass goes through again, and never fails the sync pass;
// a cloud without the routes (404) is logged once at Info. A failed or invalid fetch keeps the
// model held.
func (a *Agent) sendEstimates(ctx context.Context, c *client, machine string) {
	if a.o.Estimates == nil {
		return
	}
	now := a.o.Now()
	a.stateMu.Lock()
	due := now.Sub(a.estimates.passedAt) >= a.o.TelemetryEvery
	a.stateMu.Unlock()
	if !due {
		return
	}
	err := a.uploadEstimates(ctx, c, machine, now)
	if err == nil {
		err = a.fetchEstimateModel(ctx, c)
	}
	a.noteEstimatePass(now, err)
}

// uploadEstimates sends the records whose hash differs from what the cloud last took, in chunks
// of wire.MaxEstimateRecords pieces and commissions. The chunks that went through are kept as
// sent even when a later one fails. A chunk the cloud refuses (400) is kept as sent too, so it is
// not sent again until a record in it changes: this Mac checked every record, so the cloud is
// stricter than this version and the same body would be refused again. The refusal is logged
// and the other chunks go on.
func (a *Agent) uploadEstimates(ctx context.Context, c *client, machine string, now time.Time) error {
	pieces, comms, err := a.o.Estimates.EstimateRecords()
	if err != nil {
		return fmt.Errorf("building the cost records: %w", err)
	}
	hashes := map[string]string{}
	if err := hashRecords(hashes, pieces, pieceKey); err != nil {
		return err
	}
	if err := hashRecords(hashes, comms, commissionKey); err != nil {
		return err
	}
	sent := a.sentHashes(c.base + "|" + machine)
	defer a.keepSent(sent, hashes)
	changedPieces := unsent(pieces, pieceKey, sent, hashes)
	changedComms := unsent(comms, commissionKey, sent, hashes)
	var refused error
	took := false
	for start := 0; start < max(len(changedPieces), len(changedComms)); start += wire.MaxEstimateRecords {
		chunk := wire.EstimateRecords{MachineID: machine, Pieces: window(changedPieces, start), Commissions: window(changedComms, start)}
		switch err := c.putEstimates(ctx, chunk); {
		case isStatus(err, http.StatusBadRequest):
			refused = cmp.Or(refused, err)
		case err != nil:
			return fmt.Errorf("sending cost records: %w", err)
		default:
			took = true
		}
		markSent(sent, hashes, chunk.Pieces, pieceKey)
		markSent(sent, hashes, chunk.Commissions, commissionKey)
	}
	a.noteRefusedRecords(refused, took, now)
	return nil
}

// noteRefusedRecords logs a refusal of cost records once until the cloud takes a send without
// one, and notes when it last took records.
func (a *Agent) noteRefusedRecords(refused error, took bool, now time.Time) {
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	if took {
		a.estimates.sentAt = now
	}
	switch {
	case refused == nil:
		if took {
			a.estimates.refused = ""
		}
	case refused.Error() != a.estimates.refused:
		slog.Warn("the cloud refused cost records; they are sent again once they change", "err", refused)
		a.estimates.refused = refused.Error()
	}
}

func pieceKey(p wire.PieceRecord) string           { return "piece|" + p.WorkID + "|" + p.PieceID }
func commissionKey(c wire.CommissionRecord) string { return "commission|" + c.WorkID }

// hashRecords adds the hash of each record's JSON to hashes, by its key.
func hashRecords[R any](hashes map[string]string, records []R, key func(R) string) error {
	for _, r := range records {
		raw, err := json.Marshal(r)
		if err != nil {
			return fmt.Errorf("encoding a cost record: %w", err)
		}
		sum := sha256.Sum256(raw)
		hashes[key(r)] = hex.EncodeToString(sum[:])
	}
	return nil
}

// unsent are the records whose hash is not the one the cloud last took, in their order.
func unsent[R any](records []R, key func(R) string, sent, hashes map[string]string) []R {
	out := []R{}
	for _, r := range records {
		if k := key(r); sent[k] != hashes[k] {
			out = append(out, r)
		}
	}
	return out
}

// window is the up to wire.MaxEstimateRecords records from start.
func window[R any](records []R, start int) []R {
	if start >= len(records) {
		return []R{}
	}
	return records[start:min(start+wire.MaxEstimateRecords, len(records))]
}

func markSent[R any](sent, hashes map[string]string, records []R, key func(R) string) {
	for _, r := range records {
		k := key(r)
		sent[k] = hashes[k]
	}
}

// sentHashes is a copy of the hashes the cloud last took on target, none when they were of
// another cloud or machine.
func (a *Agent) sentHashes(target string) map[string]string {
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	if a.estimates.target != target {
		a.estimates.target, a.estimates.sent = target, map[string]string{}
	}
	out := map[string]string{}
	maps.Copy(out, a.estimates.sent)
	return out
}

// keepSent keeps sent as the hashes the cloud took, but only of records that still exist, so
// the map never outgrows the records.
func (a *Agent) keepSent(sent, hashes map[string]string) {
	kept := map[string]string{}
	for k, h := range sent {
		if _, ok := hashes[k]; ok {
			kept[k] = h
		}
	}
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	a.estimates.sent = kept
}

// fetchEstimateModel gets the estimate model, and keeps it in memory and in kv when it passes
// wire.CheckEstimateModel.
func (a *Agent) fetchEstimateModel(ctx context.Context, c *client) error {
	m, err := c.estimateModel(ctx)
	if err != nil {
		return fmt.Errorf("fetching the estimate model: %w", err)
	}
	if err := wire.CheckEstimateModel(m); err != nil {
		return fmt.Errorf("the cloud served an unusable estimate model: %w", err)
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return fmt.Errorf("encoding the estimate model: %w", err)
	}
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	a.estimates.model, a.estimates.loaded = &m, true
	if err := a.o.Store.KVSet(estimateModelKey, string(raw)); err != nil {
		return fmt.Errorf("saving the estimate model: %w", err)
	}
	return nil
}

// noteEstimatePass records how a due pass went, logging a failure once until one goes through.
func (a *Agent) noteEstimatePass(now time.Time, err error) {
	unsupported := isStatus(err, http.StatusNotFound)
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	if err == nil || unsupported {
		a.estimates.passedAt = now
	}
	switch {
	case err == nil:
		a.estimates.logged = ""
	case err.Error() == a.estimates.logged:
	case unsupported:
		slog.Info("the cloud does not take cost records yet; estimates use the model held", "err", err)
		a.estimates.logged = err.Error()
	default:
		slog.Warn("cloud cost records not sent", "err", err)
		a.estimates.logged = err.Error()
	}
}

// isStatus reports whether err is a cloud answer with the HTTP status.
func isStatus(err error, status int) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Status == status
}

// EstimateModel is the forecast models the cloud last served this Mac, also before a restart;
// ok is false when it has served none. It calls nothing remote.
func (a *Agent) EstimateModel() (forecast.Models, bool) {
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	if m := a.heldModelLocked(); m != nil {
		return m.Models, true
	}
	return forecast.Models{}, false
}

// heldModelLocked is the estimate model held, read from kv the first time. A saved model that
// cannot be read or fails wire.CheckEstimateModel is logged and ignored. The caller holds stateMu.
func (a *Agent) heldModelLocked() *wire.EstimateModel {
	if a.estimates.loaded {
		return a.estimates.model
	}
	a.estimates.loaded = true
	raw, ok, err := a.o.Store.KVGet(estimateModelKey)
	if err != nil || !ok {
		if err != nil {
			slog.Warn("estimating with the shipped defaults: the saved estimate model cannot be read", "err", err)
		}
		return nil
	}
	var m wire.EstimateModel
	err = json.Unmarshal([]byte(raw), &m)
	if err == nil {
		err = wire.CheckEstimateModel(m)
	}
	if err != nil {
		slog.Warn("estimating with the shipped defaults: the saved estimate model is unusable", "err", err)
		return nil
	}
	a.estimates.model = &m
	return a.estimates.model
}

// estimatesPreview is the cost history as this Mac would send it now. It calls nothing remote.
func (a *Agent) estimatesPreview() (EstimatesPreview, error) {
	p := EstimatesPreview{ModelBasis: forecast.BasisDefaults}
	if a.o.Estimates != nil {
		pieces, comms, err := a.o.Estimates.EstimateRecords()
		if err != nil {
			return EstimatesPreview{}, fmt.Errorf("building the cost records: %w", err)
		}
		p.Pieces, p.Commissions = len(pieces), len(comms)
		if len(pieces) > 0 {
			p.ExamplePiece = &pieces[0]
		}
		if len(comms) > 0 {
			p.ExampleCommission = &comms[0]
		}
	}
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	if sent := a.estimates.sentAt; !sent.IsZero() {
		p.LastSentAt = &sent
	}
	if m := a.heldModelLocked(); m != nil {
		p.ModelBasis = m.Models.Builder.Basis
		if fitted := m.FittedAt; !fitted.IsZero() {
			p.ModelFittedAt = &fitted
		}
	}
	return p, nil
}
