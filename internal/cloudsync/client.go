package cloudsync

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/nickreck/guild/cloudapi/wire"
)

// APIError is an error answer of the cloud service.
type APIError struct {
	Status int
	// Code is the wire error code (wire.CodeRepo, wire.CodeNotOwner and so on).
	Code    string
	Message string
}

func (e *APIError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("the cloud answered %d", e.Status)
	}
	return e.Message
}

// isCode reports whether err is a cloud answer with the code.
func isCode(err error, code string) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Code == code
}

// client calls the cloud service with the signed-in token. A request the cloud refuses for the
// token (401) is sent once more with a renewed token.
type client struct {
	base string
	http *http.Client
	// token returns the token to send; failed is the token the cloud just refused, "" for none.
	token func(ctx context.Context, failed string) (string, error)
}

// repoPath is the path of a repo's route: /v1/repos/{owner}/{repo} and the rest.
func repoPath(slug string, rest ...string) string {
	p := "/v1/repos/" + slug
	for _, r := range rest {
		p += "/" + url.PathEscape(r)
	}
	return p
}

// requestTimeout bounds every request but the feed, which lasts as long as its context.
const requestTimeout = 30 * time.Second

// do sends a request with a JSON body (nil for none) and decodes a 2xx reply into out (nil to
// drop it).
func (c *client) do(ctx context.Context, method, path string, body, out any) error {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	var raw []byte
	if body != nil {
		var err error
		if raw, err = json.Marshal(body); err != nil {
			return err
		}
	}
	resp, err := c.send(ctx, method, path, raw, http.Header{"Accept": {"application/json"}})
	if err != nil {
		return err
	}
	return readReply(resp, out)
}

// send makes a request with the token and the headers given, and answers its response when the
// status is 2xx or the cloud refused it for another reason than the token. A refused token is
// renewed and the request sent once more.
func (c *client) send(ctx context.Context, method, path string, body []byte, hdr http.Header) (*http.Response, error) {
	failed := ""
	for {
		tok, err := c.token(ctx, failed)
		if err != nil {
			return nil, err
		}
		var rd io.Reader
		if body != nil {
			rd = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
		if err != nil {
			return nil, err
		}
		req.Header = hdr.Clone()
		req.Header.Set("Authorization", "Bearer "+tok)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := c.http.Do(req)
		if err != nil {
			return nil, fmt.Errorf("the cloud %w: %v", ErrUnreachable, err)
		}
		if resp.StatusCode != http.StatusUnauthorized || failed != "" {
			return resp, nil
		}
		_ = readReply(resp, nil) // drain it; the next round renews the token
		failed = tok
	}
}

// readReply decodes a 2xx reply into out, or turns any other into an *APIError. It closes the body.
func readReply(resp *http.Response, out any) error {
	defer resp.Body.Close()
	rd := io.LimitReader(resp.Body, wire.MaxBody+1)
	if resp.StatusCode/100 != 2 {
		var e wire.Error
		_ = json.NewDecoder(rd).Decode(&e)
		return &APIError{Status: resp.StatusCode, Code: e.Code, Message: e.Error}
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, rd)
		return nil
	}
	if err := json.NewDecoder(rd).Decode(out); err != nil {
		return fmt.Errorf("the cloud %w: its reply is unreadable: %v", ErrUnreachable, err)
	}
	return nil
}

func (c *client) me(ctx context.Context) (wire.Me, error) {
	var me wire.Me
	return me, c.do(ctx, http.MethodGet, "/v1/me", nil, &me)
}

func (c *client) bindMachine(ctx context.Context, m wire.MachineBind) error {
	return c.do(ctx, http.MethodPost, "/v1/machines", m, nil)
}

func (c *client) putTelemetry(ctx context.Context, t wire.Telemetry) error {
	return c.do(ctx, http.MethodPut, "/v1/telemetry", t, nil)
}

func (c *client) putEstimates(ctx context.Context, r wire.EstimateRecords) error {
	return c.do(ctx, http.MethodPut, "/v1/estimates/records", r, nil)
}

func (c *client) estimateModel(ctx context.Context) (wire.EstimateModel, error) {
	var m wire.EstimateModel
	return m, c.do(ctx, http.MethodGet, "/v1/estimates/model", nil, &m)
}

func (c *client) machines(ctx context.Context) ([]wire.Machine, error) {
	var ms []wire.Machine
	return ms, c.do(ctx, http.MethodGet, "/v1/machines", nil, &ms)
}

func (c *client) putRecord(ctx context.Context, slug, kind, id string, put wire.RecordPut) (wire.Record, error) {
	var rec wire.Record
	return rec, c.do(ctx, http.MethodPut, repoPath(slug, "records", kind, id), put, &rec)
}

func (c *client) putPresence(ctx context.Context, slug string, put wire.PresencePut) error {
	return c.do(ctx, http.MethodPut, repoPath(slug, "presence"), put, nil)
}

func (c *client) sendCommand(ctx context.Context, slug string, post wire.CommandPost) (wire.Command, error) {
	var cmd wire.Command
	return cmd, c.do(ctx, http.MethodPost, repoPath(slug, "commands"), post, &cmd)
}

func (c *client) command(ctx context.Context, slug, cid string) (wire.Command, error) {
	var cmd wire.Command
	return cmd, c.do(ctx, http.MethodGet, repoPath(slug, "commands", cid), nil, &cmd)
}

func (c *client) commandResult(ctx context.Context, slug, cid string, res wire.CommandResult) error {
	return c.do(ctx, http.MethodPost, repoPath(slug, "commands", cid, "result"), res, nil)
}

func (c *client) putReply(ctx context.Context, cid string, put wire.ReplyPut) error {
	return c.do(ctx, http.MethodPut, "/v1/me/records/reply/"+url.PathEscape(cid), put, nil)
}

// feed opens the repo's event stream for the machine, replaying the records after seq. The caller
// reads and closes the body; cancelling ctx ends the stream.
func (c *client) feed(ctx context.Context, slug, machineID string, seq int64) (io.ReadCloser, error) {
	path := repoPath(slug, "feed") + "?machine_id=" + url.QueryEscape(machineID)
	resp, err := c.send(ctx, http.MethodGet, path, nil, http.Header{
		"Accept": {"text/event-stream"}, "Last-Event-ID": {strconv.FormatInt(seq, 10)},
	})
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, readReply(resp, nil)
	}
	return resp.Body, nil
}
