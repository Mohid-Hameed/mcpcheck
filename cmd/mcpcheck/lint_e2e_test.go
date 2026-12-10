package main

import (
	"strings"
	"testing"
)

func TestE2EWarnModeFullOutput(t *testing.T) {
	fake := buildFakemcp(t)
	code, stdout, stderr, _ := execMcpcheck(t, "run", "--", fake, "-mode", "warn")
	want := "server: fakemcp 0.1.0 (protocol 2025-06-18)\n" +
		"handshake ok: 3 tools\n  - echo\n  - add\n  - search\n" +
		"warning array-unbounded search: array property \"tags\" has no maxItems\n" +
		"warning description-missing search: property \"limit\" has no description\n" +
		"0 errors, 2 warnings\n"
	if code != 0 || stderr != "" || stdout != want {
		t.Errorf("code %d stderr %q stdout %q\nwant %q", code, stderr, stdout, want)
	}
}

func TestE2EBadModeFullOutput(t *testing.T) {
	fake := buildFakemcp(t)
	code, stdout, stderr, _ := execMcpcheck(t, "run", "--", fake, "-mode", "bad")
	want := "server: fakemcp 0.1.0 (protocol 2025-06-18)\n" +
		"handshake ok: 4 tools\n  - echo\n  - echo\n  - read file\n  - shout\n" +
		"error duplicate-name echo: more than one tool is named \"echo\"\n" +
		"error name-invalid read file: name \"read file\" must match ^[a-zA-Z0-9_-]{1,64}$\n" +
		"error schema-root-type shout: root type must be \"object\", got \"string\"\n" +
		"3 errors, 0 warnings\n"
	if code != 1 || stderr != "" || stdout != want {
		t.Errorf("code %d stderr %q stdout %q\nwant %q", code, stderr, stdout, want)
	}
}

func TestE2ERealisticMixedToolList(t *testing.T) {
	tools := `{"name":"zeta","description":"z","inputSchema":{"type":"object","properties":{"ids":{"type":"array","description":"ids"}},"required":["ids","missing"]}},` +
		`{"name":"alpha","inputSchema":{"type":"object","properties":{"q":{"type":"string","description":"q"}}}},` +
		`{"name":"mid","description":"m"}`
	server := writeServer(t, "", `"result":{"tools":[`+tools+`]}`)
	code, stdout, stderr, _ := execMcpcheck(t, "run", "--", "sh", server)
	want := "server: shellsrv 9.9 (protocol 2025-06-18)\n" +
		"handshake ok: 3 tools\n  - zeta\n  - alpha\n  - mid\n" +
		"warning description-missing alpha: tool has no description\n" +
		"error schema-missing mid: tool has no inputSchema\n" +
		"warning array-unbounded zeta: array property \"ids\" has no maxItems\n" +
		"error required-unknown zeta: required key \"missing\" is not in properties\n" +
		"2 errors, 2 warnings\n"
	if code != 1 || stderr != "" {
		t.Errorf("code %d stderr %q", code, stderr)
	}
	if stdout != want {
		t.Errorf("stdout = %q\nwant %q", stdout, want)
	}
}

func TestE2EEveryFindingIsOneLine(t *testing.T) {
	server := writeServer(t, "", `"result":{"tools":[{"name":"bad\\nname","description":"d","inputSchema":{"type":"object"}}]}`)
	code, stdout, _, _ := execMcpcheck(t, "run", "--", "sh", server)
	if code != 1 {
		t.Fatalf("code %d, stdout %q", code, stdout)
	}
	var findingLines int
	for _, line := range strings.Split(stdout, "\n") {
		switch {
		case strings.HasPrefix(line, "error "), strings.HasPrefix(line, "warning "):
			findingLines++
		case line == "", strings.HasPrefix(line, "server:"), strings.HasPrefix(line, "handshake"),
			strings.HasPrefix(line, "  - "), strings.HasSuffix(line, "warnings"):
		default:
			t.Errorf("finding spilled onto an extra line: %q in %q", line, stdout)
		}
	}
	if findingLines != 1 {
		t.Errorf("finding lines = %d in %q", findingLines, stdout)
	}
}
