package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func lintContent(t *testing.T, content string, flags ...string) (int, string, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tools.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return lintArgs(append(flags, path)...)
}

func TestLintEmptyToolListsAreClean(t *testing.T) {
	for _, content := range []string{`[]`, `{"tools":[]}`, `{"result":{"tools":[]}}`, "\n  []  \n"} {
		code, stdout, stderr := lintContent(t, content)
		if code != 0 || stderr != "" || !strings.HasSuffix(stdout, "0 errors, 0 warnings\n") {
			t.Errorf("%q: code %d, stdout %q, stderr %q", content, code, stdout, stderr)
		}
	}
}

func TestLintInputWithoutToolsExitsTwo(t *testing.T) {
	for _, content := range []string{"", "   \n", `{}`, `null`, `42`, `"x"`} {
		code, stdout, stderr := lintContent(t, content)
		if code != 2 || stdout != "" || stderr == "" {
			t.Errorf("%q: code %d, stdout %q, stderr %q", content, code, stdout, stderr)
		}
	}
}

func TestLintManyToolsWithOneBadInTheMiddle(t *testing.T) {
	var entries []string
	for i := 0; i < 5000; i++ {
		name := fmt.Sprintf("tool_%d", i)
		if i == 2500 {
			name = "bad name"
		}
		entries = append(entries, fmt.Sprintf(`{"name":%q,"description":"d","inputSchema":{"type":"object"}}`, name))
	}
	code, stdout, _ := lintContent(t, "["+strings.Join(entries, ",")+"]")
	if code != 1 || !strings.HasSuffix(stdout, "1 errors, 0 warnings\n") {
		t.Fatalf("code %d, tail %q", code, stdout[max(0, len(stdout)-80):])
	}
}

func TestLintDuplicateNameAcrossDistantEntries(t *testing.T) {
	content := `{"tools":[
	 {"name":"a","inputSchema":{"type":"object"}},
	 {"name":"b","inputSchema":{"type":"object"}},
	 {"name":"c","inputSchema":{"type":"object"}},
	 {"name":"a","inputSchema":{"type":"object"}}]}`
	code, stdout, _ := lintContent(t, content, "--format", "json")
	var parsed struct {
		Findings []struct{ Rule, Tool string } `json:"findings"`
	}
	if err := json.Unmarshal([]byte(stdout), &parsed); err != nil {
		t.Fatal(err)
	}
	dups := 0
	for _, finding := range parsed.Findings {
		if finding.Rule == "duplicate-name" {
			dups++
		}
	}
	if code != 1 || dups != 1 {
		t.Fatalf("code %d, duplicate-name findings %d: %s", code, dups, stdout)
	}
}

func TestLintNewlineInToolNameStaysOnOneTextLine(t *testing.T) {
	content := `[{"name":"héllo\nsecond","inputSchema":{"type":"object"}},
	{"name":"日本語","inputSchema":{"type":"object"}}]`
	code, stdout, _ := lintContent(t, content)
	if code != 1 {
		t.Fatalf("code = %d", code)
	}
	for _, line := range strings.Split(strings.TrimSuffix(stdout, "\n"), "\n") {
		if strings.HasPrefix(line, "second") {
			t.Fatalf("raw newline from tool name split a line: %q", stdout)
		}
	}
}

func TestLintJSONOutputForOddNamesIsValid(t *testing.T) {
	content := `{"tools":[{"name":"na me \"q\"","inputSchema":{"type":"object"}}]}`
	_, stdout, _ := lintContent(t, content, "--format", "json")
	if !json.Valid([]byte(stdout)) {
		t.Fatalf("invalid JSON: %q", stdout)
	}
}

func TestLintVeryLongDescription(t *testing.T) {
	long := strings.Repeat("x", 5<<20)
	content := `{"tools":[{"name":"ok","description":"` + long + `","inputSchema":{"type":"object"}}]}`
	code, stdout, stderr := lintContent(t, content)
	if code != 0 || stderr != "" || !strings.HasSuffix(stdout, "0 errors, 0 warnings\n") {
		t.Fatalf("code %d, stderr %q", code, stderr)
	}
}

func TestLintFileWithUTF8BOMIsAccepted(t *testing.T) {
	code, stdout, stderr := lintContent(t, "\xef\xbb\xbf"+`{"tools":[]}`)
	if code != 0 {
		t.Fatalf("code %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}
