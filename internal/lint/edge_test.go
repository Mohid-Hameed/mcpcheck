package lint

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func rulesOf(findings []Finding) []string {
	var rules []string
	for _, f := range findings {
		rules = append(rules, f.Rule)
	}
	return rules
}

func TestNameEdgeCasesAreInvalid(t *testing.T) {
	for _, name := range []string{"tool\n", "\ntool", "café", "ツール", "a.b", "a b", " a", "a\x00", "ｔool"} {
		t.Run(fmt.Sprintf("%q", name), func(t *testing.T) {
			got := Check([]Tool{tool(name, okSchema)})
			if len(got) != 1 || got[0].Rule != "name-invalid" || got[0].Level != LevelError {
				t.Errorf("Check(%q) = %+v, want one name-invalid error", name, got)
			}
		})
	}
}

func TestWhitespaceOnlySchemaIsMissing(t *testing.T) {
	got := Check([]Tool{{Name: "a", Description: "d", InputSchema: json.RawMessage(" \n\t ")}})
	if len(got) != 1 || got[0].Rule != "schema-missing" {
		t.Errorf("got %+v, want one schema-missing", got)
	}
}

func TestEmptyObjectSchemaOnlyFailsRootType(t *testing.T) {
	got := Check([]Tool{tool("a", `{}`)})
	if len(got) != 1 || got[0].Rule != "schema-root-type" {
		t.Errorf("got %+v, want one schema-root-type", got)
	}
}

func TestArrayPropertyStillCheckedWhenDescriptionIsNotAString(t *testing.T) {
	got := Check([]Tool{tool("a", `{"type":"object","properties":{"tags":{"type":"array","description":123}}}`)})
	want := map[string]bool{"array-unbounded": true, "description-missing": true}
	if len(got) != 2 || !want[got[0].Rule] || !want[got[1].Rule] || got[0].Rule == got[1].Rule {
		t.Errorf("got %+v, want array-unbounded and description-missing", got)
	}
}

func TestUnicodePropertyNamesAreReportedVerbatim(t *testing.T) {
	got := Check([]Tool{tool("a", `{"type":"object","properties":{"名前":{"type":"string"}},"required":["名前","naïve"]}`)})
	rules := strings.Join(rulesOf(got), ",")
	if rules != "description-missing,required-unknown" {
		t.Fatalf("rules = %s, want description-missing,required-unknown", rules)
	}
	if !strings.Contains(got[0].Message, "名前") || !strings.Contains(got[1].Message, "naïve") {
		t.Errorf("messages lost unicode: %+v", got)
	}
}

func TestManyToolsWithOneDuplicateAmongThem(t *testing.T) {
	var tools []Tool
	for i := 0; i < 2000; i++ {
		tools = append(tools, tool(fmt.Sprintf("tool_%d", i), okSchema))
	}
	tools = append(tools, tool("tool_1999", okSchema))
	got := Check(tools)
	if len(got) != 1 || got[0].Rule != "duplicate-name" || got[0].Tool != "tool_1999" {
		t.Errorf("got %d findings %+v, want one duplicate-name for tool_1999", len(got), got)
	}
}

func TestDuplicateNamesSortTogetherWithOtherTools(t *testing.T) {
	got := Check([]Tool{
		tool("b", okSchema),
		{Name: "a", InputSchema: json.RawMessage(okSchema)},
		tool("b", okSchema),
		tool("", okSchema),
	})
	var order []string
	for _, f := range got {
		order = append(order, f.Tool+"|"+f.Rule)
	}
	want := "|name-invalid,a|description-missing,b|duplicate-name"
	if strings.Join(order, ",") != want {
		t.Errorf("order = %v, want %s", order, want)
	}
}
