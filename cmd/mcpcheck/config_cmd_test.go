package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mohidhameed/mcpcheck/internal/config"
	"github.com/mohidhameed/mcpcheck/internal/fakemcp"
	"github.com/mohidhameed/mcpcheck/internal/jsonrpc"
	"github.com/mohidhameed/mcpcheck/internal/report"
)

// pipeRunner treats the first argument of each entry as the fakemcp mode and
// records the order in which entries were checked.
func pipeRunner(t *testing.T, checked *[]string) entryRunner {
	t.Helper()
	return func(ctx context.Context, entry config.Entry, timeout time.Duration) report.Result {
		*checked = append(*checked, entry.Name)
		serverIn, clientOut := io.Pipe()
		clientIn, serverOut := io.Pipe()
		go func() {
			_ = fakemcp.Serve(entry.Args[0], serverIn, serverOut)
			// A crashed server's pipes close so the client sees the failure
			// instead of blocking on a write nobody reads.
			serverIn.Close()
			serverOut.Close()
		}()
		defer func() { clientOut.Close(); serverIn.Close() }()
		return checkResult(ctx, jsonrpc.NewConn(clientIn, clientOut), timeout, func() []string { return nil })
	}
}

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "mcp.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func configRun(t *testing.T, content string, flags ...string) (code int, stdout, stderr string, checked []string) {
	t.Helper()
	args := append(flags, writeConfig(t, content))
	var out, errOut bytes.Buffer
	code = checkConfig(args, &out, &errOut, pipeRunner(t, &checked))
	return code, out.String(), errOut.String(), checked
}

const mixedConfig = `{"mcpServers": {
  "b-warn": {"command": "x", "args": ["warn"]},
  "a-good": {"command": "x", "args": ["good"]},
  "c-bad":  {"command": "x", "args": ["bad"]},
  "d-hang": {"command": "x", "args": ["hang"]},
  "e-remote": {"url": "https://example.com/mcp"}
}}`

func TestConfigChecksServersInNameOrderAndUsesHighestExitCode(t *testing.T) {
	code, stdout, stderr, checked := configRun(t, mixedConfig, "--timeout", "300ms")
	if code != report.ExitUnable {
		t.Fatalf("exit = %d, want 2; stderr=%q", code, stderr)
	}
	if got := strings.Join(checked, ","); got != "a-good,b-warn,c-bad,d-hang" {
		t.Errorf("checked order = %s", got)
	}
	for _, want := range []string{
		"== a-good ==\nserver: ",
		"== b-warn ==\n",
		"== c-bad ==\n",
		"== d-hang ==\nhandshake failed at tools/list",
		"== e-remote ==\nskipped: url servers are not supported, only stdio\n",
		"\n2/4 servers ok\n1 skipped\n",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout missing %q:\n%s", want, stdout)
		}
	}
	if !strings.HasSuffix(stdout, "2/4 servers ok\n1 skipped\n") {
		t.Errorf("summary is not last:\n%s", stdout)
	}
}

func TestConfigWarningsOnlyExitsZero(t *testing.T) {
	code, stdout, _, _ := configRun(t, `{"mcpServers": {"g": {"command": "x", "args": ["good"]}, "w": {"command": "x", "args": ["warn"]}}}`)
	if code != 0 {
		t.Errorf("exit = %d, want 0", code)
	}
	if !strings.HasSuffix(stdout, "2/2 servers ok\n") {
		t.Errorf("stdout:\n%s", stdout)
	}
}

func TestConfigLintErrorsExitOne(t *testing.T) {
	code, stdout, _, _ := configRun(t, `{"mcpServers": {"g": {"command": "x", "args": ["good"]}, "b": {"command": "x", "args": ["bad"]}}}`)
	if code != report.ExitErrors {
		t.Errorf("exit = %d, want 1", code)
	}
	if !strings.HasSuffix(stdout, "1/2 servers ok\n") {
		t.Errorf("stdout:\n%s", stdout)
	}
}

func TestConfigOnlySelectsOneServer(t *testing.T) {
	code, stdout, _, checked := configRun(t, mixedConfig, "--only", "b-warn")
	if code != 0 {
		t.Errorf("exit = %d, want 0", code)
	}
	if len(checked) != 1 || checked[0] != "b-warn" {
		t.Errorf("checked = %v", checked)
	}
	if strings.Contains(stdout, "a-good") || !strings.HasSuffix(stdout, "1/1 servers ok\n") {
		t.Errorf("stdout:\n%s", stdout)
	}
}

