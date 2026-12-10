package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mohidhameed/mcpcheck/internal/fakemcp"
	"github.com/mohidhameed/mcpcheck/internal/jsonrpc"
)

// TestMain lets the test binary stand in for an MCP server: with
// MCPCHECK_TEST_SERVER set it serves fakemcp in that mode instead of testing.
func TestMain(m *testing.M) {
	if mode := os.Getenv("MCPCHECK_TEST_SERVER"); mode != "" {
		if err := fakemcp.Serve(mode, os.Stdin, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func runWithServer(t *testing.T, mode string, extra ...string) (int, string, string) {
	t.Helper()
	t.Setenv("MCPCHECK_TEST_SERVER", mode)
	args := append([]string{"run"}, extra...)
	args = append(args, "--", os.Args[0])
	var stdout, stderr bytes.Buffer
	code := run(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestRunGoodServer(t *testing.T) {
	code, stdout, stderr := runWithServer(t, "good")
	if code != 0 {
		t.Fatalf("exit code = %d, stderr %q", code, stderr)
	}
	want := "server: fakemcp 0.1.0 (protocol 2025-06-18)\nhandshake ok: 3 tools\n  - echo\n  - add\n  - search\n0 errors, 0 warnings\n"
	if stdout != want {
		t.Errorf("stdout = %q, want %q", stdout, want)
	}
}

func TestRunHangTimesOutAtToolsList(t *testing.T) {
	code, _, stderr := runWithServer(t, "hang", "--timeout", "300ms")
	if code != 2 {
		t.Errorf("exit code = %d, want 2", code)
	}
	if !strings.Contains(stderr, "handshake failed at tools/list:") {
		t.Errorf("stderr = %q", stderr)
	}
}

func TestRunNoisyServerReportsStdoutNoiseWarning(t *testing.T) {
	code, stdout, stderr := runWithServer(t, "noisy")
	if code != 0 {
		t.Fatalf("exit code = %d, stderr %q", code, stderr)
	}
	want := "warning stdout-noise -: server wrote non-JSON to stdout: \"starting fakemcp...\"\n"
	if !strings.Contains(stdout, want) || !strings.HasSuffix(stdout, "0 errors, 1 warnings\n") {
		t.Errorf("stdout = %q, want it to contain %q", stdout, want)
	}
}

func TestRunCrashFailsAtToolsList(t *testing.T) {
	code, _, stderr := runWithServer(t, "crash", "--timeout", "5s")
	if code != 2 {
		t.Errorf("exit code = %d, want 2", code)
	}
	// The server exits right after initialize, so the failure surfaces at the
	// notification write or at tools/list depending on timing.
	if !strings.Contains(stderr, "handshake failed at tools/list:") &&
		!strings.Contains(stderr, "handshake failed at notifications/initialized:") {
		t.Errorf("stderr = %q", stderr)
	}
}

func TestRunPrintsStderrTail(t *testing.T) {
	code, _, stderr := runWithServer(t, "no-such-mode", "--timeout", "5s")
	if code != 2 {
		t.Errorf("exit code = %d, want 2", code)
	}
	if !strings.Contains(stderr, "handshake failed at initialize:") || !strings.Contains(stderr, "no-such-mode") {
		t.Errorf("stderr = %q, want failure at initialize and the server's stderr", stderr)
	}
}

func TestRunWithoutCommand(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"run"}, &stdout, &stderr); code != 2 {
		t.Errorf("exit code = %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), "missing server command") {
		t.Errorf("stderr = %q", stderr.String())
	}
}

func TestRunUnstartableCommand(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"run", "--", "mcpcheck-no-such-command"}, &stdout, &stderr)
	if code != 2 || !strings.Contains(stderr.String(), "mcpcheck-no-such-command") {
		t.Errorf("code = %d, stderr = %q", code, stderr.String())
	}
}

func TestRunRejectsNonPositiveTimeout(t *testing.T) {
	for _, timeout := range []string{"0s", "-5s"} {
		code, stdout, stderr := runWithServer(t, "good", "--timeout", timeout)
		if code != 2 || stdout != "" || !strings.Contains(stderr, "timeout") {
			t.Errorf("timeout %s: code %d, stdout %q, stderr %q", timeout, code, stdout, stderr)
		}
	}
}

func TestRunPassesFlagLookingArgsToServer(t *testing.T) {
	t.Setenv("MCPCHECK_TEST_SERVER", "good")
	var stdout, stderr bytes.Buffer
	code := run([]string{"run", "--", os.Args[0], "--timeout", "0s", "-x"}, &stdout, &stderr)
	if code != 0 || !strings.Contains(stdout.String(), "handshake ok: 3 tools") {
		t.Errorf("code %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
}

// serveOverPipes connects Check to an in-process fakemcp server.
func serveOverPipes(t *testing.T, mode string) (int, string, string) {
	t.Helper()
	serverIn, clientOut := io.Pipe()
	clientIn, serverOut := io.Pipe()
	go func() {
		fakemcp.Serve(mode, serverIn, serverOut)
		serverOut.Close()
	}()
	t.Cleanup(func() { clientOut.Close(); serverIn.Close() })

	var stdout, stderr bytes.Buffer
	code := Check(context.Background(), jsonrpc.NewConn(clientIn, clientOut), 5*time.Second, &stdout, &stderr,
		func() []string { return nil })
	return code, stdout.String(), stderr.String()
}

func TestCheckReportsFindingsAndExitCode(t *testing.T) {
	tests := []struct {
		mode     string
		wantCode int
		want     []string
	}{
		{"good", 0, []string{"0 errors, 0 warnings\n"}},
		{"warn", 0, []string{
			"warning array-unbounded search: ",
			"warning description-missing search: ",
			"0 errors, 2 warnings\n",
		}},
		{"bad", 1, []string{
			"error duplicate-name echo: ",
			"error name-invalid read file: ",
			"error schema-root-type shout: ",
			"3 errors, 0 warnings\n",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.mode, func(t *testing.T) {
			code, stdout, stderr := serveOverPipes(t, tt.mode)
			if code != tt.wantCode || stderr != "" {
				t.Fatalf("code %d (want %d), stderr %q, stdout %q", code, tt.wantCode, stderr, stdout)
			}
			for _, want := range tt.want {
				if !strings.Contains(stdout, want) {
					t.Errorf("stdout missing %q:\n%s", want, stdout)
				}
			}
			if !strings.HasSuffix(stdout, tt.want[len(tt.want)-1]) {
				t.Errorf("count line is not last:\n%s", stdout)
			}
		})
	}
}

func TestRunWarnServerExitsZeroWithWarnings(t *testing.T) {
	code, stdout, stderr := runWithServer(t, "warn")
	if code != 0 || !strings.Contains(stdout, "warning array-unbounded search") {
		t.Errorf("code %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

func TestRunFormatJSON(t *testing.T) {
	code, stdout, _ := runWithServer(t, "good", "--format", "json")
	if code != 0 || !strings.Contains(stdout, `"ok": true`) {
		t.Errorf("code=%d stdout=%q", code, stdout)
	}
}

func TestRunFormatJSONFailureGoesToStdout(t *testing.T) {
	code, stdout, stderr := runWithServer(t, "no-such-mode", "--format", "json", "--timeout", "5s")
	if code != 2 || !strings.Contains(stdout, `"ok": false`) || !strings.Contains(stdout, `"step": "initialize"`) || stderr != "" {
		t.Errorf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestRunRejectsUnknownFormat(t *testing.T) {
	code, _, stderr := runWithServer(t, "good", "--format", "xml")
	if code != 2 || !strings.Contains(stderr, "--format must be text or json") {
		t.Errorf("code=%d stderr=%q", code, stderr)
	}
}

func TestRunBadServerExitsOne(t *testing.T) {
	code, stdout, _ := runWithServer(t, "bad")
	if code != 1 || !strings.Contains(stdout, "error name-invalid read file") {
		t.Errorf("code %d, stdout %q", code, stdout)
	}
}

func TestRun(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{"version command", []string{"version"}, 0, "mcpcheck 0.1.0\n", ""},
		{"version flag", []string{"--version"}, 0, "mcpcheck 0.1.0\n", ""},
		{"no arguments", nil, 2, "", "usage:"},
		{"unknown command", []string{"bogus"}, 2, "", `unknown command "bogus"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run(tt.args, &stdout, &stderr)
			if code != tt.wantCode {
				t.Errorf("exit code = %d, want %d", code, tt.wantCode)
			}
			if tt.wantStdout != "" && stdout.String() != tt.wantStdout {
				t.Errorf("stdout = %q, want %q", stdout.String(), tt.wantStdout)
			}
			if !strings.Contains(stderr.String(), tt.wantStderr) {
				t.Errorf("stderr = %q, want it to contain %q", stderr.String(), tt.wantStderr)
			}
		})
	}
}
