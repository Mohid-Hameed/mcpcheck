package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const parityTools = `{"name":"zeta","description":"z","inputSchema":{"type":"object","properties":{"ids":{"type":"array","description":"ids"}},"required":["ids","missing"]}},` +
	`{"name":"alpha","inputSchema":{"type":"object","properties":{"q":{"type":"string","description":"q"}}}},` +
	`{"name":"mid","description":"m"},` +
	`{"name":"alpha","description":"dup","inputSchema":{"type":"object"}}`

func writeToolsFile(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func findingLines(output string) []string {
	var lines []string
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, "error ") || strings.HasPrefix(line, "warning ") {
			lines = append(lines, line)
		}
	}
	return lines
}

func TestE2ELintFileMatchesLiveRunFindings(t *testing.T) {
	server := writeServer(t, "", `"result":{"tools":[`+parityTools+`]}`)
	runCode, runOut, _, _ := execMcpcheck(t, "run", "--", "sh", server)
	file := writeToolsFile(t, "tools.json", `{"tools":[`+parityTools+`]}`)
	lintCode, lintOut, lintErr, _ := execMcpcheck(t, "lint", file)
	if lintErr != "" || lintCode != runCode {
		t.Fatalf("lint code %d stderr %q, run code %d", lintCode, lintErr, runCode)
	}
	got, want := strings.Join(findingLines(lintOut), "\n"), strings.Join(findingLines(runOut), "\n")
	if got != want || got == "" {
		t.Errorf("lint findings:\n%s\nrun findings:\n%s", got, want)
	}
	if !strings.HasSuffix(lintOut, "\n") || !strings.Contains(lintOut, " errors, ") {
		t.Errorf("summary line missing in %q", lintOut)
	}
}

func TestE2ELintThreeShapesGiveIdenticalOutput(t *testing.T) {
	shapes := map[string]string{
		"bare":   `[` + parityTools + `]`,
		"result": `{"tools":[` + parityTools + `]}`,
		"rpc":    `{"jsonrpc":"2.0","id":7,"result":{"tools":[` + parityTools + `]}}`,
	}
	var first string
	for name, content := range shapes {
		code, out, stderr, _ := execMcpcheck(t, "lint", writeToolsFile(t, name+".json", content))
		if code != 1 || stderr != "" {
			t.Fatalf("%s: code %d stderr %q", name, code, stderr)
		}
		if first == "" {
			first = out
		} else if out != first {
			t.Errorf("%s output differs:\n%s\nvs\n%s", name, out, first)
		}
	}
}

func TestE2ELintExamplesWithBuiltBinary(t *testing.T) {
	code, out, stderr, _ := execMcpcheck(t, "lint", "../../examples/tools-clean.json")
	if code != 0 || stderr != "" || !strings.Contains(out, "0 errors, 0 warnings") {
		t.Errorf("clean: code %d stderr %q out %q", code, stderr, out)
	}
	code, out, stderr, _ = execMcpcheck(t, "lint", "../../examples/tools-bad.json")
	if code != 1 || stderr != "" || !strings.HasSuffix(out, "7 errors, 0 warnings\n") {
		t.Errorf("bad: code %d stderr %q out %q", code, stderr, out)
	}
}

func TestE2ELintJSONMatchesRunJSONFindings(t *testing.T) {
	server := writeServer(t, "", `"result":{"tools":[`+parityTools+`]}`)
	_, runOut, _, _ := execMcpcheck(t, "run", "--format", "json", "--", "sh", server)
	_, lintOut, _, _ := execMcpcheck(t, "lint", "--format", "json", writeToolsFile(t, "t.json", `[`+parityTools+`]`))
	var runDoc, lintDoc map[string]json.RawMessage
	if err := json.Unmarshal([]byte(runOut), &runDoc); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(lintOut), &lintDoc); err != nil {
		t.Fatalf("invalid lint JSON: %v\n%s", err, lintOut)
	}
	if string(runDoc["findings"]) != string(lintDoc["findings"]) {
		t.Errorf("findings differ:\n%s\n%s", lintDoc["findings"], runDoc["findings"])
	}
}
