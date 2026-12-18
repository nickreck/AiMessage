package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/nickreck/aimessage/internal/client"
	"github.com/nickreck/aimessage/internal/id"
	"github.com/nickreck/aimessage/internal/mcpserve"
	"github.com/nickreck/aimessage/internal/paths"
	"github.com/nickreck/aimessage/internal/work"
)

// Environment a work session's MCP server reads; the daemon sets it in the launch profile.
const (
	envWorkToken = "AIMESSAGE_WORK_TOKEN"
	envWorkRole  = "AIMESSAGE_WORK_ROLE"
)

// pendingText is what a tool returns when the daemon could not be reached: the call was not
// recorded, so the agent should simply make it again.
const pendingText = "pending, retry: the aimessage daemon is not reachable right now and this call was not recorded. Make the same call again in a moment."

// workForward builds the function that sends a tool call to the daemon. The session id and the
// per-launch token are added to every call, and one idempotency key is made per call and reused
// when the call is retried, so a retry after a timeout cannot record it twice. A daemon that
// cannot be reached gives the agent a "pending, retry" result instead of an error.
func workForward(session, token string, do func(method, path string, in, out any) error, attempts int, wait time.Duration) func(string, map[string]any) (any, error) {
	return func(name string, args map[string]any) (any, error) {
		idem := idemFor(name, args)
		req := map[string]any{"session": session, "token": token, "name": name, "arguments": args, "idem_key": idem}
		var lastErr error
		for i := 0; i < attempts; i++ {
			if i > 0 {
				time.Sleep(wait)
			}
			var reply struct {
				Result any `json:"result"`
			}
			err := do(http.MethodPost, "/v1/work/call", req, &reply)
			if err == nil {
				return reply.Result, nil
			}
			var se *client.StatusError
			if errors.As(err, &se) {
				return nil, errors.New(se.Message) // the daemon answered: a real refusal
			}
			lastErr = err
		}
		_ = lastErr
		return pendingText, nil
	}
}

// idemFor is the idempotency key of one call. A consult's key is derived from what it says, so the
// worker asking the same thing again (after "pending, retry" because the daemon was restarting, or
// after a pending answer) finds the consult it already made instead of creating a twin. Every
// other call gets a fresh key.
func idemFor(name string, args map[string]any) string {
	if name != "consult_manager" {
		return id.New()
	}
	raw, _ := json.Marshal(args) // map keys are sorted: the same arguments give the same bytes
	sum := sha256.Sum256(raw)
	return "consult-" + hex.EncodeToString(sum[:12])
}

// workTools builds the function that lists a session's tools. The daemon generates the schemas of
// submit_plan_graph and answer_worker from the rubrics recorded on the session's work item, so
// they match what grading and the gate check. When the daemon cannot be reached the shipped
// schemas are listed: calls are checked by the daemon against the recorded rubrics anyway.
func workTools(role, session, token string, do func(method, path string, in, out any) error, attempts int, wait time.Duration) func() any {
	return func() any {
		for i := 0; i < attempts; i++ {
			if i > 0 {
				time.Sleep(wait)
			}
			var reply struct {
				Tools []work.ToolSpec `json:"tools"`
			}
			if err := do(http.MethodPost, "/v1/work/tools", map[string]any{"session": session, "token": token}, &reply); err == nil && len(reply.Tools) > 0 {
				return reply.Tools
			}
		}
		return work.ToolsFor(role)
	}
}

// workMCPServer is the work server for one session, reading from in and writing to out. tools lists
// the tools; nil lists the shipped ones for the role.
func workMCPServer(role string, forward func(string, map[string]any) (any, error), tools func() any) mcpserve.Server {
	if tools == nil {
		tools = func() any { return work.ToolsFor(role) }
	}
	return mcpserve.Server{
		Name:         "aimessage-work",
		Instructions: work.Instructions,
		PlainText:    true,
		Tools:        tools,
		Call:         forward,
	}
}

// workMCP runs `aimessage work-mcp`: the MCP server of a work session, which forwards every call
// to the daemon.
func workMCP() int {
	session, token, role := os.Getenv("AIMESSAGE_SESSION"), os.Getenv(envWorkToken), os.Getenv(envWorkRole)
	if session == "" || token == "" {
		fmt.Fprintln(os.Stderr, "work-mcp runs inside a work session: AIMESSAGE_SESSION and "+envWorkToken+" are not set")
		return 1
	}
	if err := paths.Ensure(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if role == "" {
		role = work.RoleManager
	}
	forward := workForward(session, token, client.Do, 3, 700*time.Millisecond)
	tools := workTools(role, session, token, client.Do, 3, 400*time.Millisecond)
	if err := workMCPServer(role, forward, tools).Serve(os.Stdin, io.Writer(os.Stdout)); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}
