package main

import (
	"strings"
	"testing"
)

func TestE2EMalformedToolEntriesNeverPanic(t *testing.T) {
	cases := map[string]string{
		"numeric name":        `{"name":5,"inputSchema":{"type":"object"}}`,
		"numeric description": `{"name":"a","description":5,"inputSchema":{"type":"object"}}`,
		"string schema":       `{"name":"a","description":"d","inputSchema":"object"}`,
		"null tool":           `null`,
	}
	for name, tool := range cases {
		t.Run(name, func(t *testing.T) {
			server := writeServer(t, "", `"result":{"tools":[`+tool+`]}`)
			code, stdout, stderr, _ := execMcpcheck(t, "run", "--timeout", "5s", "--", "sh", server)
			if strings.Contains(stderr+stdout, "goroutine") || strings.Contains(stderr+stdout, "panic") {
				t.Fatalf("crash output: %q %q", stdout, stderr)
			}
			if code == 0 {
				t.Errorf("exit 0 for malformed tool; stdout %q", stdout)
			}
			if code == 2 && !strings.Contains(stderr, "tools/list") {
				t.Errorf("stderr should name the failing step: %q", stderr)
			}
		})
	}
}

func TestE2EUnknownRunFlagExitsTwoWithMessage(t *testing.T) {
	code, stdout, stderr, _ := execMcpcheck(t, "run", "--bogus", "--", "true")
	if code != 2 || stdout != "" || !strings.Contains(stderr, "bogus") {
		t.Errorf("code %d stdout %q stderr %q", code, stdout, stderr)
	}
}

func TestE2ENullToolsIsEmptyList(t *testing.T) {
	server := writeServer(t, "", `"result":{"tools":null}`)
	code, stdout, stderr, _ := execMcpcheck(t, "run", "--", "sh", server)
	if code != 0 || !strings.Contains(stdout, "0 errors, 0 warnings") {
		t.Errorf("code %d stdout %q stderr %q", code, stdout, stderr)
	}
}
