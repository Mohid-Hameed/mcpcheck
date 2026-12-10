package report

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/mohidhameed/mcpcheck/internal/lint"
)

func render(t *testing.T, r Result) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Text(&buf, r); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func TestTextCleanResult(t *testing.T) {
	r := Result{
		Server: Server{Name: "fakemcp", Version: "0.1.0", ProtocolVersion: "2025-06-18"},
		Tools:  []string{"echo", "add"},
	}
	want := "server: fakemcp 0.1.0 (protocol 2025-06-18)\n" +
		"handshake ok: 2 tools\n" +
		"  - echo\n" +
		"  - add\n" +
		"0 errors, 0 warnings\n"
	if got := render(t, r); got != want {
		t.Errorf("got:\n%q\nwant:\n%q", got, want)
	}
}

func TestTextFindingsAndCounts(t *testing.T) {
	r := Result{
		Server: Server{Name: "s", Version: "1", ProtocolVersion: "p"},
		Tools:  []string{"bad\nname"},
		Findings: []lint.Finding{
			{Level: lint.LevelError, Rule: "name-format", Tool: "bad\nname", Message: "invalid"},
			{Level: lint.LevelWarning, Rule: "description", Tool: "ok", Message: "missing"},
		},
	}
	want := "server: s 1 (protocol p)\n" +
		"handshake ok: 1 tools\n" +
		"  - \"bad\\nname\"\n" +
		"error name-format \"bad\\nname\": invalid\n" +
		"warning description ok: missing\n" +
		"1 errors, 1 warnings\n"
	if got := render(t, r); got != want {
		t.Errorf("got:\n%q\nwant:\n%q", got, want)
	}
}

func TestTextFailure(t *testing.T) {
	tests := []struct {
		name    string
		failure Failure
		want    string
	}{
		{
			name:    "step only",
			failure: Failure{Step: "tools/list", Reason: "timed out after 1s"},
			want:    "handshake failed at tools/list: timed out after 1s\n",
		},
		{
			name:    "no step",
			failure: Failure{Reason: "boom"},
			want:    "handshake failed: boom\n",
		},
		{
			name: "stdout and stderr",
			failure: Failure{
				Step: "initialize", Reason: "connection closed",
				SkippedStdout: []string{"hello"},
				Stderr:        []string{"a", "b"},
			},
			want: "handshake failed at initialize: connection closed\n" +
				"non-JSON stdout lines (1):\n  hello\n" +
				"last 2 stderr lines:\n  a\n  b\n",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := render(t, Result{Failure: &tc.failure}); got != tc.want {
				t.Errorf("got:\n%q\nwant:\n%q", got, tc.want)
			}
		})
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestTextReturnsWriteError(t *testing.T) {
	if err := Text(failingWriter{}, Result{}); err == nil {
		t.Error("expected write error for ok result")
	}
	if err := Text(failingWriter{}, Result{Failure: &Failure{Reason: "x"}}); err == nil {
		t.Error("expected write error for failure result")
	}
}

func TestExitCode(t *testing.T) {
	warning := lint.Finding{Level: lint.LevelWarning}
	failing := lint.Finding{Level: lint.LevelError}
	tests := []struct {
		name string
		r    Result
		want int
	}{
		{"clean", Result{}, ExitOK},
		{"warnings only", Result{Findings: []lint.Finding{warning}}, ExitOK},
		{"error", Result{Findings: []lint.Finding{warning, failing}}, ExitErrors},
		{"failure", Result{Failure: &Failure{Reason: "x"}}, ExitUnable},
		{"failure wins over findings", Result{Failure: &Failure{}, Findings: []lint.Finding{failing}}, ExitUnable},
	}
	for _, tc := range tests {
		if got := ExitCode(tc.r); got != tc.want {
			t.Errorf("%s: got %d, want %d", tc.name, got, tc.want)
		}
	}
}

func decodeJSON(t *testing.T, r Result) map[string]any {
	t.Helper()
	var buf bytes.Buffer
	if err := JSON(&buf, r); err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
		t.Fatalf("invalid JSON %q: %v", buf.String(), err)
	}
	return decoded
}

func TestJSONOkResult(t *testing.T) {
	got := decodeJSON(t, Result{
		Server:   Server{Name: "fakemcp", Version: "0.1.0", ProtocolVersion: "2025-06-18"},
		Tools:    []string{"echo", "add"},
		Findings: []lint.Finding{{Level: lint.LevelWarning, Rule: "description", Tool: "add", Message: "missing"}},
	})
	want := map[string]any{
		"ok":     true,
		"server": map[string]any{"name": "fakemcp", "version": "0.1.0", "protocolVersion": "2025-06-18"},
		"tools":  []any{"echo", "add"},
		"findings": []any{map[string]any{
			"level": "warning", "rule": "description", "tool": "add", "message": "missing",
		}},
		"failure": nil,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v\nwant %v", got, want)
	}
}

func TestJSONEmptyListsAreArrays(t *testing.T) {
	got := decodeJSON(t, Result{})
	if !reflect.DeepEqual(got["tools"], []any{}) || !reflect.DeepEqual(got["findings"], []any{}) {
		t.Errorf("tools=%v findings=%v, want empty arrays", got["tools"], got["findings"])
	}
}

func TestJSONLintErrorResult(t *testing.T) {
	got := decodeJSON(t, Result{
		Tools:    []string{"x"},
		Findings: []lint.Finding{{Level: lint.LevelError, Rule: "name-format", Tool: "x", Message: "bad"}},
	})
	if got["ok"] != false {
		t.Errorf("ok = %v, want false", got["ok"])
	}
	if got["failure"] != nil {
		t.Errorf("failure = %v, want null", got["failure"])
	}
	findings := got["findings"].([]any)
	if len(findings) != 1 || findings[0].(map[string]any)["level"] != "error" {
		t.Errorf("findings = %v", findings)
	}
}

func TestJSONHandshakeFailure(t *testing.T) {
	got := decodeJSON(t, Result{Failure: &Failure{
		Step: "tools/list", Reason: "timed out", SkippedStdout: []string{"Starting server..."}, Stderr: []string{"boom"},
	}})
	want := map[string]any{"step": "tools/list", "reason": "timed out", "skippedStdout": []any{"Starting server..."}, "stderr": []any{"boom"}}
	if got["ok"] != false || !reflect.DeepEqual(got["failure"], want) {
		t.Errorf("ok=%v failure=%v, want false and %v", got["ok"], got["failure"], want)
	}
}

func TestJSONUsesTwoSpaceIndent(t *testing.T) {
	var buf bytes.Buffer
	if err := JSON(&buf, Result{}); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(buf.String(), "{\n  \"ok\": true,\n") {
		t.Errorf("unexpected layout: %q", buf.String())
	}
}

func TestJSONReturnsWriteError(t *testing.T) {
	if err := JSON(failingWriter{}, Result{}); err == nil {
		t.Error("expected write error")
	}
}
