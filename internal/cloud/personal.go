package cloud

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/nickreck/guild/internal/cloud/wire"
)

// kindReply is the personal record kind of a machine's reply to a command.
const kindReply = "reply"

// putReply stores the reply of the machine that runs a pending command, for the account that sent
// it. The whole request is at most wire.MaxBody, so a reply is too.
func (s *Server) putReply(w http.ResponseWriter, r *http.Request) error {
	c, cid := callerOf(r), r.PathValue("id")
	var in wire.ReplyPut
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if err := wire.CheckReply(cid, in.Body); err != nil {
		return badRequest(err)
	}
	if _, err := s.ownMachine(r.Context(), c, in.MachineID); err != nil {
		return err
	}
	cmd, err := s.store.commandByID(r.Context(), cid)
	if err != nil {
		return commandLookupError(err)
	}
	if cmd.TargetMachine != in.MachineID {
		return fail(http.StatusForbidden, wire.CodeMachine, "machine %q does not run command %s", in.MachineID, cid)
	}
	if kind, _ := wire.ReplyKind(cmd.Action); kind != in.Body.Kind {
		return fail(http.StatusBadRequest, wire.CodeBadRequest, "a %s command takes no %s reply", cmd.Action, in.Body.Kind)
	}
	if cmd.Status != wire.StatusPending {
		return fail(http.StatusConflict, wire.CodeAnswered, "%v", errAnswered)
	}
	body, err := json.Marshal(in.Body)
	if err != nil {
		return err
	}
	now := s.now()
	rec := personalRecord{OwnerID: cmd.SenderID, Kind: kindReply, ID: cid, MachineID: in.MachineID, Body: body}
	if err := s.store.putPersonal(r.Context(), rec, now); err != nil {
		return err
	}
	s.touch(r.Context(), in.MachineID, now)
	writeJSON(w, http.StatusOK, wire.StoredReply{Reply: in.Body, MachineID: in.MachineID, UpdatedAt: stamp(now)})
	return nil
}

// reply answers the caller's own reply to a command. Anyone else's, and one that has expired, is
// not found, so a guessed id tells nothing.
func (s *Server) reply(w http.ResponseWriter, r *http.Request) error {
	c, cid := callerOf(r), r.PathValue("id")
	rec, err := s.store.personal(r.Context(), c.ID, kindReply, cid, s.now().Add(-wire.ReplyLife))
	switch {
	case errors.Is(err, errNotFound):
		return fail(http.StatusNotFound, wire.CodeNotFound, "no such reply")
	case err != nil:
		return err
	}
	out := wire.StoredReply{MachineID: rec.MachineID, UpdatedAt: rec.UpdatedAt}
	if err := json.Unmarshal(rec.Body, &out.Reply); err != nil {
		return fmt.Errorf("reading reply %s: %w", cid, err)
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}
