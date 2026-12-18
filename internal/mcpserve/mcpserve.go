// Package mcpserve is the stdio JSON-RPC loop of an MCP server, shared by aimessage's memory and
// work servers. A server is a name, instructions, a tool list and a function that runs a call.
package mcpserve

import (
	"bufio"
	"encoding/json"
	"io"
	"strings"
)

// Server describes one MCP server.
type Server struct {
	// Name and Instructions are reported on initialize.
	Name         string
	Instructions string
	// Tools returns the tool list (any JSON-encodable value).
	Tools func() any
	// Call runs one tool call. Its error becomes an isError tool result.
	Call func(name string, args map[string]any) (any, error)
	// Prepare, when set, is given the arguments of every call before Call (to add the session id).
	Prepare func(args map[string]any)
	// PlainText makes a string result go out as is instead of JSON encoded.
	PlainText bool
}

// Serve speaks MCP over in and out until in ends.
func (s Server) Serve(in io.Reader, out io.Writer) error {
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	enc := json.NewEncoder(out)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var req struct {
			JSONRPC string         `json:"jsonrpc"`
			ID      any            `json:"id"`
			Method  string         `json:"method"`
			Params  map[string]any `json:"params"`
		}
		if json.Unmarshal([]byte(line), &req) != nil {
			continue
		}
		if req.ID == nil && req.Method != "" {
			continue
		}
		var result any
		var rpcErr any
		switch req.Method {
		case "initialize":
			result = map[string]any{
				"protocolVersion": "2024-11-05",
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": s.Name, "version": "1.0.0"},
				"instructions":    s.Instructions,
			}
		case "tools/list":
			result = map[string]any{"tools": s.Tools()}
		case "tools/call":
			name, _ := req.Params["name"].(string)
			args, _ := req.Params["arguments"].(map[string]any)
			if args == nil {
				args = map[string]any{}
			}
			if s.Prepare != nil {
				s.Prepare(args)
			}
			value, err := s.Call(name, args)
			if err != nil {
				result = map[string]any{"isError": true, "content": []any{map[string]any{"type": "text", "text": err.Error()}}}
			} else {
				text, isString := value.(string)
				if !(s.PlainText && isString) {
					raw, _ := json.Marshal(value)
					text = string(raw)
				}
				result = map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}}
			}
		case "ping":
			result = map[string]any{}
		default:
			if req.ID == nil {
				continue
			}
			rpcErr = map[string]any{"code": -32601, "message": "method not found"}
		}
		resp := map[string]any{"jsonrpc": "2.0", "id": req.ID}
		if rpcErr != nil {
			resp["error"] = rpcErr
		} else {
			resp["result"] = result
		}
		if err := enc.Encode(resp); err != nil {
			return err
		}
	}
	if err := sc.Err(); err != nil && err != io.EOF {
		return err
	}
	return nil
}
