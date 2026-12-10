package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeCustomServer saves a shell server whose initialize and tools/list
// replies are printf formats that take the request id as their only argument.
func writeCustomServer(t *testing.T, preamble, initReply, listReply string) string {
	t.Helper()
	script := "#!/bin/sh\n" + preamble + `
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed 's/.*"id":\([0-9][0-9]*\).*/\1/')
  case "$line" in
    *'"method":"initialize"'*) printf '` + initReply + `\n' "$id" ;;
    *'"method":"tools/list"'*) printf '` + listReply + `\n' "$id" ;;
  esac
done
`
	path := filepath.Join(t.TempDir(), "srv.sh")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

const (
	goodInit  = `{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":"2025-06-18","serverInfo":{"name":"s","version":"1"}}}`
	emptyList = `{"jsonrpc":"2.0","id":%s,"result":{"tools":[]}}`
)

func TestE2EBuiltNoisyFakemcpExactText(t *testing.T) {
	fake := buildFakemcp(t)
	code, stdout, stderr, _ := execMcpcheck(t, "run", "--", fake, "-mode", "noisy")
	want := "server: fakemcp 0.1.0 (protocol 2025-06-18)\nhandshake ok: 3 tools\n  - echo\n  - add\n  - search\n" +
		"warning stdout-noise -: server wrote non-JSON to stdout: \"starting fakemcp...\"\n0 errors, 1 warnings\n"
	if code != 0 || stderr != "" || stdout != want {
		t.Errorf("code %d stderr %q\nstdout %q\nwant   %q", code, stderr, stdout, want)
	}
}

func TestE2EBuiltPagedFakemcpTextHasAllFiveTools(t *testing.T) {
	fake := buildFakemcp(t)
	code, stdout, _, _ := execMcpcheck(t, "run", "--", fake, "-mode", "paged")
	if code != 0 || !strings.Contains(stdout, "handshake ok: 5 tools\n") || !strings.HasSuffix(stdout, "0 errors, 0 warnings\n") {
		t.Errorf("code %d stdout %q", code, stdout)
	}
}

func TestE2ENoisyJSONHasFindingAndStillOK(t *testing.T) {
	fake := buildFakemcp(t)
	code, stdout, _, _ := execMcpcheck(t, "run", "--format", "json", "--", fake, "-mode", "noisy")
	out := decodeStrict(t, stdout)
	if code != 0 || !out.OK || len(out.Findings) != 1 {
		t.Fatalf("code %d out %+v", code, out)
	}
	f := out.Findings[0]
	if f.Level != "warning" || f.Rule != "stdout-noise" || f.Tool != "-" || !strings.Contains(f.Message, "starting fakemcp...") {
		t.Errorf("finding %+v", f)
	}
}

func TestE2EMissingServerInfoExitsOne(t *testing.T) {
	server := writeCustomServer(t, "",
		`{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":"2025-06-18"}}`, emptyList)
	code, stdout, _, _ := execMcpcheck(t, "run", "--", "sh", server)
	if code != 1 || !strings.Contains(stdout, "error serverinfo-missing -: ") || !strings.HasSuffix(stdout, "1 errors, 0 warnings\n") {
		t.Errorf("code %d stdout %q", code, stdout)
	}
}

func TestE2EUnknownProtocolVersionIsWarningExitZero(t *testing.T) {
	server := writeCustomServer(t, "",
		`{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":"2031-01-01","serverInfo":{"name":"s","version":"1"}}}`, emptyList)
	code, stdout, _, _ := execMcpcheck(t, "run", "--", "sh", server)
	if code != 0 || !strings.Contains(stdout, "warning protocol-version -: ") || !strings.Contains(stdout, "2031-01-01") {
		t.Errorf("code %d stdout %q", code, stdout)
	}
}

func TestE2EUnsentIDResponseExitsOne(t *testing.T) {
	preamble := `printf '{"jsonrpc":"2.0","id":4242,"result":{}}\n'`
	server := writeCustomServer(t, preamble, goodInit, emptyList)
	code, stdout, _, _ := execMcpcheck(t, "run", "--", "sh", server)
	if code != 1 || !strings.Contains(stdout, "error id-mismatch -: ") {
		t.Errorf("code %d stdout %q", code, stdout)
	}
}

func TestE2ERepeatingCursorExitsOneKeepsTools(t *testing.T) {
	list := `{"jsonrpc":"2.0","id":%s,"result":{"tools":[{"name":"t1","inputSchema":{"type":"object"}}],"nextCursor":"same"}}`
	server := writeCustomServer(t, "", goodInit, list)
	code, stdout, _, _ := execMcpcheck(t, "run", "--timeout", "5s", "--", "sh", server)
	if code != 1 || !strings.Contains(stdout, "error pagination-loop -: ") || !strings.Contains(stdout, "t1") {
		t.Errorf("code %d stdout %q", code, stdout)
	}
}

func TestE2ELongNoiseLineTruncatedTo80InText(t *testing.T) {
	long := strings.Repeat("x", 200)
	server := writeCustomServer(t, "echo "+long, goodInit, emptyList)
	code, stdout, _, _ := execMcpcheck(t, "run", "--", "sh", server)
	if code != 0 || !strings.Contains(stdout, "warning stdout-noise -: ") {
		t.Fatalf("code %d stdout %q", code, stdout)
	}
	if strings.Contains(stdout, strings.Repeat("x", 81)) || !strings.Contains(stdout, strings.Repeat("x", 80)) {
		t.Errorf("noise not truncated to 80: %q", stdout)
	}
}
