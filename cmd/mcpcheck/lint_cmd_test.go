package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func lintArgs(args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := run(append([]string{"lint"}, args...), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestLintCleanExampleHasNoFindings(t *testing.T) {
	code, stdout, stderr := lintArgs(filepath.Join("..", "..", "examples", "tools-clean.json"))
	if code != 0 || stderr != "" {
		t.Fatalf("code %d, stderr %q", code, stderr)
	}
	if !strings.HasSuffix(stdout, "0 errors, 0 warnings\n") {
		t.Fatalf("stdout = %q", stdout)
	}
	if strings.Contains(stdout, "server:") || strings.Contains(stdout, "handshake") {
		t.Fatalf("offline report has a server section: %q", stdout)
	}
}

func TestLintBadExampleHitsEveryErrorRule(t *testing.T) {
	code, stdout, _ := lintArgs("--format", "json", filepath.Join("..", "..", "examples", "tools-bad.json"))
	if code != 1 {
		t.Fatalf("code = %d, want 1", code)
	}
	var parsed struct {
		OK       bool            `json:"ok"`
		Server   json.RawMessage `json:"server"`
		Findings []struct {
			Level string `json:"level"`
			Rule  string `json:"rule"`
		} `json:"findings"`
	}
	if err := json.Unmarshal([]byte(stdout), &parsed); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, stdout)
	}
	if parsed.OK || string(parsed.Server) != "null" {
		t.Fatalf("ok = %v, server = %s", parsed.OK, parsed.Server)
	}
	got := map[string]int{}
	for _, finding := range parsed.Findings {
		if finding.Level == "error" {
			got[finding.Rule]++
		}
	}
	for _, rule := range []string{
		"name-invalid", "duplicate-name", "schema-missing", "schema-root-type",
		"schema-properties-type", "schema-required-type", "required-unknown",
	} {
		if got[rule] != 1 {
			t.Errorf("rule %s reported %d times, want 1 (all: %v)", rule, got[rule], got)
		}
	}
}

func TestLintBadExampleTextEndsWithCounts(t *testing.T) {
	_, stdout, _ := lintArgs(filepath.Join("..", "..", "examples", "tools-bad.json"))
	if !strings.HasSuffix(stdout, "7 errors, 0 warnings\n") {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestLintUsageErrorsExitTwo(t *testing.T) {
	dir := t.TempDir()
	notJSON := filepath.Join(dir, "broken.json")
	if err := os.WriteFile(notJSON, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := map[string][]string{
		"no file":        {},
		"two files":      {notJSON, notJSON},
		"missing file":   {filepath.Join(dir, "absent.json")},
		"invalid json":   {notJSON},
		"unknown format": {"--format", "xml", notJSON},
	}
	for name, args := range cases {
		code, stdout, stderr := lintArgs(args...)
		if code != 2 || stdout != "" || !strings.Contains(stderr, "mcpcheck lint") {
			t.Errorf("%s: code %d, stdout %q, stderr %q", name, code, stdout, stderr)
		}
	}
}
