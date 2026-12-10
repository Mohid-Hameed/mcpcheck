package report

import (
	"bytes"
	"errors"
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
