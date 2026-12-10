package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestConfigEnvIsMergedOverCurrentEnvironment(t *testing.T) {
	t.Setenv("MCPCHECK_PROBE", "outer")
	t.Setenv("MCPCHECK_INHERITED", "kept")
	server := writeServer(t, `echo "env=$MCPCHECK_PROBE/$MCPCHECK_INHERITED/$MCPCHECK_SPACED"`,
		`"result":{"tools":[]}`)
	content, err := json.Marshal(map[string]any{"mcpServers": map[string]any{
		"probe": map[string]any{
			"command": "sh",
			"args":    []string{server},
			"env":     map[string]string{"MCPCHECK_PROBE": "inner", "MCPCHECK_SPACED": "a b=c"},
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	code := checkConfig([]string{writeConfig(t, string(content))}, &out, &errOut, startAndCheck)
	if code != 0 {
		t.Fatalf("exit = %d stderr=%q stdout=%q", code, errOut.String(), out.String())
	}
	if !strings.Contains(out.String(), "env=inner/kept/a b=c") {
		t.Errorf("env not merged as expected:\n%s", out.String())
	}
}

func TestConfigUnicodeNamesSortByBytesAndMatchOnly(t *testing.T) {
	content := `{"mcpServers": {
	  "é-server": {"command": "x", "args": ["good"]},
	  "日本": {"command": "x", "args": ["good"]},
	  "Zed": {"command": "x", "args": ["good"]},
	  "alpha": {"command": "x", "args": ["good"]}
	}}`
	code, stdout, _, checked := configRun(t, content)
	if code != 0 || strings.Join(checked, ",") != "Zed,alpha,é-server,日本" {
		t.Errorf("code=%d checked=%v", code, checked)
	}
	if !strings.Contains(stdout, "== 日本 ==\n") {
		t.Errorf("unicode header missing:\n%s", stdout)
	}
	_, _, _, checked = configRun(t, content, "--only", "日本")
	if len(checked) != 1 || checked[0] != "日本" {
		t.Errorf("--only unicode checked = %v", checked)
	}
}

func TestConfigNameWithSpacesAndQuotesKeepsJSONKey(t *testing.T) {
	name := `my "server" with  spaces`
	content := fmt.Sprintf(`{"mcpServers": {%q: {"command": "x", "args": ["good"]}}}`, name)
	code, stdout, _, _ := configRun(t, content, "--format", "json")
	var reports map[string]json.RawMessage
	if err := json.Unmarshal([]byte(stdout), &reports); err != nil || code != 0 {
		t.Fatalf("code=%d err=%v\n%s", code, err, stdout)
	}
	if _, found := reports[name]; !found || len(reports) != 1 {
		t.Errorf("keys = %v", reports)
	}
}

func TestConfigNewlineInNameStaysInsideOneHeaderLine(t *testing.T) {
	content := `{"mcpServers": {"a\nb": {"command": "x", "args": ["good"]}}}`
	_, stdout, _, _ := configRun(t, content)
	first, _, _ := strings.Cut(stdout, "\n")
	if !strings.HasPrefix(first, "== ") || !strings.HasSuffix(first, " ==") {
		t.Errorf("header is split across lines: %q", stdout)
	}
}

func TestConfigOnlySkippedServerReportsZeroOfZero(t *testing.T) {
	code, stdout, _, checked := configRun(t, mixedConfig, "--only", "e-remote")
	if code != 0 || len(checked) != 0 {
		t.Errorf("code=%d checked=%v", code, checked)
	}
	if stdout != "== e-remote ==\nskipped: url servers are not supported, only stdio\n\n0/0 servers ok\n1 skipped\n" {
		t.Errorf("stdout = %q", stdout)
	}
}

func TestConfigManyServersAreAllCheckedInOrder(t *testing.T) {
	var servers, want []string
	for i := 0; i < 120; i++ {
		name := fmt.Sprintf("s%03d", i)
		servers = append(servers, fmt.Sprintf(`%q: {"command": "x", "args": ["good"]}`, name))
		want = append(want, name)
	}
	code, stdout, _, checked := configRun(t, "{\"mcpServers\": {"+strings.Join(servers, ",")+"}}")
	if code != 0 || strings.Join(checked, ",") != strings.Join(want, ",") {
		t.Fatalf("code=%d checked %d servers", code, len(checked))
	}
	if !strings.HasSuffix(stdout, "120/120 servers ok\n") {
		t.Errorf("summary wrong: %q", stdout[len(stdout)-40:])
	}
}

func TestConfigCommandAndURLEntryIsCheckedAsStdio(t *testing.T) {
	content := `{"mcpServers": {"both": {"command": "x", "args": ["good"], "url": "https://example.com"}}}`
	code, stdout, _, checked := configRun(t, content)
	if code != 0 || len(checked) != 1 || strings.Contains(stdout, "skipped") {
		t.Errorf("code=%d checked=%v stdout=%q", code, checked, stdout)
	}
}

func TestConfigUnstartableCommandWithSpacesFailsOnlyThatServer(t *testing.T) {
	content := `{"mcpServers": {"a-broken": {"command": "/no such dir/server bin"}}}`
	var out, errOut bytes.Buffer
	code := checkConfig([]string{writeConfig(t, content)}, &out, &errOut, startAndCheck)
	if code != 2 || !strings.HasSuffix(out.String(), "0/1 servers ok\n") || !strings.Contains(out.String(), "no such dir") {
		t.Errorf("code=%d stdout=%q stderr=%q", code, out.String(), errOut.String())
	}
}