func TestConfigOnlyUnknownNameExitsTwo(t *testing.T) {
	code, stdout, stderr, checked := configRun(t, mixedConfig, "--only", "nope")
	if code != 2 || stdout != "" || len(checked) != 0 || !strings.Contains(stderr, `no server named "nope"`) {
		t.Errorf("code=%d stdout=%q stderr=%q checked=%v", code, stdout, stderr, checked)
	}
}

func TestConfigJSONIsObjectKeyedByServerName(t *testing.T) {
	code, stdout, stderr, _ := configRun(t, mixedConfig, "--format", "json", "--timeout", "300ms")
	if code != 2 || stderr != "" {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	var reports map[string]struct {
		OK      bool            `json:"ok"`
		Skipped bool            `json:"skipped"`
		Reason  string          `json:"reason"`
		Server  json.RawMessage `json:"server"`
		Failure json.RawMessage `json:"failure"`
	}
	if err := json.Unmarshal([]byte(stdout), &reports); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, stdout)
	}
	if len(reports) != 5 {
		t.Fatalf("got %d keys: %s", len(reports), stdout)
	}
	if !reports["a-good"].OK || !reports["b-warn"].OK {
		t.Errorf("good/warn should be ok: %s", stdout)
	}
	if reports["c-bad"].OK || string(reports["c-bad"].Failure) != "null" {
		t.Errorf("bad should have errors but no failure: %s", stdout)
	}
	if reports["d-hang"].OK || string(reports["d-hang"].Failure) == "null" {
		t.Errorf("crash should have a failure: %s", stdout)
	}
	if remote := reports["e-remote"]; !remote.Skipped || remote.Reason == "" {
		t.Errorf("remote entry = %+v", remote)
	}
	if strings.Contains(stdout, "servers ok") {
		t.Errorf("JSON output has the text summary:\n%s", stdout)
	}
}

func TestConfigUsageErrorsExitTwoWithoutStdout(t *testing.T) {
	valid := writeConfig(t, `{"mcpServers": {}}`)
	tests := map[string][]string{
		"no file":        {},
		"two files":      {valid, valid},
		"bad format":     {"--format", "xml", valid},
		"zero timeout":   {"--timeout", "0s", valid},
		"missing file":   {filepath.Join(t.TempDir(), "absent.json")},
		"malformed file": {writeConfig(t, `{"mcpServers": `)},
		"no mcpServers":  {writeConfig(t, `{}`)},
		"unknown flag":   {"--bogus", valid},
	}
	for label, args := range tests {
		var out, errOut bytes.Buffer
		var checked []string
		code := checkConfig(args, &out, &errOut, pipeRunner(t, &checked))
		if code != 2 || out.Len() != 0 || errOut.Len() == 0 {
			t.Errorf("%s: code=%d stdout=%q stderr=%q", label, code, out.String(), errOut.String())
		}
	}
}

func TestConfigEmptyServersIsOK(t *testing.T) {
	code, stdout, _, _ := configRun(t, `{"mcpServers": {}}`)
	if code != 0 || stdout != "0/0 servers ok\n" {
		t.Errorf("code=%d stdout=%q", code, stdout)
	}
}

func TestConfigFailingWriterExitsTwo(t *testing.T) {
	var checked []string
	path := writeConfig(t, `{"mcpServers": {"g": {"command": "x", "args": ["good"]}}}`)
	var errOut bytes.Buffer
	if code := checkConfig([]string{path}, errWriter{}, &errOut, pipeRunner(t, &checked)); code != 2 {
		t.Errorf("exit = %d, want 2", code)
	}
}

func TestConfigRealRunnerStartFailureDoesNotStopOtherServers(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-binary")
	result := startAndCheck(context.Background(), config.Entry{Name: "x", Command: missing}, time.Second)
	if result.Failure == nil || !strings.Contains(result.Failure.Reason, "no-such-binary") {
		t.Errorf("failure = %+v", result.Failure)
	}
}

func TestRunDispatchesConfigSubcommand(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"config"}, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "mcpcheck config:") {
		t.Errorf("code=%d stderr=%q", code, errOut.String())
	}
}

func TestConfigExampleFileHasGoodAndWarnFakemcp(t *testing.T) {
	entries, err := config.Load(filepath.Join("..", "..", "examples", "mcp.json"))
	if err != nil {
		t.Fatal(err)
	}
	var modes []string
	for _, entry := range entries {
		if !entry.Stdio() {
			t.Errorf("%s is not a stdio entry", entry.Name)
		}
		modes = append(modes, entry.Args[len(entry.Args)-1])
	}
	if strings.Join(modes, ",") != "good,warn" {
		t.Errorf("modes = %v", modes)
	}
}
