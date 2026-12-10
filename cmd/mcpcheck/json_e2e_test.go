package main

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

type jsonOut struct {
	OK     bool `json:"ok"`
	Server struct {
		Name            string `json:"name"`
		Version         string `json:"version"`
		ProtocolVersion string `json:"protocolVersion"`
	} `json:"server"`
	Tools    []string `json:"tools"`
	Findings []struct {
		Level, Rule, Tool, Message string
	} `json:"findings"`
	Failure *struct {
		Step   string   `json:"step"`
		Reason string   `json:"reason"`
		Stderr []string `json:"stderr"`
	} `json:"failure"`
}

func decodeStrict(t *testing.T, stdout string) jsonOut {
	t.Helper()
	var out jsonOut
	if err := json.Unmarshal([]byte(stdout), &out); err != nil {
		t.Fatalf("stdout is not one JSON document: %v\n%q", err, stdout)
	}
	return out
}

func TestE2EJSONGoodServerExactOutput(t *testing.T) {
	fake := buildFakemcp(t)
	code, stdout, stderr, _ := execMcpcheck(t, "run", "--format", "json", "--", fake, "-mode", "good")
	want := `{
  "ok": true,
  "server": {
    "name": "fakemcp",
    "version": "0.1.0",
    "protocolVersion": "2025-06-18"
  },
  "tools": [
    "echo",
    "add",
    "search"
  ],
  "findings": [],
  "failure": null
}
`
	if code != 0 || stderr != "" || stdout != want {
		t.Errorf("code %d stderr %q\nstdout %q\nwant   %q", code, stderr, stdout, want)
	}
}

func TestE2EJSONBadServerReportsErrorsAndExitsOne(t *testing.T) {
	fake := buildFakemcp(t)
	code, stdout, stderr, _ := execMcpcheck(t, "run", "--format", "json", "--", fake, "-mode", "bad")
	out := decodeStrict(t, stdout)
	var rules []string
	for _, f := range out.Findings {
		rules = append(rules, f.Level+":"+f.Rule+":"+f.Tool)
	}
	wantRules := []string{"error:duplicate-name:echo", "error:name-invalid:read file", "error:schema-root-type:shout"}
	if code != 1 || stderr != "" || out.OK || out.Failure != nil || !reflect.DeepEqual(rules, wantRules) {
		t.Errorf("code %d stderr %q ok %v failure %v rules %v", code, stderr, out.OK, out.Failure, rules)
	}
	if !reflect.DeepEqual(out.Tools, []string{"echo", "echo", "read file", "shout"}) {
		t.Errorf("tools = %v", out.Tools)
	}
}

func TestE2EJSONWarningsOnlyIsOKWithExitZero(t *testing.T) {
	fake := buildFakemcp(t)
	code, stdout, _, _ := execMcpcheck(t, "run", "--format", "json", "--", fake, "-mode", "warn")
	out := decodeStrict(t, stdout)
	if code != 0 || !out.OK || len(out.Findings) != 2 || out.Findings[0].Level != "warning" {
		t.Errorf("code %d out %+v", code, out)
	}
}

func TestE2EJSONCrashIsFailureAtToolsList(t *testing.T) {
	fake := buildFakemcp(t)
	code, stdout, stderr, _ := execMcpcheck(t, "run", "--timeout", "5s", "--format", "json", "--", fake, "-mode", "crash")
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(stdout), &raw); err != nil {
		t.Fatalf("stdout %q: %v", stdout, err)
	}
	out := decodeStrict(t, stdout)
	if code != 2 || out.OK || out.Failure == nil || out.Failure.Step != "tools/list" || out.Failure.Reason == "" {
		t.Errorf("code %d out %+v stderr %q", code, out, stderr)
	}
	if string(raw["tools"]) != "[]" || string(raw["findings"]) != "[]" {
		t.Errorf("tools %s findings %s", raw["tools"], raw["findings"])
	}
}

func TestE2EJSONHangTimesOutQuickly(t *testing.T) {
	fake := buildFakemcp(t)
	code, stdout, _, elapsed := execMcpcheck(t, "run", "--timeout", "300ms", "--format", "json", "--", fake, "-mode", "hang")
	out := decodeStrict(t, stdout)
	if code != 2 || out.OK || out.Failure == nil || out.Failure.Step != "tools/list" {
		t.Errorf("code %d out %+v failure %+v", code, out, out.Failure)
	}
	if elapsed > 5*time.Second {
		t.Errorf("took %v", elapsed)
	}
}

func TestE2EJSONFailureKeepsLast20StderrLines(t *testing.T) {
	preamble := `i=1; while [ $i -le 30 ]; do echo "log line $i" >&2; i=$((i+1)); done; exit 3`
	server := writeServer(t, preamble, `"result":{"tools":[]}`)
	code, stdout, _, _ := execMcpcheck(t, "run", "--timeout", "5s", "--format", "json", "--", "sh", server)
	out := decodeStrict(t, stdout)
	if code != 2 || out.Failure == nil || len(out.Failure.Stderr) != 20 {
		t.Fatalf("code %d failure %+v", code, out.Failure)
	}
	if out.Failure.Stderr[0] != "log line 11" || out.Failure.Stderr[19] != "log line 30" {
		t.Errorf("stderr = %v", out.Failure.Stderr)
	}
}

func TestE2EJSONNoisyServerAndOddToolNamesStayValidJSON(t *testing.T) {
	oddName := "bad\nname é"
	tools := `{"name":"bad\\nname é","description":"d","inputSchema":{"type":"object"}},` +
		`{"name":"fine","inputSchema":{"type":"object"}}`
	server := writeServer(t, `echo "Starting server..."; echo "{not json"`, `"result":{"tools":[`+tools+`]}`)
	code, stdout, stderr, _ := execMcpcheck(t, "run", "--format", "json", "--", "sh", server)
	out := decodeStrict(t, stdout)
	if code != 1 || out.OK || stderr != "" {
		t.Fatalf("code %d ok %v stderr %q", code, out.OK, stderr)
	}
	if len(out.Tools) != 2 || out.Tools[0] != oddName || out.Tools[1] != "fine" {
		t.Errorf("tools = %q", out.Tools)
	}
	foundInvalid := false
	for _, f := range out.Findings {
		if f.Rule == "name-invalid" && f.Tool == oddName {
			foundInvalid = true
		}
	}
	if !foundInvalid {
		t.Errorf("findings = %+v", out.Findings)
	}
}

func TestReadmeDocumentsEveryExitCode(t *testing.T) {
	raw, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, found := strings.Cut(string(raw), "## Exit codes")
	if !found {
		t.Fatal("README has no Exit codes section")
	}
	if next := strings.Index(section, "\n## "); next >= 0 {
		section = section[:next]
	}
	for _, code := range []string{"0", "1", "2"} {
		if !strings.Contains(section, code) {
			t.Errorf("exit code %s missing from section %q", code, section)
		}
	}
	if !strings.Contains(string(raw), "--format") {
		t.Error("README does not mention --format")
	}
}
