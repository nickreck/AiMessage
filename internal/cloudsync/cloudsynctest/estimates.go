package cloudsynctest

import (
	"cmp"
	"net/http"
	"slices"
	"strings"

	"github.com/nickreck/guild/cloudapi/forecast"
	"github.com/nickreck/guild/cloudapi/wire"
)

// fakeEstimates is the cost records the fake holds, by key, and the model it serves (nil for
// forecast.DefaultModels).
type fakeEstimates struct {
	pieces map[estimatePieceKey]wire.PieceRecord
	comms  map[estimateCommissionKey]wire.CommissionRecord
	puts   int
	model  *wire.EstimateModel
}

type (
	estimateCommissionKey struct {
		owner           int64
		machineID, work string
	}
	estimatePieceKey struct {
		estimateCommissionKey
		piece string
	}
)

func newFakeEstimates() fakeEstimates {
	return fakeEstimates{pieces: map[estimatePieceKey]wire.PieceRecord{}, comms: map[estimateCommissionKey]wire.CommissionRecord{}}
}

// putEstimates stores the cost records of one of the caller's machines, each replacing the one
// with its key, refusing any field the records do not define.
func (f *fakeCloud) putEstimates(w http.ResponseWriter, r *http.Request, c caller) error {
	var in wire.EstimateRecords
	if err := readBody(w, r, &in, true); err != nil {
		return err
	}
	if err := wire.CheckEstimateRecords(in); err != nil {
		return badRequest(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, err := f.ownMachineLocked(c, in.MachineID); err != nil {
		return err
	}
	for _, p := range in.Pieces {
		f.estimates.pieces[estimatePieceKey{estimateCommissionKey{c.ID, in.MachineID, p.WorkID}, p.PieceID}] = p
	}
	for _, cm := range in.Commissions {
		f.estimates.comms[estimateCommissionKey{c.ID, in.MachineID, cm.WorkID}] = cm
	}
	f.estimates.puts++
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// estimateModel answers the model a test set, else the shipped defaults with the counts of
// every account's records.
func (f *fakeCloud) estimateModel(w http.ResponseWriter, _ *http.Request, _ caller) error {
	f.mu.Lock()
	m := wire.EstimateModel{Models: forecast.DefaultModels(), Pieces: len(f.estimates.pieces), Commissions: len(f.estimates.comms)}
	if f.estimates.model != nil {
		m = *f.estimates.model
	}
	f.mu.Unlock()
	writeJSON(w, http.StatusOK, m)
	return nil
}

// EstimateRecords are the cost records the cloud holds for the account id, sorted by machine,
// work item and piece.
func (c *Cloud) EstimateRecords(accountID int64) ([]wire.PieceRecord, []wire.CommissionRecord) {
	f := c.fake
	f.mu.Lock()
	defer f.mu.Unlock()
	var pieceKeys []estimatePieceKey
	for k := range f.estimates.pieces {
		if k.owner == accountID {
			pieceKeys = append(pieceKeys, k)
		}
	}
	slices.SortFunc(pieceKeys, func(a, b estimatePieceKey) int {
		return cmp.Or(compareCommissionKeys(a.estimateCommissionKey, b.estimateCommissionKey), strings.Compare(a.piece, b.piece))
	})
	var commKeys []estimateCommissionKey
	for k := range f.estimates.comms {
		if k.owner == accountID {
			commKeys = append(commKeys, k)
		}
	}
	slices.SortFunc(commKeys, compareCommissionKeys)
	pieces := make([]wire.PieceRecord, len(pieceKeys))
	for i, k := range pieceKeys {
		pieces[i] = f.estimates.pieces[k]
	}
	comms := make([]wire.CommissionRecord, len(commKeys))
	for i, k := range commKeys {
		comms[i] = f.estimates.comms[k]
	}
	return pieces, comms
}

func compareCommissionKeys(a, b estimateCommissionKey) int {
	return cmp.Or(strings.Compare(a.machineID, b.machineID), strings.Compare(a.work, b.work))
}

// EstimatePuts is how many PUTs of cost records the cloud took, from every account.
func (c *Cloud) EstimatePuts() int {
	c.fake.mu.Lock()
	defer c.fake.mu.Unlock()
	return c.fake.estimates.puts
}

// SetEstimateModel makes the cloud answer m, valid or not, to GET /v1/estimates/model.
func (c *Cloud) SetEstimateModel(m wire.EstimateModel) {
	c.fake.mu.Lock()
	defer c.fake.mu.Unlock()
	c.fake.estimates.model = &m
}
