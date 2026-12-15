// Package client calls the aimessage daemon over its Unix socket.
package client

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/nickreck/aimessage/internal/events"
	"github.com/nickreck/aimessage/internal/ipc"
	"github.com/nickreck/aimessage/internal/paths"
)

// Timeout bounds every request. Ship and AI drafts can take a while, so the
// default is generous; hooks lower it with DoWithin.
var Timeout = 3 * time.Minute

// DoWithin is Do with a specific timeout.
func DoWithin(d time.Duration, method, path string, in, out any) error {
	return do(d, method, path, in, out)
}

// Do sends one JSON request and decodes the response into out when out is non-nil.
func Do(method, path string, in, out any) error {
	return do(Timeout, method, path, in, out)
}

func do(timeout time.Duration, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, "http://aimessage"+path, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		var wrap struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &wrap)
		if wrap.Error == "" {
			wrap.Error = strings.TrimSpace(string(raw))
		}
		return &StatusError{Code: resp.StatusCode, Message: wrap.Error, Body: string(raw)}
	}
	if r, ok := out.(*Raw); ok {
		*r = append((*r)[:0], raw...)
		return nil
	}
	if out == nil || len(raw) == 0 {
		return nil
	}
	return json.Unmarshal(raw, out)
}

// Raw receives an unparsed response body when passed as the out argument.
type Raw []byte

// StatusError is an HTTP error from the daemon.
type StatusError struct {
	Code    int
	Message string
	Body    string
}

func (e *StatusError) Error() string { return e.Message }

// Healthy reports whether the daemon answers /v1/health.
func Healthy() bool {
	var body struct {
		OK bool `json:"ok"`
	}
	return DoWithin(2*time.Second, http.MethodGet, "/v1/health", nil, &body) == nil && body.OK
}

// Events streams server-sent events until the context ends.
func Events(ctx context.Context, fn func(events.Event)) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://aimessage/v1/events", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	resp, err := httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var ev events.Event
		if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev) == nil {
			fn(ev)
		}
	}
	return sc.Err()
}

var transport = &http.Transport{
	DialContext: func(context.Context, string, string) (net.Conn, error) {
		return ipc.Dial(paths.Socket())
	},
	MaxIdleConns:    4,
	IdleConnTimeout: 30 * time.Second,
}

func httpClient() *http.Client {
	return &http.Client{Transport: transport}
}

// FormatError makes a missing daemon obvious.
func FormatError(err error) string {
	if err == nil {
		return ""
	}
	if strings.Contains(err.Error(), "connect") {
		return fmt.Sprintf("daemon is not running (%v)", err)
	}
	return err.Error()
}
