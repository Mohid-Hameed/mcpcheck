package report

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/mohidhameed/mcpcheck/internal/lint"
)

func renderJSON(t *testing.T, r Result) (string, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	if err := JSON(&buf, r); err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, buf.String())
	}
	return buf.String(), decoded
}

func TestJSONEmptyResultUsesEmptyArraysNotNull(t *testing.T) {
	raw, decoded := renderJSON(t, Result{})
	for _, key := range []string{"tools", "findings"} {
		if list, ok := decoded[key].([]any); !ok || len(list) != 0 {
			t.Errorf("%s = %#v, want empty array\n%s", key, decoded[key], raw)
		}
	}
	if decoded["failure"] != nil {
		t.Errorf("failure = %#v, want null", decoded["failure"])
	}
	if decoded["ok"] != true {
		t.Errorf("ok = %v, want true for a result with no tools and no findings", decoded["ok"])
	}
}

func TestJSONFailureWithoutStderrOrStepKeepsKeys(t *testing.T) {
	raw, decoded := renderJSON(t, Result{Failure: &Failure{Reason: "boom"}})
	failure, ok := decoded["failure"].(map[string]any)
	if !ok {
		t.Fatalf("failure missing:\n%s", raw)
	}
	if stderr, ok := failure["stderr"].([]any); !ok || len(stderr) != 0 {
		t.Errorf("stderr = %#v, want empty array", failure["stderr"])
	}
	if step, ok := failure["step"].(string); !ok || step != "" {
		t.Errorf("step = %#v, want empty string present", failure["step"])
	}
	if decoded["ok"] != false {
		t.Errorf("ok = %v, want false", decoded["ok"])
	}
}

func TestJSONRoundTripsUnusualCharacters(t *testing.T) {
	names := []string{"", " ", "naïve-工具-🔧", "line\nbreak", "tab\there", "quote\"back\\slash", "<&>", "nul\x00byte"}
	var findings []lint.Finding
	for _, name := range names {
		findings = append(findings, lint.Finding{Level: lint.LevelWarning, Rule: "r", Tool: name, Message: "m " + name})
	}
	_, decoded := renderJSON(t, Result{Tools: names, Findings: findings})

	gotTools := decoded["tools"].([]any)
	if len(gotTools) != len(names) {
		t.Fatalf("got %d tools, want %d", len(gotTools), len(names))
	}
	for i, name := range names {
		if gotTools[i] != name {
			t.Errorf("tool %d = %q, want %q", i, gotTools[i], name)
		}
		finding := decoded["findings"].([]any)[i].(map[string]any)
		if finding["tool"] != name || finding["message"] != "m "+name {
			t.Errorf("finding %d = %v, want tool %q", i, finding, name)
		}
	}
}

func TestJSONKeepsDuplicateToolsAndFindingOrder(t *testing.T) {
	findings := []lint.Finding{
		{Level: lint.LevelError, Rule: "z", Tool: "dup", Message: "first"},
		{Level: lint.LevelError, Rule: "a", Tool: "dup", Message: "second"},
		{Level: lint.LevelWarning, Rule: "a", Tool: "dup", Message: "third"},
	}
	_, decoded := renderJSON(t, Result{Tools: []string{"dup", "dup", "a"}, Findings: findings})
	if got := decoded["tools"]; !reflect.DeepEqual(got, []any{"dup", "dup", "a"}) {
		t.Errorf("tools = %v", got)
	}
	for i, want := range []string{"first", "second", "third"} {
		if got := decoded["findings"].([]any)[i].(map[string]any)["message"]; got != want {
			t.Errorf("finding %d message = %v, want %s", i, got, want)
		}
	}
}

func TestJSONManyToolsAndLongMessage(t *testing.T) {
	tools := make([]string, 20000)
	for i := range tools {
		tools[i] = fmt.Sprintf("tool_%d", i)
	}
	long := strings.Repeat("x", 1<<20)
	_, decoded := renderJSON(t, Result{
		Tools:    tools,
		Findings: []lint.Finding{{Level: lint.LevelWarning, Rule: "r", Tool: "t", Message: long}},
	})
	if got := len(decoded["tools"].([]any)); got != len(tools) {
		t.Errorf("got %d tools, want %d", got, len(tools))
	}
	if got := decoded["findings"].([]any)[0].(map[string]any)["message"]; got != long {
		t.Error("long message was altered")
	}
}

func TestJSONIsTwoSpaceIndentedWithTrailingNewline(t *testing.T) {
	raw, _ := renderJSON(t, Result{
		Server: Server{Name: "s", Version: "1", ProtocolVersion: "p"},
		Tools:  []string{"a"},
	})
	if !strings.HasSuffix(raw, "}\n") {
		t.Errorf("want output to end with a closing brace and newline, got %q", raw)
	}
	for _, want := range []string{"\n  \"ok\": true,", "\n  \"tools\": [\n    \"a\"\n  ]"} {
		if !strings.Contains(raw, want) {
			t.Errorf("missing %q in\n%s", want, raw)
		}
	}
}

func TestWarningsOnlyIsOKAndErrorAmongWarningsIsNot(t *testing.T) {
	warning := lint.Finding{Level: lint.LevelWarning, Rule: "r", Tool: "t", Message: "m"}
	errorFinding := lint.Finding{Level: lint.LevelError, Rule: "r", Tool: "t", Message: "m"}

	warnings := Result{Findings: []lint.Finding{warning, warning}}
	_, decoded := renderJSON(t, warnings)
	if decoded["ok"] != true || ExitCode(warnings) != ExitOK {
		t.Error("warnings alone must be ok with exit 0")
	}
	mixed := Result{Findings: []lint.Finding{warning, warning, errorFinding}}
	_, decoded = renderJSON(t, mixed)
	if decoded["ok"] != false || ExitCode(mixed) != ExitErrors {
		t.Error("a trailing error must make ok false with exit 1")
	}
}

func TestFailureWinsOverErrorFindingsForExitCode(t *testing.T) {
	r := Result{
		Findings: []lint.Finding{{Level: lint.LevelError, Rule: "r", Tool: "t", Message: "m"}},
		Failure:  &Failure{Step: "initialize", Reason: "x"},
	}
	if got := ExitCode(r); got != ExitUnable {
		t.Errorf("ExitCode = %d, want %d", got, ExitUnable)
	}
}
