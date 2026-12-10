package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func writeConfigFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "mcp.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeMixedConfig(t *testing.T, fake string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"mcpServers": map[string]any{
		"zeta-bad":   map[string]any{"command": fake, "args": []string{"-mode", "bad"}},
		"alpha-good": map[string]any{"command": fake, "args": []string{"-mode", "good"}},
		"remote":     map[string]any{"url": "https://example.invalid/mcp"},
		"mid-warn":   map[string]any{"command": fake, "args": []string{"-mode", "warn"}, "env": map[string]string{"X_TEST": "1"}},
		"gone":       map[string]any{"command": filepath.Join(t.TempDir(), "missing-binary")},
	}})
	if err != nil {
		t.Fatal(err)
	}
	return writeConfigFile(t, string(raw))
}

func TestE2EConfigMixedFileTextBlocksOrderAndSummary(t *testing.T) {
	path := writeMixedConfig(t, buildFakemcp(t))
	code, stdout, stderr, _ := execMcpcheck(t, "config", path)
	if code != 2 {
		t.Fatalf("exit = %d, want 2 (unstartable server)\nstderr: %s", code, stderr)
	}
	last := -1
	for _, header := range []string{"== alpha-good ==", "== gone ==", "== mid-warn ==", "== remote ==", "== zeta-bad =="} {
		idx := strings.Index(stdout, header)
		if idx <= last {
			t.Fatalf("header %q missing or out of order in:\n%s", header, stdout)
		}
		last = idx
	}
	if !strings.Contains(stdout, "skipped") {
		t.Errorf("url entry has no skip note:\n%s", stdout)
	}
	if !strings.Contains(stdout, "2/4 servers ok") {
		t.Errorf("want 2/4 servers ok (good and warn pass; remote not counted):\n%s", stdout)
	}
	if !strings.Contains(stdout, "handshake ok: 3 tools") {
		t.Errorf("good server block missing:\n%s", stdout)
	}
}

func TestE2EConfigBadServerGivesExitOne(t *testing.T) {
	fake := buildFakemcp(t)
	path := writeConfigFile(t, `{"mcpServers":{"a":{"command":"`+fake+`","args":["-mode","good"]},"b":{"command":"`+fake+`","args":["-mode","bad"]}}}`)
	code, stdout, _, _ := execMcpcheck(t, "config", path)
	if code != 1 {
		t.Fatalf("exit = %d, want 1\n%s", code, stdout)
	}
	if !strings.Contains(stdout, "1/2 servers ok") {
		t.Errorf("summary wrong:\n%s", stdout)
	}
}

func TestE2EConfigJSONKeyedByNameWithSkippedEntry(t *testing.T) {
	path := writeMixedConfig(t, buildFakemcp(t))
	code, stdout, _, _ := execMcpcheck(t, "config", "--format", "json", path)
	if code != 2 {
		t.Fatalf("exit = %d, want 2", code)
	}
	var reports map[string]map[string]any
	if err := json.Unmarshal([]byte(stdout), &reports); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, stdout)
	}
	if len(reports) != 5 {
		t.Fatalf("got %d keys, want 5: %s", len(reports), stdout)
	}
	if reports["remote"]["skipped"] != true {
		t.Errorf("remote not marked skipped: %v", reports["remote"])
	}
	if reports["alpha-good"]["ok"] != true || reports["zeta-bad"]["ok"] != false || reports["gone"]["ok"] != false {
		t.Errorf("ok flags wrong: %s", stdout)
	}
}

func TestE2EConfigOnlyChecksSingleServerAndIgnoresBrokenOthers(t *testing.T) {
	path := writeMixedConfig(t, buildFakemcp(t))
	code, stdout, _, _ := execMcpcheck(t, "config", "--only", "mid-warn", path)
	if code != 0 {
		t.Fatalf("exit = %d, want 0\n%s", code, stdout)
	}
	if strings.Contains(stdout, "alpha-good") || strings.Contains(stdout, "zeta-bad") {
		t.Errorf("other servers were checked:\n%s", stdout)
	}
	if !strings.Contains(stdout, "1/1 servers ok") {
		t.Errorf("summary wrong:\n%s", stdout)
	}
}

func TestE2EConfigEnvReachesServerProcess(t *testing.T) {
	script := writeServer(t, `[ "$MCPCHECK_PROBE" = from-config ] || exit 3`, `"result":{"tools":[]}`)
	raw, err := json.Marshal(map[string]any{"mcpServers": map[string]any{
		"probe": map[string]any{"command": script, "env": map[string]string{"MCPCHECK_PROBE": "from-config"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr, _ := execMcpcheck(t, "config", writeConfigFile(t, string(raw)))
	if code != 0 || !strings.Contains(stdout, "1/1 servers ok") {
		t.Fatalf("exit = %d\n%s%s", code, stdout, stderr)
	}
}

func TestE2EConfigHangingServerTimesOutAndNextStillRuns(t *testing.T) {
	fake := buildFakemcp(t)
	path := writeConfigFile(t, `{"mcpServers":{"a-hang":{"command":"`+fake+`","args":["-mode","hang"]},"b-good":{"command":"`+fake+`","args":["-mode","good"]}}}`)
	code, stdout, _, elapsed := execMcpcheck(t, "config", "--timeout", "500ms", path)
	if code == 0 {
		t.Fatalf("exit = 0, want nonzero\n%s", stdout)
	}
	if elapsed.Seconds() > 8 {
		t.Errorf("took %v", elapsed)
	}
	if !strings.Contains(stdout, "1/2 servers ok") {
		t.Errorf("summary wrong:\n%s", stdout)
	}
}

func TestE2EConfigShippedExampleFromRepoRoot(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(builtBinary(t), "config", "examples/mcp.json")
	cmd.Dir = root
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			t.Fatalf("exit %d\n%s%s", exitErr.ExitCode(), out.String(), errOut.String())
		}
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "2/2 servers ok") || strings.Count(out.String(), "\n== ")+1 != 2 {
		t.Errorf("unexpected output:\n%s", out.String())
	}
}
