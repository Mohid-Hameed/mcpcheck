package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func runShell(t *testing.T, script string, extra ...string) (int, string, string, time.Duration) {
	t.Helper()
	args := append([]string{"run"}, extra...)
	args = append(args, "--", "sh", "-c", script)
	var stdout, stderr bytes.Buffer
	start := time.Now()
	code := run(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String(), time.Since(start)
}

func TestRunRejectsBadTimeoutFlags(t *testing.T) {
	for _, args := range [][]string{
		{"run", "--timeout", "abc", "--", "true"},
		{"run", "--timeout"},
		{"run", "--bogus", "--", "true"},
	} {
		var stdout, stderr bytes.Buffer
		code := run(args, &stdout, &stderr)
		if code != 2 || stdout.Len() != 0 || stderr.Len() == 0 {
			t.Errorf("%v: code %d, stdout %q, stderr %q", args, code, stdout.String(), stderr.String())
		}
	}
}

func TestRunDirectoryAsCommand(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"run", "--", t.TempDir()}, &stdout, &stderr)
	if code != 2 || stdout.Len() != 0 || stderr.Len() == 0 {
		t.Errorf("code %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
}

func TestRunNonExecutableFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := run([]string{"run", "--", path}, &stdout, &stderr)
	if code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "server") {
		t.Errorf("code %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
}

func TestRunServerExitsImmediatelyWithSuccess(t *testing.T) {
	code, stdout, stderr, elapsed := runShell(t, "exit 0", "--timeout", "5s")
	if code != 2 || stdout != "" || !strings.Contains(stderr, "handshake failed at initialize:") {
		t.Errorf("code %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if elapsed > 4*time.Second {
		t.Errorf("took %s; an exited server should fail fast, not wait for the timeout", elapsed)
	}
}

func TestRunServerPrintsOnlyGarbageThenExits(t *testing.T) {
	code, stdout, stderr, _ := runShell(t, "echo 'not json at all'; echo 'oops' >&2", "--timeout", "5s")
	if code != 2 || stdout != "" {
		t.Errorf("code %d, stdout %q", code, stdout)
	}
	if !strings.Contains(stderr, "handshake failed at initialize:") || !strings.Contains(stderr, "oops") {
		t.Errorf("stderr = %q", stderr)
	}
	if !strings.Contains(stderr, "non-JSON stdout lines (1):") || !strings.Contains(stderr, "  not json at all") {
		t.Errorf("stderr = %q", stderr)
	}
}

func TestRunServerGarbageThenSilenceTimesOut(t *testing.T) {
	code, stdout, stderr, elapsed := runShell(t, "echo garbage; sleep 30", "--timeout", "300ms")
	if code != 2 || stdout != "" || !strings.Contains(stderr, "handshake failed at initialize:") {
		t.Errorf("code %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if elapsed > 10*time.Second {
		t.Errorf("took %s, timeout was 300ms", elapsed)
	}
}

func TestRunServerRPCErrorOnInitialize(t *testing.T) {
	script := `read line; echo '{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"unsupported protocol"}}'; sleep 30`
	code, stdout, stderr, _ := runShell(t, script, "--timeout", "5s")
	if code != 2 || stdout != "" {
		t.Errorf("code %d, stdout %q", code, stdout)
	}
	if !strings.Contains(stderr, "handshake failed at initialize:") || !strings.Contains(stderr, "unsupported protocol") {
		t.Errorf("stderr = %q", stderr)
	}
}

func TestRunServerReturnsNonObjectToolsList(t *testing.T) {
	script := `read a; echo '{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18","serverInfo":{"name":"s","version":"1"}}}'
read b; read c; echo '{"jsonrpc":"2.0","id":2,"result":{"tools":"nope"}}'; sleep 30`
	code, stdout, stderr, _ := runShell(t, script, "--timeout", "5s")
	if code != 2 || strings.Contains(stdout, "handshake ok") {
		t.Errorf("code %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if !strings.Contains(stderr, "handshake failed at tools/list:") {
		t.Errorf("stderr = %q", stderr)
	}
}
