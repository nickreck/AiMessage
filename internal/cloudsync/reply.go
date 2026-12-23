package cloudsync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/nickreck/guild/internal/cloud/wire"
)

// errReplyTooLarge is an answer the cloud would refuse for its size.
var errReplyTooLarge = errors.New("the answer is too large to send")

// runReplying carries out a command that asks for a reply of kind and sends the reply before the
// command's result, since the cloud takes a reply only while its command is pending. The reply is
// the answer cleaned as a record body is, or, when there is none, why. The error is the command's:
// the answer's, or else the reply's that could not be sent.
func (a *Agent) runReplying(ctx context.Context, c *client, machine string, r Repo, cmd wire.Command, kind string) error {
	sc := a.scrubberFor(r)
	put, err := a.replyOf(sc, machine, r, cmd, kind)
	if err != nil {
		put.Body = wire.Reply{CommandID: cmd.ID, Kind: kind, Status: wire.ReplyError, Error: sc.cleanText(err.Error())}
	}
	if sendErr := c.putReply(ctx, cmd.ID, put); sendErr != nil {
		return errors.Join(err, fmt.Errorf("sending the reply to the cloud: %w", sendErr))
	}
	return err
}

// replyOf is the reply carrying the command's answer, cleaned, or the error that leaves it none.
func (a *Agent) replyOf(sc scrubber, machine string, r Repo, cmd wire.Command, kind string) (wire.ReplyPut, error) {
	put := wire.ReplyPut{MachineID: machine}
	answer, err := a.o.Local.Reply(r, cmd)
	if err != nil {
		return put, err
	}
	body, _, err := sc.clean(answer)
	if err != nil {
		return put, fmt.Errorf("reading the answer: %w", err)
	}
	put.Body = wire.Reply{CommandID: cmd.ID, Kind: kind, Status: wire.ReplyOK, Body: body}
	raw, err := json.Marshal(put)
	switch {
	case err != nil:
		return put, fmt.Errorf("encoding the reply: %w", err)
	case len(raw) > wire.MaxBody:
		return put, errReplyTooLarge
	}
	return put, nil
}
