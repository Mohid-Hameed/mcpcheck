package lint

import (
	"strings"
	"testing"
)

func TestLoadToolsAcceptsEachShape(t *testing.T) {
	const toolJSON = `{"name":"echo","description":"Echo text","inputSchema":{"type":"object"}}`
	shapes := map[string]string{
		"bare array":       `[` + toolJSON + `]`,
		"result object":    `{"tools":[` + toolJSON + `]}`,
		"rpc response":     `{"jsonrpc":"2.0","id":2,"result":{"tools":[` + toolJSON + `]}}`,
		"leading spaces":   "\n  [" + toolJSON + "]\n",
		"next cursor kept": `{"tools":[` + toolJSON + `],"nextCursor":"abc"}`,
	}
	for name, input := range shapes {
		t.Run(name, func(t *testing.T) {
			tools, err := LoadTools(strings.NewReader(input))
			if err != nil {
				t.Fatalf("LoadTools: %v", err)
			}
			if len(tools) != 1 || tools[0].Name != "echo" || tools[0].Description != "Echo text" {
				t.Fatalf("tools = %+v", tools)
			}
			if string(tools[0].InputSchema) != `{"type":"object"}` {
				t.Errorf("inputSchema = %s", tools[0].InputSchema)
			}
		})
	}
}

func TestLoadToolsEmptyLists(t *testing.T) {
	for _, input := range []string{`[]`, `{"tools":[]}`, `{"tools":null}`, `{"result":{"tools":[]}}`} {
		tools, err := LoadTools(strings.NewReader(input))
		if err != nil || len(tools) != 0 {
			t.Errorf("%s: tools=%v err=%v", input, tools, err)
		}
	}
}

func TestLoadToolsErrors(t *testing.T) {
	tests := []struct {
		name, input, want string
	}{
		{"empty input", ``, "empty input"},
		{"whitespace only", " \n", "empty input"},
		{"invalid JSON", `{"tools": [`, "invalid JSON"},
		{"not JSON", `hello`, "invalid JSON"},
		{"trailing data", `[] []`, "unexpected data"},
		{"scalar", `42`, "expected an object or an array"},
		{"object without tools", `{"name":"x"}`, `no "tools" array`},
		{"result without tools", `{"result":{}}`, `no "tools" array`},
		{"result not an object", `{"result":5}`, "invalid result"},
		{"rpc error", `{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"nope"}}`, "JSON-RPC error"},
		{"tools not an array", `{"tools":{}}`, `invalid "tools" array`},
		{"tool not an object", `[1]`, `invalid "tools" array`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tools, err := LoadTools(strings.NewReader(tt.input))
			if err == nil {
				t.Fatalf("want error containing %q, got tools %v", tt.want, tools)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %q, want it to contain %q", err, tt.want)
			}
		})
	}
}
