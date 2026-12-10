package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func requireLintUsageFailure(t *testing.T, label string, code int, stdout, stderr string) {
	t.Helper()
	if code != 2 || stdout != "" || !strings.HasPrefix(stderr, "mcpcheck lint") {
		t.Errorf("%s: code %d, stdout %q, stderr %q", label, code, stdout, stderr)
	}
	if strings.Contains(stderr, "goroutine") || strings.Contains(stderr, "panic") {
		t.Errorf("%s: stderr looks like a stack trace: %q", label, stderr)
	}
}

func TestLintDirectoryAsFileExitsTwo(t *testing.T) {
	code, stdout, stderr := lintArgs(t.TempDir())
	requireLintUsageFailure(t, "directory", code, stdout, stderr)
}

func TestLintUnreadableFileExitsTwo(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read any file")
	}
	path := filepath.Join(t.TempDir(), "tools.json")
	if err := os.WriteFile(path, []byte(`[]`), 0o000); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := lintArgs(path)
	requireLintUsageFailure(t, "unreadable", code, stdout, stderr)
}

func TestLintTruncatedAndTrailingJSONExitsTwo(t *testing.T) {
	for _, content := range []string{
		`{"tools":[{"name":"a"`,
		`[{"name":"a"},`,
		`{"tools":[]} {"tools":[]}`,
		`[] garbage`,
		`{"tools":[]}}`,
	} {
		code, stdout, stderr := lintContent(t, content)
		requireLintUsageFailure(t, content, code, stdout, stderr)
	}
}

func TestLintWrongTypedToolsExitsTwo(t *testing.T) {
	for _, content := range []string{
		`{"tools":"x"}`,
		`{"tools":{}}`,
		`{"tools":[1,2]}`,
		`{"tools":[{"name":5}]}`,
		`{"result":{"tools":"x"}}`,
		`{"result":[]}`,
		`{"result":"ok"}`,
		`[{"name":["a"]}]`,
		`[{"name":"a","description":7}]`,
	} {
		code, stdout, stderr := lintContent(t, content)
		requireLintUsageFailure(t, content, code, stdout, stderr)
	}
}

func TestLintRPCErrorResponseExitsTwoWithMessage(t *testing.T) {
	code, stdout, stderr := lintContent(t, `{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"nope"}}`)
	requireLintUsageFailure(t, "rpc error", code, stdout, stderr)
	if !strings.Contains(stderr, "error") {
		t.Errorf("stderr should mention the error response: %q", stderr)
	}
}

func TestLintFlagMisuseExitsTwoWithoutStdout(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tools.json")
	if err := os.WriteFile(path, []byte(`[]`), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := map[string][]string{
		"flag after file":   {path, "--format", "json"},
		"empty format":      {"--format", "", path},
		"uppercase format":  {"--format", "JSON", path},
		"format no value":   {path, "--format"},
		"unknown flag":      {"--strict", path},
		"empty path":        {""},
		"separator no file": {"--"},
	}
	for name, args := range cases {
		code, stdout, stderr := lintArgs(args...)
		if code != 2 || stdout != "" || stderr == "" {
			t.Errorf("%s: code %d, stdout %q, stderr %q", name, code, stdout, stderr)
		}
	}
}

func TestLintFailureNeverPrintsJSONReport(t *testing.T) {
	code, stdout, stderr := lintContent(t, `{"tools":`, "--format", "json")
	requireLintUsageFailure(t, "json format", code, stdout, stderr)
}
