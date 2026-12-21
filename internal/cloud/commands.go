package cloud

import (
	"bytes"
	"errors"
	"net/http"

	"github.com/nickreck/guild/internal/cloud/wire"
)

// maxIdemKeyLen is the longest idempotency key, in bytes.
const maxIdemKeyLen = 256

func (s *Server) sendCommand(w http.ResponseWriter, r *http.Request) error {
	c, slug, err := s.inRepo(r, needPush)
	if err != nil {
		return err
	}
	var in wire.CommandPost
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if in.IdemKey == "" || len(in.IdemKey) > maxIdemKeyLen {
		return fail(http.StatusBadRequest, wire.CodeBadRequest, "idem_key must be 1 to %d bytes", maxIdemKeyLen)
	}
	if err := wire.CheckCommand(in.Kind, in.Action, in.Args); err != nil {
		return badRequest(err)
	}
	if len(bytes.TrimSpace(in.Args)) == 0 {
		in.Args = []byte("{}")
	}
	switch sent, err := s.store.sentCommand(r.Context(), slug, c.ID, in.IdemKey); {
	case err == nil:
		writeJSON(w, http.StatusOK, sent.Command)
		return nil
	case !errors.Is(err, errNotFound):
		return err
	}
	target, err := s.commandTarget(r, c, slug, in)
	if err != nil {
		return err
	}
	cmd := command{Repo: slug, TargetMachine: target, SenderID: c.ID, IdemKey: in.IdemKey}
	cmd.Kind, cmd.TargetID, cmd.Action, cmd.Args, cmd.Login = in.Kind, in.ID, in.Action, in.Args, c.Login
	cmd, created, err := s.store.addCommand(r.Context(), cmd, s.now())
	if err != nil {
		return err
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
		s.hub.notify(slug)
	}
	writeJSON(w, status, cmd.Command)
	return nil
}

// commandTarget returns the machine that runs the command: the owner of its target record, or
// for a machine command the machine itself, which must be the caller's and sync the repo.
func (s *Server) commandTarget(r *http.Request, c caller, slug string, in wire.CommandPost) (string, error) {
	if in.Kind == wire.KindMachine {
		m, err := s.ownMachine(r.Context(), c, in.ID)
		if err != nil {
			return "", err
		}
		if !m.syncs(slug) {
			return "", fail(http.StatusForbidden, wire.CodeMachine, "machine %q does not sync %s", in.ID, slug)
		}
		return m.MachineID, nil
	}
	rec, err := s.store.record(r.Context(), slug, in.Kind, in.ID)
	switch {
	case errors.Is(err, errNotFound) || err == nil && rec.Deleted:
		return "", fail(http.StatusNotFound, wire.CodeNotFound, "no %s %q in %s", in.Kind, in.ID, slug)
	case err != nil:
		return "", err
	}
	return rec.MachineID, nil
}

func (s *Server) getCommand(w http.ResponseWriter, r *http.Request) error {
	_, slug, err := s.inRepo(r, needPull)
	if err != nil {
		return err
	}
	cmd, err := s.store.command(r.Context(), slug, r.PathValue("cid"))
	if err != nil {
		return commandLookupError(err)
	}
	writeJSON(w, http.StatusOK, cmd.Command)
	return nil
}

func (s *Server) commandResult(w http.ResponseWriter, r *http.Request) error {
	c, slug, err := s.inRepo(r, needPush)
	if err != nil {
		return err
	}
	var in wire.CommandResult
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	switch in.Status {
	case wire.StatusDone, wire.StatusRejected, wire.StatusFailed:
	default:
		return fail(http.StatusBadRequest, wire.CodeBadRequest, "status must be done, rejected or failed, not %q", in.Status)
	}
	cid := r.PathValue("cid")
	cmd, err := s.store.command(r.Context(), slug, cid)
	if err != nil {
		return commandLookupError(err)
	}
	if _, err := s.ownMachine(r.Context(), c, cmd.TargetMachine); err != nil {
		return err // only the account of the machine that runs it gives the result
	}
	now := s.now()
	switch cmd, err = s.store.finishCommand(r.Context(), slug, cid, in, now); {
	case errors.Is(err, errAnswered):
		return fail(http.StatusConflict, wire.CodeAnswered, "%v", err)
	case err != nil:
		return commandLookupError(err)
	}
	s.hub.notify(slug)
	s.touch(r.Context(), cmd.TargetMachine, now)
	writeJSON(w, http.StatusOK, cmd.Command)
	return nil
}

// commandLookupError is a 404 for a command that is not there, and err otherwise.
func commandLookupError(err error) error {
	if errors.Is(err, errNotFound) {
		return fail(http.StatusNotFound, wire.CodeNotFound, "no such command")
	}
	return err
}
