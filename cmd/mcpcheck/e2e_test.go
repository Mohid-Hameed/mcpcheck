package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

var (
	buildOnce  sync.Once
	binaryPath string
	buildErr   error
)

// builtBinary compiles the real mcpcheck command once so tests exercise the
// process exit code and real stdout/stderr streams.
func builtBinary(t *testing.T) string {
	t.Helper()
	buildOnce.Do(func() {
		dir, err := os.MkdirTemp("", "mcpcheck-e2e")
		if err != nil {
			buildErr = err
			return
		}
		binaryPath = filepath.Join(dir, "mcpcheck")
		if out, err := exec.Command("go", "build", "-o", binaryPath, ".").CombinedOutput(); err != nil {
			buildErr = fmt.Errorf("go build: %v\n%s", err, out)
		}
	})
	if buildErr != nil {
		t.Fatal(buildErr)
	}
	return binaryPath
}

func buildFakemcp(t *testing.T) string {
	t.Helper()
	fake := filepath.Join(t.TempDir(), "fakemcp")
	if out, err := exec.Command("go", "build", "-o", fake, "../fakemcp").CombinedOutput(); err != nil {
		t.Fatalf("build fakemcp: %v\n%s", err, out)
	}
	return fake
}

func execMcpcheck(t *testing.T, args ...string) (int, string, string, time.Duration) {
	t.Helper()
	cmd := exec.Command(builtBinary(t), args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	start := time.Now()
	err := cmd.Run()
	elapsed := time.Since(start)
	code := 0
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatal(err)
		}
		code = exitErr.ExitCode()
	}
	return code, stdout.String(), stderr.String(), elapsed
}

// writeServer saves a POSIX shell MCP server to disk. toolsListReply is the
// reply body after the id, such as a result or an error member.
func writeServer(t *testing.T, preamble, toolsListReply string) string {
	t.Helper()
	script := `#!/bin/sh
` + preamble + `
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed 's/.*"id":\([0-9][0-9]*\).*/\1/')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":"2025-06-18","capabilities":{},"serverInfo":{"name":"shellsrv","version":"9.9"}}}\n' "$id" ;;
    *'"method":"tools/list"'*)
      printf '{"jsonrpc":"2.0","id":%s,` + toolsListReply + `}\n' "$id" ;;
  esac
done
`
	path := filepath.Join(t.TempDir(), "server.sh")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestE2EShellServerFullOutput(t *testing.T) {
	server := writeServer(t, "", `"result":{"tools":[{"name":"alpha","description":"a","inputSchema":{"type":"object"}},{"name":"beta","description":"b","inputSchema":{"type":"object"}}]}`)
	code, stdout, stderr, _ := execMcpcheck(t, "run", "--", "sh", server)
	if code != 0 || stderr != "" {
		t.Fatalf("code %d stderr %q", code, stderr)
	}
	want := "server: shellsrv 9.9 (protocol 2025-06-18)\nhandshake ok: 2 tools\n  - alpha\n  - beta\n0 errors, 0 warnings\n"
	if stdout != want {
		t.Errorf("stdout = %q, want %q", stdout, want)
	}
}

func TestE2ENoisyStdoutBeforeReplies(t *testing.T) {
	server := writeServer(t, `echo "Starting server v9.9..."; echo "listening"`, `"result":{"tools":[{"name":"only","description":"o","inputSchema":{"type":"object"}}]}`)
	code, stdout, stderr, _ := execMcpcheck(t, "run", "--", "sh", server)
	if code != 0 {
		t.Fatalf("code %d stderr %q", code, stderr)
	}
	if !strings.Contains(stdout, "handshake ok: 1 tools\n  - only\n") {
		t.Errorf("stdout = %q", stdout)
	}
}

func TestE2EStderrTailKeepsLast20Lines(t *testing.T) {
	preamble := `i=1; while [ $i -le 30 ]; do echo "log line $i" >&2; i=$((i+1)); done; exit 3`
	server := writeServer(t, preamble, `"result":{"tools":[]}`)
	code, stdout, stderr, _ := execMcpcheck(t, "run", "--timeout", "5s", "--", "sh", server)
	if code != 2 {
		t.Fatalf("code = %d, want 2", code)
	}
	if stdout != "" {
		t.Errorf("stdout = %q, want empty on failure", stdout)
	}
	if !strings.Contains(stderr, "handshake failed at initialize:") {
		t.Errorf("stderr = %q", stderr)
	}
	if strings.Contains(stderr, "log line 10\n") || !strings.Contains(stderr, "log line 11\n") || !strings.Contains(stderr, "log line 30\n") {
		t.Errorf("stderr should hold exactly lines 11..30: %q", stderr)
	}
	if got := strings.Count(stderr, "log line"); got != 20 {
		t.Errorf("stderr tail has %d lines, want 20", got)
	}
}

func TestE2ERPCErrorOnToolsListShowsMessage(t *testing.T) {
	server := writeServer(t, "", `"error":{"code":-32601,"message":"tools unsupported here"}`)
	code, _, stderr, _ := execMcpcheck(t, "run", "--", "sh", server)
	if code != 2 {
		t.Fatalf("code = %d, want 2", code)
	}
	if !strings.Contains(stderr, "handshake failed at tools/list:") || !strings.Contains(stderr, "tools unsupported here") {
		t.Errorf("stderr = %q", stderr)
	}
}

func TestE2ESilentServerIsKilledAfterTimeout(t *testing.T) {
	silent := filepath.Join(t.TempDir(), "silent.sh")
	if err := os.WriteFile(silent, []byte("#!/bin/sh\nexec sleep 60\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	code, _, stderr, elapsed := execMcpcheck(t, "run", "--timeout", "400ms", "--", silent)
	if code != 2 {
		t.Fatalf("code = %d, want 2", code)
	}
	if !strings.Contains(stderr, "handshake failed at initialize:") {
		t.Errorf("stderr = %q", stderr)
	}
	if elapsed > 5*time.Second {
		t.Errorf("took %v; child was not killed", elapsed)
	}
}

func TestE2EServerArgsWithSpacesArePassedIntact(t *testing.T) {
	server := writeServer(t, `echo "args: $# [$1] [$2]" >&2; exit 1`, `"result":{"tools":[]}`)
	_, _, stderr, _ := execMcpcheck(t, "run", "--", "sh", server, "two words", "--timeout")
	if !strings.Contains(stderr, "args: 2 [two words] [--timeout]") {
		t.Errorf("stderr = %q", stderr)
	}
}

func TestE2EBuiltFakemcpModes(t *testing.T) {
	fake := buildFakemcp(t)
	code, stdout, stderr, _ := execMcpcheck(t, "run", "--", fake, "-mode", "good")
	want := "server: fakemcp 0.1.0 (protocol 2025-06-18)\nhandshake ok: 3 tools\n  - echo\n  - add\n  - search\n0 errors, 0 warnings\n"
	if code != 0 || stdout != want {
		t.Errorf("good: code %d stdout %q stderr %q", code, stdout, stderr)
	}
	for _, mode := range []string{"crash", "hang"} {
		code, stdout, stderr, _ := execMcpcheck(t, "run", "--timeout", "500ms", "--", fake, "-mode", mode)
		// A crashed server may fail the notification write before tools/list.
		failedAtExpectedStep := strings.Contains(stderr, "handshake failed at tools/list:") ||
			(mode == "crash" && strings.Contains(stderr, "handshake failed at notifications/initialized:"))
		if code != 2 || stdout != "" || !failedAtExpectedStep {
			t.Errorf("%s: code %d stdout %q stderr %q", mode, code, stdout, stderr)
		}
	}
}
