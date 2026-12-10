package lint

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

const okSchema = `{"type":"object","properties":{"q":{"type":"string"}},"required":["q"]}`

func tool(name, schema string) Tool {
	return Tool{Name: name, InputSchema: json.RawMessage(schema)}
}

func TestCheckRules(t *testing.T) {
	tests := []struct {
		name  string
		tools []Tool
		want  []Finding // Message is matched by substring
	}{
		{"clean tool", []Tool{tool("search", okSchema)}, nil},
		{"no tools", nil, nil},
		{"name with space", []Tool{tool("bad name", okSchema)},
			[]Finding{{LevelError, "name-invalid", "bad name", "bad name"}}},
		{"empty name", []Tool{tool("", okSchema)},
			[]Finding{{LevelError, "name-invalid", "", "must match"}}},
		{"name of 65 chars", []Tool{tool(strings.Repeat("a", 65), okSchema)},
			[]Finding{{LevelError, "name-invalid", strings.Repeat("a", 65), "must match"}}},
		{"name of 64 chars", []Tool{tool(strings.Repeat("a", 64), okSchema)}, nil},
		{"name with dash and underscore", []Tool{tool("a-b_C9", okSchema)}, nil},
		{"duplicate name", []Tool{tool("a", okSchema), tool("a", okSchema)},
			[]Finding{{LevelError, "duplicate-name", "a", "more than one"}}},
		{"three of a kind reports each extra", []Tool{tool("a", okSchema), tool("a", okSchema), tool("a", okSchema)},
			[]Finding{
				{LevelError, "duplicate-name", "a", "more than one"},
				{LevelError, "duplicate-name", "a", "more than one"},
			}},
		{"schema absent", []Tool{{Name: "a"}},
			[]Finding{{LevelError, "schema-missing", "a", "no inputSchema"}}},
		{"schema null", []Tool{tool("a", `null`)},
			[]Finding{{LevelError, "schema-missing", "a", "no inputSchema"}}},
		{"root type string", []Tool{tool("a", `{"type":"string"}`)},
			[]Finding{{LevelError, "schema-root-type", "a", `got "string"`}}},
		{"root type absent", []Tool{tool("a", `{"properties":{}}`)},
			[]Finding{{LevelError, "schema-root-type", "a", "got missing"}}},
		{"schema is not an object", []Tool{tool("a", `"object"`)},
			[]Finding{{LevelError, "schema-root-type", "a", "not a valid object schema"}}},
		{"required key not in properties", []Tool{tool("a", `{"type":"object","properties":{"q":{}},"required":["q","limit"]}`)},
			[]Finding{{LevelError, "required-unknown", "a", `"limit"`}}},
		{"required without properties", []Tool{tool("a", `{"type":"object","required":["q"]}`)},
			[]Finding{{LevelError, "required-unknown", "a", `"q"`}}},
		{"several problems on one tool", []Tool{tool("bad name", `{"type":"string","required":["x"]}`)},
			[]Finding{
				{LevelError, "name-invalid", "bad name", "must match"},
				{LevelError, "schema-root-type", "bad name", `got "string"`},
				{LevelError, "required-unknown", "bad name", `"x"`},
			}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Check(tt.tools)
			if len(got) != len(tt.want) {
				t.Fatalf("got %d findings %+v, want %d", len(got), got, len(tt.want))
			}
			for i, want := range tt.want {
				g := got[i]
				if g.Level != want.Level || g.Rule != want.Rule || g.Tool != want.Tool {
					t.Errorf("finding %d = %+v, want level/rule/tool %+v", i, g, want)
				}
				if !strings.Contains(g.Message, want.Message) {
					t.Errorf("finding %d message %q does not contain %q", i, g.Message, want.Message)
				}
			}
		})
	}
}

func TestCheckKeepsToolOrder(t *testing.T) {
	got := Check([]Tool{{Name: "b"}, {Name: "a"}})
	var order []string
	for _, f := range got {
		order = append(order, f.Tool)
	}
	if want := []string{"b", "a"}; !reflect.DeepEqual(order, want) {
		t.Errorf("order = %v, want %v", order, want)
	}
}
