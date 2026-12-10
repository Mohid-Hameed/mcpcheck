package lint

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

const okSchema = `{"type":"object","properties":{"q":{"type":"string","description":"query"}},"required":["q"]}`

func tool(name, schema string) Tool {
	return Tool{Name: name, Description: "does a thing", InputSchema: json.RawMessage(schema)}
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
		{"schema absent", []Tool{{Name: "a", Description: "d"}},
			[]Finding{{LevelError, "schema-missing", "a", "no inputSchema"}}},
		{"schema null", []Tool{tool("a", `null`)},
			[]Finding{{LevelError, "schema-missing", "a", "no inputSchema"}}},
		{"root type string", []Tool{tool("a", `{"type":"string"}`)},
			[]Finding{{LevelError, "schema-root-type", "a", `got "string"`}}},
		{"root type absent", []Tool{tool("a", `{"properties":{}}`)},
			[]Finding{{LevelError, "schema-root-type", "a", "got missing"}}},
		{"schema is not an object", []Tool{tool("a", `"object"`)},
			[]Finding{{LevelError, "schema-root-type", "a", "not a valid object schema"}}},
		{"required key not in properties", []Tool{tool("a", `{"type":"object","properties":{"q":{"description":"query"}},"required":["q","limit"]}`)},
			[]Finding{{LevelError, "required-unknown", "a", `"limit"`}}},
		{"required without properties", []Tool{tool("a", `{"type":"object","required":["q"]}`)},
			[]Finding{{LevelError, "required-unknown", "a", `"q"`}}},
		{"description missing on tool", []Tool{{Name: "a", InputSchema: json.RawMessage(okSchema)}},
			[]Finding{{LevelWarning, "description-missing", "a", "tool has no description"}}},
		{"description blank on tool", []Tool{{Name: "a", Description: "  ", InputSchema: json.RawMessage(okSchema)}},
			[]Finding{{LevelWarning, "description-missing", "a", "tool has no description"}}},
		{"description missing on property", []Tool{tool("a", `{"type":"object","properties":{"q":{"type":"string"}}}`)},
			[]Finding{{LevelWarning, "description-missing", "a", `property "q"`}}},
		{"property that is not an object", []Tool{tool("a", `{"type":"object","properties":{"q":true}}`)},
			[]Finding{{LevelWarning, "description-missing", "a", `property "q"`}}},
		{"nested property description is not required", []Tool{tool("a", `{"type":"object","properties":{"o":{"type":"object","description":"d","properties":{"x":{}}}}}`)}, nil},
		{"array without maxItems", []Tool{tool("a", `{"type":"object","properties":{"tags":{"type":"array","description":"d"}}}`)},
			[]Finding{{LevelWarning, "array-unbounded", "a", `"tags"`}}},
		{"array with maxItems", []Tool{tool("a", `{"type":"object","properties":{"tags":{"type":"array","description":"d","maxItems":10}}}`)}, nil},
		{"array with maxItems zero", []Tool{tool("a", `{"type":"object","properties":{"tags":{"type":"array","description":"d","maxItems":0}}}`)}, nil},
		{"array with null maxItems", []Tool{tool("a", `{"type":"object","properties":{"tags":{"type":"array","description":"d","maxItems":null}}}`)},
			[]Finding{{LevelWarning, "array-unbounded", "a", `"tags"`}}},
		{"properties is not an object", []Tool{tool("a", `{"type":"object","properties":[],"required":["q"]}`)},
			[]Finding{{LevelError, "schema-properties-type", "a", "properties must be an object"}}},
		{"required is not an array", []Tool{tool("a", `{"type":"object","properties":{"q":{"description":"d"}},"required":"q"}`)},
			[]Finding{{LevelError, "schema-required-type", "a", "required must be an array"}}},
		{"null properties and required are absent", []Tool{tool("a", `{"type":"object","properties":null,"required":null}`)}, nil},
		{"nullable array without maxItems", []Tool{tool("a", `{"type":"object","properties":{"tags":{"type":["array","null"],"description":"d"}}}`)},
			[]Finding{{LevelWarning, "array-unbounded", "a", `"tags"`}}},
		{"warnings are not reported for an invalid schema", []Tool{tool("a", `"object"`)},
			[]Finding{{LevelError, "schema-root-type", "a", "not a valid object schema"}}},
		{"several problems on one tool", []Tool{tool("bad name", `{"type":"string","required":["x"]}`)},
			[]Finding{
				{LevelError, "name-invalid", "bad name", "must match"},
				{LevelError, "required-unknown", "bad name", `"x"`},
				{LevelError, "schema-root-type", "bad name", `got "string"`},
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

func TestCheckSortsByToolThenRule(t *testing.T) {
	got := Check([]Tool{
		tool("b", `{"type":"string"}`),
		{Name: "a", InputSchema: json.RawMessage(`{"type":"object","properties":{"z":{"type":"array"},"y":{}}}`)},
	})
	var order []string
	for _, f := range got {
		order = append(order, f.Tool+" "+f.Rule)
	}
	want := []string{
		"a array-unbounded",
		"a description-missing",
		"a description-missing",
		"a description-missing",
		"b schema-root-type",
	}
	if !reflect.DeepEqual(order, want) {
		t.Errorf("order = %v, want %v", order, want)
	}
}

func TestCheckListsPropertiesInNameOrder(t *testing.T) {
	got := Check([]Tool{tool("a", `{"type":"object","properties":{"c":{},"a":{},"b":{}}}`)})
	for i, name := range []string{`"a"`, `"b"`, `"c"`} {
		if !strings.Contains(got[i].Message, name) {
			t.Errorf("finding %d message %q does not mention %s", i, got[i].Message, name)
		}
	}
}
