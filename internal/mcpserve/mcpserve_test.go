package mcpserve

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func roundTrip(t *testing.T, s Server, lines ...string) []map[string]any {
	t.Helper()
	var out bytes.Buffer
	if err := s.Serve(strings.NewReader(strings.Join(lines, "\n")+"\n"), &out); err != nil {
		t.Fatal(err)
	}
	var replies []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if l == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("%q: %v", l, err)
		}
		replies = append(replies, m)
	}
	return replies
}

func text(r map[string]any) string {
	res := r["result"].(map[string]any)
	return res["content"].([]any)[0].(map[string]any)["text"].(string)
}

func TestServeSpeaksMCP(t *testing.T) {
	var gotName string
	var gotArgs map[string]any
	s := Server{
		Name: "test-server", Instructions: "be nice",
		Tools:   func() any { return []map[string]any{{"name": "echo"}} },
		Prepare: func(a map[string]any) { a["session"] = "S1" },
		Call: func(name string, args map[string]any) (any, error) {
			gotName, gotArgs = name, args
			if name == "boom" {
				return nil, errors.New("it broke")
			}
			if name == "plain" {
				return "just words", nil
			}
			return map[string]any{"ok": true}, nil
		},
	}
	r := roundTrip(t, s,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`not json`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"echo","arguments":{"a":1}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"boom"}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"plain"}}`,
		`{"jsonrpc":"2.0","id":6,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":7,"method":"nope"}`,
	)
	if len(r) != 7 {
		t.Fatalf("a notification and garbage get no reply: %d replies", len(r))
	}
	info := r[0]["result"].(map[string]any)
	if info["serverInfo"].(map[string]any)["name"] != "test-server" || info["instructions"] != "be nice" || info["protocolVersion"] != "2024-11-05" {
		t.Fatalf("%v", info)
	}
	if len(r[1]["result"].(map[string]any)["tools"].([]any)) != 1 {
		t.Fatalf("%v", r[1])
	}
	if gotName != "plain" || gotArgs["session"] != "S1" {
		t.Fatalf("Prepare must add the session: %v %v", gotName, gotArgs)
	}
	if text(r[2]) != `{"ok":true}` {
		t.Fatalf("%s", text(r[2]))
	}
	if r[3]["result"].(map[string]any)["isError"] != true || text(r[3]) != "it broke" {
		t.Fatalf("%v", r[3])
	}
	if text(r[4]) != `"just words"` {
		t.Fatalf("strings are JSON encoded unless PlainText: %s", text(r[4]))
	}
	if r[6]["error"].(map[string]any)["code"] != float64(-32601) {
		t.Fatalf("%v", r[6])
	}
	s.PlainText = true
	r = roundTrip(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"plain"}}`)
	if text(r[0]) != "just words" {
		t.Fatalf("%s", text(r[0]))
	}
}
