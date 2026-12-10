package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func runArgs(args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := run(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestRunRejectsFormatVariants(t *testing.T) {
	for _, format := range []string{"JSON", "Text", "", "yaml", " json"} {
		code, stdout, stderr := runArgs("run", "--format", format, "--", "true")
		if code != 2 || stdout != "" || !strings.Contains(stderr, "--format") {
			t.Errorf("format %q: code %d, stdout %q, stderr %q", format, code, stdout, stderr)
		}
	}
}

func TestRunJSONRejectsNonPositiveTimeoutWithoutOutput(t *testing.T) {
	for _, timeout := range []string{"0", "0s", "-1s"} {
		code, stdout, stderr := runArgs("run", "--format", "json", "--timeout", timeout, "--", "true")
		if code != 2 || stdout != "" || !strings.Contains(stderr, "--timeout") {
			t.Errorf("timeout %q: code %d, stdout %q, stderr %q", timeout, code, stdout, stderr)
		}
	}
}

func TestRunJSONMissingCommandPrintsNoJSON(t *testing.T) {
	code, stdout, stderr := runArgs("run", "--format", "json")
	if code != 2 || stdout != "" || !strings.Contains(stderr, "missing server command") {
		t.Errorf("code %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

func TestRunJSONUnstartableCommandPrintsNoJSON(t *testing.T) {
	code, stdout, stderr := runArgs("run", "--format", "json", "--", "/nonexistent/mcp-server")
	if code != 2 || stdout != "" || stderr == "" {
		t.Errorf("code %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

func TestRunLastFormatFlagWins(t *testing.T) {
	code, stdout, _ := runArgs("run", "--format", "text", "--format", "json", "--timeout", "5s", "--", "sh", "-c", "exit 0")
	if code != 2 || !json.Valid([]byte(stdout)) {
		t.Errorf("code %d, stdout %q", code, stdout)
	}
}

func TestRunJSONHandshakeFailureIsValidReport(t *testing.T) {
	code, stdout, _, _ := runShell(t, "echo 'not json'; echo boom >&2", "--format", "json", "--timeout", "5s")
	if code != 2 {
		t.Fatalf("code %d, stdout %q", code, stdout)
	}
	var parsed struct {
		OK      bool `json:"ok"`
		Failure *struct {
			Step   string   `json:"step"`
			Reason string   `json:"reason"`
			Stderr []string `json:"stderr"`
		} `json:"failure"`
	}
	if err := json.Unmarshal([]byte(stdout), &parsed); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, stdout)
	}
	if parsed.OK || parsed.Failure == nil || parsed.Failure.Step != "initialize" || parsed.Failure.Reason == "" {
		t.Fatalf("report = %+v", parsed)
	}
	if got := strings.Join(parsed.Failure.Stderr, "|"); got != "boom" {
		t.Errorf("stderr = %q", got)
	}
}

func TestRunJSONFailureWithSilentStderrHasEmptyArray(t *testing.T) {
	_, stdout, _, _ := runShell(t, "exit 1", "--format", "json", "--timeout", "5s")
	if !strings.Contains(stdout, `"stderr": []`) {
		t.Errorf("stdout = %s", stdout)
	}
}

func TestRunFormatFlagAfterSeparatorGoesToServer(t *testing.T) {
	code, stdout, _ := runArgs("run", "--timeout", "5s", "--", "sh", "-c", "exit 0", "--format", "json")
	if code != 2 || strings.HasPrefix(strings.TrimSpace(stdout), "{") {
		t.Errorf("code %d, stdout %q", code, stdout)
	}
}
