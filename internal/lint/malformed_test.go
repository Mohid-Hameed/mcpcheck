package lint

import (
	"strings"
	"testing"
)

func TestNonObjectSchemasReportRootType(t *testing.T) {
	for name, schema := range map[string]string{
		"string": `"object"`,
		"array":  `[]`,
		"number": `7`,
		"bool":   `true`,
	} {
		t.Run(name, func(t *testing.T) {
			got := rulesOf(Check([]Tool{tool("t", schema)}))
			if !strings.Contains(strings.Join(got, ","), "schema-root-type") {
				t.Errorf("rules = %v, want schema-root-type", got)
			}
		})
	}
}

func TestWrongTypedKeywordDoesNotHideValidRootType(t *testing.T) {
	for name, schema := range map[string]string{
		"required entry not a string": `{"type":"object","required":[1]}`,
		"properties is a string":      `{"type":"object","properties":"x"}`,
	} {
		t.Run(name, func(t *testing.T) {
			for _, f := range Check([]Tool{tool("t", schema)}) {
				if f.Rule == "schema-root-type" {
					t.Errorf("root type is object but got %+v", f)
				}
			}
		})
	}
}

func TestNameWithTrailingNewlineIsInvalid(t *testing.T) {
	got := rulesOf(Check([]Tool{tool("abc\n", `{"type":"object"}`)}))
	if !strings.Contains(strings.Join(got, ","), "name-invalid") {
		t.Errorf("rules = %v, want name-invalid", got)
	}
}

func TestNilToolsYieldNoFindings(t *testing.T) {
	if got := Check(nil); len(got) != 0 {
		t.Errorf("findings = %v", got)
	}
}
