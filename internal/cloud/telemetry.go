package cloud

import (
	"fmt"
	"net/http"

	"github.com/nickreck/guild/internal/cloud/wire"
)

// putTelemetry stores the usage report of one of the caller's machines. A field the report
// does not define is refused, so nothing beyond the documented counts is ever kept.
func (s *Server) putTelemetry(w http.ResponseWriter, r *http.Request) error {
	c := callerOf(r)
	var in wire.Telemetry
	if err := readBody(w, r, &in, bodyRules{max: wire.MaxBody, strict: true}); err != nil {
		return err
	}
	if err := wire.CheckTelemetry(in); err != nil {
		return badRequest(err)
	}
	if _, err := s.ownMachine(r.Context(), c, in.MachineID); err != nil {
		return err
	}
	if err := s.store.putTelemetry(r.Context(), c.User, in, s.now()); err != nil {
		return fmt.Errorf("telemetry of %s: %w", in.MachineID, err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
