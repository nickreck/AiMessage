package work

import (
	"fmt"
	"math"

	"github.com/nickreck/guild/internal/store"
)

// The cost cap. A work item can carry a cap on what its sessions cost together (manager, worker and
// any session started from the plan, at list price): its own, or the work_cost_cap_usd default.
// At 80% the owner is told; at 100% the work is paused (both agents' turns interrupted, nothing is
// killed silently) and an approval_request of kind budget is raised, which the owner answers by
// approving with a higher cap (raise_to) or by cancelling the work.

// CostReading is what the sessions of a work item have cost so far.
type CostReading struct {
	// Micros is the summed cost in micro-dollars.
	Micros int64
	// Priced is false when nothing could be priced (no model is in the pricing catalog).
	Priced bool
	// LowerBound is true when some usage was not priced, so the real cost is at least Micros.
	LowerBound bool
}

// CostCapKind is the data.cost_cap marker of the budget approval request the cap raises.
const costCapMarker = "cost_cap"

// IsBudgetRequest reports whether e is an approval request about the budget (the worker starting
// over the budget warning, or the cost cap reached) rather than about a plan.
func IsBudgetRequest(e store.WorkEntry) bool {
	return e.Kind == KindApprovalRequest && e.Data["kind"] == "budget"
}

// IsCostCapRequest reports whether e is the budget approval request the cost cap raised.
func IsCostCapRequest(e store.WorkEntry) bool {
	return IsBudgetRequest(e) && e.Data[costCapMarker] == true
}

// MicrosOfUSD converts dollars to micro-dollars, rounding to the nearest micro.
func MicrosOfUSD(usd float64) int64 { return int64(math.Round(usd * 1e6)) }

// USDText formats micro-dollars as "$1.23".
func USDText(micros int64) string { return fmt.Sprintf("$%.2f", float64(micros)/1e6) }

// EffectiveCap is the cap in force: the item's own, else the default; 0 means none.
func EffectiveCap(w store.Work, defaultMicros int64) int64 {
	if w.CostCapMicros > 0 {
		return w.CostCapMicros
	}
	if defaultMicros > 0 {
		return defaultMicros
	}
	return 0
}

// CostCheck compares the cost with the cap. At 80% it posts a checkpoint (and notifies the owner),
// once per cap. At 100% it pauses the work and raises the budget approval request, once per cap.
// paused is true only on the call that paused the work, so the caller interrupts the agents then.
func (s *Service) CostCheck(workID string, defaultMicros int64, c CostReading) (paused bool, err error) {
	defer s.lock(workID)()
	w, err := s.open(workID)
	if err != nil {
		return false, err
	}
	limit := EffectiveCap(w, defaultMicros)
	if limit <= 0 || !c.Priced || c.Micros <= 0 {
		return false, nil
	}
	atLeast := ""
	if c.LowerBound {
		atLeast = "at least "
	}
	data := map[string]any{"cap_micros": limit, "cap_usd": float64(limit) / 1e6, "cost_micros": c.Micros, "cost_usd": float64(c.Micros) / 1e6, "lower_bound": c.LowerBound}
	switch {
	case c.Micros >= limit:
		reqKey := fmt.Sprintf("costcap:100:%s:%d", w.ID, limit)
		if _, seen, _ := s.Store.EntryByIdem(reqKey); seen {
			return false, nil // asked for this cap already; an owner who resumed anyway has decided
		}
		warning := fmt.Sprintf("This work has cost %s%s, which reaches its cap of %s. It is paused; nothing was stopped except the turns in progress.",
			atLeast, USDText(c.Micros), USDText(limit))
		if !w.Paused {
			if w, err = s.Store.UpdateWork(workID, func(x *store.Work) error { x.Paused = true; return nil }); err != nil {
				return false, err
			}
			paused = true
			s.note(w, store.WorkEntry{Kind: KindPhase, FromRole: RoleSystem, Title: "Paused", Body: "The cost cap was reached.",
				Data: map[string]any{"paused": true, "cause": "cost_cap"}})
		}
		reqData := map[string]any{"kind": "budget", costCapMarker: true, "version": w.ApprovedVersion, "warning": warning}
		for k, v := range data {
			reqData[k] = v
		}
		if _, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindApprovalRequest, FromRole: RoleSystem, ToRole: RoleOwner,
			Title: "Cost cap reached: " + USDText(limit), Body: warning, Data: reqData, IdemKey: reqKey}); err != nil {
			return paused, err
		}
		s.changed(workID)
		return paused, nil
	case c.Micros*100 >= limit*80:
		warnKey := fmt.Sprintf("costcap:80:%s:%d", w.ID, limit)
		d := map[string]any{"checkpoint_kind": "cost_cap", "notify": true}
		for k, v := range data {
			d[k] = v
		}
		_, created, err := s.appendEntry(w, store.WorkEntry{Kind: KindCheckpoint, FromRole: RoleSystem, ToRole: RoleOwner,
			Title: "Approaching the cost cap",
			Body:  fmt.Sprintf("This work has cost %s%s: %d%% of its cap of %s. It will pause at the cap and ask you whether to raise it.", atLeast, USDText(c.Micros), c.Micros*100/limit, USDText(limit)),
			Data:  d, IdemKey: warnKey})
		if created {
			s.changed(workID)
		}
		return false, err
	}
	return false, nil
}

