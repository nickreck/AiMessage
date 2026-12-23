package cloudsynctest

import (
	"bytes"
	"fmt"
	"net/http"
	"slices"

	"github.com/nickreck/guild/cloudapi/wire"
)

func (f *fakeCloud) sendCommand(w http.ResponseWriter, r *http.Request, c caller, slug string) error {
	var in wire.CommandPost
	if err := readBody(w, r, &in, false); err != nil {
		return err
	}
	if in.IdemKey == "" || len(in.IdemKey) > wire.MaxIdemKey {
		return refuse(http.StatusBadRequest, wire.CodeBadRequest, "idem_key must be 1 to %d bytes", wire.MaxIdemKey)
	}
	if err := wire.CheckCommand(in.Kind, in.Action, in.Args); err != nil {
		return badRequest(err)
	}
	if len(bytes.TrimSpace(in.Args)) == 0 {
		in.Args = []byte("{}")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	idem := idemKey{slug, c.ID, in.IdemKey}
	if id, ok := f.sent[idem]; ok {
		writeJSON(w, http.StatusOK, f.commands[id].Command)
		return nil
	}
	target, err := f.commandTargetLocked(c, slug, in)
	if err != nil {
		return err
	}
	f.lastID++
	now := f.stamp()
	cmd := &fakeCommand{repo: slug, target: target, sender: c.ID, Command: wire.Command{
		ID: fmt.Sprintf("cmd%d", f.lastID), Kind: in.Kind, TargetID: in.ID, Action: in.Action, Args: in.Args, Login: c.Login,
		Status: wire.StatusPending, CreatedAt: now, UpdatedAt: now,
	}}
	f.commands[cmd.ID], f.sent[idem] = cmd, cmd.ID
	repo := f.repoLocked(slug)
	repo.pending[target] = append(repo.pending[target], cmd.ID)
	f.logCommandLocked(cmd)
	writeJSON(w, http.StatusCreated, cmd.Command)
	return nil
}

// commandTargetLocked is the machine that runs the command: the owner of its target record, or
// for a machine command the machine itself, which must be the caller's and sync the repo. The
// caller holds mu.
func (f *fakeCloud) commandTargetLocked(c caller, slug string, in wire.CommandPost) (string, error) {
	if in.Kind == wire.KindMachine {
		m, err := f.ownMachineLocked(c, in.ID)
		if err != nil {
			return "", err
		}
		if !slices.Contains(m.Repos, slug) {
			return "", refuse(http.StatusForbidden, wire.CodeMachine, "machine %q does not sync %s", in.ID, slug)
		}
		return m.MachineID, nil
	}
	rec, ok := f.repoLocked(slug).records[recordKey{in.Kind, in.ID}]
	if !ok || rec.Deleted {
		return "", refuse(http.StatusNotFound, wire.CodeNotFound, "no %s %q in %s", in.Kind, in.ID, slug)
	}
	if wire.OwnerOnly(in.Action) && f.owners[rec.MachineID] != c.ID {
		return "", refuse(http.StatusForbidden, wire.CodeOwnerOnly, "only %s's owner may do this", rec.ID)
	}
	return rec.MachineID, nil
}

// logCommandLocked gives the command its repo's next change and wakes the feeds. The caller
// holds mu.
func (f *fakeCloud) logCommandLocked(cmd *fakeCommand) {
	repo := f.repoLocked(cmd.repo)
	repo.commandLog = append(repo.commandLog, cmd.ID)
	cmd.change = int64(len(repo.commandLog))
	f.changedLocked()
}

// answered takes the command out of its machine's pending ones: O(that machine's pending
// commands).
func (r *fakeRepo) answered(cmd *fakeCommand) {
	left := slices.DeleteFunc(r.pending[cmd.target], func(id string) bool { return id == cmd.ID })
	if len(left) == 0 {
		delete(r.pending, cmd.target)
		return
	}
	r.pending[cmd.target] = left
}

// commandsAfterLocked is the repo's commands last written after the change counter reached
// after, in the order of those writes: a walk of the log from after. The caller holds mu.
func (f *fakeCloud) commandsAfterLocked(repo *fakeRepo, after int64) []*fakeCommand {
	var out []*fakeCommand
	for i := after; i < int64(len(repo.commandLog)); i++ {
		if cmd := f.commands[repo.commandLog[i]]; cmd.change == i+1 {
			out = append(out, cmd)
		}
	}
	return out
}

// commandLocked is the repo's command cid, or a 404. The caller holds mu.
func (f *fakeCloud) commandLocked(slug, cid string) (*fakeCommand, error) {
	cmd := f.commands[cid]
	if cmd == nil || slug != "" && cmd.repo != slug {
		return nil, refuse(http.StatusNotFound, wire.CodeNotFound, "no such command")
	}
	return cmd, nil
}

func (f *fakeCloud) getCommand(w http.ResponseWriter, r *http.Request, _ caller, slug string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	cmd, err := f.commandLocked(slug, r.PathValue("cid"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, cmd.Command)
	return nil
}

func (f *fakeCloud) commandResult(w http.ResponseWriter, r *http.Request, c caller, slug string) error {
	var in wire.CommandResult
	if err := readBody(w, r, &in, false); err != nil {
		return err
	}
	switch in.Status {
	case wire.StatusDone, wire.StatusRejected, wire.StatusFailed:
	default:
		return refuse(http.StatusBadRequest, wire.CodeBadRequest, "status must be done, rejected or failed, not %q", in.Status)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	cmd, err := f.commandLocked(slug, r.PathValue("cid"))
	if err != nil {
		return err
	}
	if _, err := f.ownMachineLocked(c, cmd.target); err != nil {
		return err // only the account of the machine that runs it gives the result
	}
	if cmd.Status != wire.StatusPending {
		return refuse(http.StatusConflict, wire.CodeAnswered, "this command already has its result")
	}
	cmd.Status, cmd.Message, cmd.WorkID, cmd.UpdatedAt = in.Status, in.Message, in.WorkID, f.stamp()
	f.repoLocked(slug).answered(cmd)
	f.logCommandLocked(cmd)
	f.touchLocked(cmd.target)
	writeJSON(w, http.StatusOK, cmd.Command)
	return nil
}

// putReply stores the reply of the machine that runs a pending command, for the account that
// sent it.
func (f *fakeCloud) putReply(w http.ResponseWriter, r *http.Request, c caller) error {
	cid := r.PathValue("id")
	var in wire.ReplyPut
	if err := readBody(w, r, &in, false); err != nil {
		return err
	}
	if err := wire.CheckReply(cid, in.Body); err != nil {
		return badRequest(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, err := f.ownMachineLocked(c, in.MachineID); err != nil {
		return err
	}
	cmd, err := f.commandLocked("", cid)
	if err != nil {
		return err
	}
	if cmd.target != in.MachineID {
		return refuse(http.StatusForbidden, wire.CodeMachine, "machine %q does not run command %s", in.MachineID, cid)
	}
	if kind, _ := wire.ReplyKind(cmd.Action); kind != in.Body.Kind {
		return refuse(http.StatusBadRequest, wire.CodeBadRequest, "a %s command takes no %s reply", cmd.Action, in.Body.Kind)
	}
	if cmd.Status != wire.StatusPending {
		return refuse(http.StatusConflict, wire.CodeAnswered, "this command already has its result")
	}
	stored := wire.StoredReply{Reply: in.Body, MachineID: in.MachineID, UpdatedAt: f.stamp()}
	f.replies[replyKey{cmd.sender, cid}] = stored
	f.touchLocked(in.MachineID)
	writeJSON(w, http.StatusOK, stored)
	return nil
}

// reply answers the caller's own reply to a command; anyone else's is not found.
func (f *fakeCloud) reply(w http.ResponseWriter, r *http.Request, c caller) error {
	f.mu.Lock()
	stored, ok := f.replies[replyKey{c.ID, r.PathValue("id")}]
	f.mu.Unlock()
	if !ok {
		return refuse(http.StatusNotFound, wire.CodeNotFound, "no such reply")
	}
	writeJSON(w, http.StatusOK, stored)
	return nil
}

// putPhone registers the caller's phone for the repo's push notifications, at most
// wire.MaxPhones per account and repo. The fake sends none, so it keeps only who registered.
func (f *fakeCloud) putPhone(w http.ResponseWriter, r *http.Request, c caller, slug string) error {
	var in wire.PushDevice
	if err := readBody(w, r, &in, false); err != nil {
		return err
	}
	if err := wire.CheckPushDevice(in); err != nil {
		return badRequest(err)
	}
	if device := r.PathValue("device"); in.DeviceID != device {
		return refuse(http.StatusBadRequest, wire.CodeBadRequest, "device_id %q is not the device %q of the path", in.DeviceID, device)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	k := phoneKey{c.ID, slug, in.DeviceID}
	if !f.phones[k] && f.phoneCountLocked(c.ID, slug) >= wire.MaxPhones {
		return refuse(http.StatusTooManyRequests, wire.CodeTooManyDevices, "%s already has %d phones registered for %s", c.Login, wire.MaxPhones, slug)
	}
	f.phones[k] = true
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// phoneCountLocked is how many phones the account registered for the repo. The caller holds mu.
func (f *fakeCloud) phoneCountLocked(owner int64, slug string) int {
	n := 0
	for k := range f.phones {
		if k.owner == owner && k.repo == slug {
			n++
		}
	}
	return n
}

func (f *fakeCloud) deletePhone(w http.ResponseWriter, r *http.Request, c caller, slug string) error {
	device := r.PathValue("device")
	if err := wire.CheckMachineID(device); err != nil {
		return badRequest(err)
	}
	f.mu.Lock()
	delete(f.phones, phoneKey{c.ID, slug, device})
	f.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// putTelemetry checks the usage report of one of the caller's machines, refusing any field the
// report does not define. The fake keeps nothing of it.
func (f *fakeCloud) putTelemetry(w http.ResponseWriter, r *http.Request, c caller) error {
	var in wire.Telemetry
	if err := readBody(w, r, &in, true); err != nil {
		return err
	}
	if err := wire.CheckTelemetry(in); err != nil {
		return badRequest(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, err := f.ownMachineLocked(c, in.MachineID); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
