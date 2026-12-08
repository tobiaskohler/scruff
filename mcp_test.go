package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func mcpExchange(t *testing.T, msgs ...string) []map[string]any {
	t.Helper()
	var out, errb bytes.Buffer
	runMCP(strings.NewReader(strings.Join(msgs, "\n")+"\n"), &out, &errb)
	var res []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("not JSON: %q", l)
		}
		res = append(res, m)
	}
	return res
}

func toolText(t *testing.T, m map[string]any) (string, bool) {
	t.Helper()
	r := m["result"].(map[string]any)
	c := r["content"].([]any)[0].(map[string]any)
	return c["text"].(string), r["isError"].(bool)
}

func TestMCPHandshakeAndTools(t *testing.T) {
	res := mcpExchange(t,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"nope"}`)
	if len(res) != 4 {
		t.Fatalf("want 4 answers (no answer to a notification), got %d", len(res))
	}
	init := res[0]["result"].(map[string]any)
	if init["protocolVersion"] != "2025-06-18" || !strings.Contains(init["instructions"].(string), "never proof that cron runs it") {
		t.Errorf("initialize: %v", init)
	}
	tools := res[1]["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 2 || tools[0].(map[string]any)["name"] != "find_clocks" || tools[1].(map[string]any)["name"] != "check_period" {
		t.Errorf("tools: %v", tools)
	}
	if res[2]["result"].(map[string]any)["resultType"] != "complete" {
		t.Errorf("modern request without resultType")
	}
	if res[3]["error"].(map[string]any)["code"] != -32601.0 {
		t.Errorf("unknown method: %v", res[3])
	}
}

func TestMCPFindAndCheck(t *testing.T) {
	res := mcpExchange(t,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"find_clocks","arguments":{"path":"examples/two_schedules.log"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"check_period","arguments":{"path":"examples/noise.log","period":"5m"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"find_clocks","arguments":{"lines":["2026-12-01T10:00:00Z a","2026-12-01T10:05:00Z b"]}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"find_clocks","arguments":{}}}`)
	var a struct {
		Clocks []map[string]any `json:"clocks"`
		Notes  []string         `json:"notes"`
	}
	text, isErr := toolText(t, res[0])
	json.Unmarshal([]byte(text), &a)
	if isErr || len(a.Clocks) != 1 || a.Clocks[0]["cron"] != "0,10 * * * *" || a.Clocks[0]["query"] != "examples/two_schedules.log" {
		t.Errorf("find_clocks: %s", text)
	}
	text, _ = toolText(t, res[1])
	a.Clocks, a.Notes = nil, nil
	json.Unmarshal([]byte(text), &a)
	if len(a.Clocks) != 1 || a.Clocks[0]["status"] != "no_clock" || len(a.Notes) == 0 || !strings.Contains(a.Notes[0], "no clock at 5 min") {
		t.Errorf("check_period on noise: %s", text)
	}
	text, _ = toolText(t, res[2])
	if !strings.Contains(text, `"status": "unusable"`) || !strings.Contains(text, "only 2 timestamps") {
		t.Errorf("two lines: %s", text)
	}
	if text, isErr := toolText(t, res[3]); !isErr || !strings.Contains(text, "give the events as path, lines or text") {
		t.Errorf("no input: %s", text)
	}
}