// SetCap sets the item's own cost cap in dollars; 0 removes it, so the default applies again.
// Raising the cap past an open cap request approves that request: the work resumes.
func (s *Service) SetCap(workID string, usd float64) (store.Work, error) {
	defer s.lock(workID)()
	w, err := s.open(workID)
	if err != nil {
		return w, err
	}
	if usd < 0 || usd != usd || usd > 1e6 {
		return w, fmt.Errorf("%w: usd must be 0 (default) to 1000000", ErrBadRequest)
	}
	micros := MicrosOfUSD(usd)
	if micros == w.CostCapMicros {
		return w, nil
	}
	if w, err = s.Store.UpdateWork(workID, func(x *store.Work) error { x.CostCapMicros = micros; return nil }); err != nil {
		return w, err
	}
	title := "Cost cap removed"
	if micros > 0 {
		title = "Cost cap set to " + USDText(micros)
	}
	s.note(w, store.WorkEntry{Kind: KindProgress, FromRole: RoleOwner, ToRole: RoleOwner, Title: title, Data: map[string]any{"cost_cap_micros": micros}})
	if req := s.openCapRequest(workID); req != nil {
		if old, _ := req.Data["cap_micros"].(float64); micros == 0 || micros > int64(old) {
			if w, err = s.approveCapLocked(w, *req, micros); err != nil {
				return w, err
			}
		}
	}
	s.changed(workID)
	s.wake(workID)
	return w, nil
}

// openCapRequest is the open budget approval request raised by the cost cap, if any.
func (s *Service) openCapRequest(workID string) *store.WorkEntry {
	items, _ := s.Store.OwnerItems(workID)
	for i := range items {
		if IsCostCapRequest(items[i]) {
			return &items[i]
		}
	}
	return nil
}

// approveCapLocked approves a cost cap request with the new cap (0 keeps the item without its own
// cap): the cap is stored, the request settled and the work resumed. The caller holds the lock.
func (s *Service) approveCapLocked(w store.Work, req store.WorkEntry, micros int64) (store.Work, error) {
	w, err := s.Store.UpdateWork(w.ID, func(x *store.Work) error { x.CostCapMicros = micros; x.Paused = false; return nil })
	if err != nil {
		return w, err
	}
	if _, err := s.Store.ResolveEntry(req.ID, s.now()); err != nil {
		return w, err
	}
	v, _ := req.Data["version"].(float64)
	if _, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindApproval, FromRole: RoleOwner, ToRole: RoleSystem, ReplyTo: req.ID,
		Title: "raising the cost cap to " + USDText(micros), Data: map[string]any{"approved": true, "kind": "budget", costCapMarker: true, "version": int(v), "cap_micros": micros},
		IdemKey: fmt.Sprintf("approval:%d", req.ID)}); err != nil {
		return w, err
	}
	w = s.resetLoopLocked(w)
	s.note(w, store.WorkEntry{Kind: KindPhase, FromRole: RoleOwner, Title: "Resumed", Data: map[string]any{"paused": false, "cause": "cost_cap"}})
	return w, nil
}

// raiseCap is Approve for a cost cap request: raiseUSD is the new cap; 0 raises it by half.
func (s *Service) raiseCap(w store.Work, req store.WorkEntry, raiseUSD float64) (store.Work, error) {
	old, _ := req.Data["cap_micros"].(float64)
	next := int64(old * 1.5)
	if raiseUSD != 0 {
		if raiseUSD < 0 || raiseUSD != raiseUSD || raiseUSD > 1e6 {
			return w, fmt.Errorf("%w: raise_to must be a number of dollars above the current cap", ErrBadRequest)
		}
		next = MicrosOfUSD(raiseUSD)
	}
	if next <= int64(old) {
		return w, fmt.Errorf("%w: raise_to must be above the current cap of %s", ErrBadRequest, USDText(int64(old)))
	}
	return s.approveCapLocked(w, req, next)
}
