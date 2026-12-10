package client

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/mohidhameed/mcpcheck/internal/fakemcp"
	"github.com/mohidhameed/mcpcheck/internal/lint"
)

// serveInit answers initialize with initResult, writing beforeInit first, and
// answers tools/list with an empty list after writing beforeList.
func serveInit(t *testing.T, beforeInit, initResult, beforeList string) *Session {
	t.Helper()
	conn := connect(t, func(r io.Reader, w io.Writer) {
		br := bufio.NewReader(r)
		for {
			line, err := br.ReadBytes('\n')
			if err != nil {
				return
			}
			var req struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
			}
			_ = json.Unmarshal(line, &req)
			switch req.Method {
			case "initialize":
				io.WriteString(w, beforeInit)
				fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":%s}`+"\n", req.ID, initResult)
			case "tools/list":
				io.WriteString(w, beforeList)
				fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"tools":[]}}`+"\n", req.ID)
			}
		}
	})
	session, err := Run(context.Background(), conn, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	return session
}

const validInit = `{"protocolVersion":"2025-06-18","serverInfo":{"name":"s","version":"1"}}`

func findingFor(session *Session, rule string) *lint.Finding {
	for i := range session.Findings {
		if session.Findings[i].Rule == rule {
			return &session.Findings[i]
		}
	}
	return nil
}

func TestNoisyServerGetsStdoutNoiseWarning(t *testing.T) {
	session, err := Run(context.Background(), connectFake(t, fakemcp.ModeNoisy), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	want := lint.Finding{
		Level: lint.LevelWarning, Rule: "stdout-noise", Tool: "-",
		Message: `server wrote non-JSON to stdout: "starting fakemcp..."`,
	}
	if len(session.Findings) != 1 || session.Findings[0] != want {
		t.Errorf("findings = %+v, want [%+v]", session.Findings, want)
	}
	if len(session.Tools) != 3 {
		t.Errorf("tools = %d, want 3", len(session.Tools))
	}
}

func TestStdoutNoiseShowsFirstLineTruncatedTo80Characters(t *testing.T) {
	long := strings.Repeat("é", 100)
	session := serveInit(t, "first "+long+"\nsecond line\n", validInit, "")
	finding := findingFor(session, "stdout-noise")
	if finding == nil {
		t.Fatalf("no stdout-noise finding in %+v", session.Findings)
	}
	want := fmt.Sprintf("server wrote non-JSON to stdout: %q", "first "+strings.Repeat("é", 74))
	if finding.Message != want {
		t.Errorf("message = %q, want %q", finding.Message, want)
	}
}

func TestNoiseAfterToolsListIsStillReported(t *testing.T) {
	session := serveInit(t, "", validInit, "late noise\n")
	if findingFor(session, "stdout-noise") == nil {
		t.Errorf("findings = %+v", session.Findings)
	}
}

func TestResponseWithUnsentIDIsAnError(t *testing.T) {
	for _, stray := range []string{
		`{"jsonrpc":"2.0","id":99,"result":{}}`,
		`{"jsonrpc":"2.0","id":"abc","result":{}}`,
	} {
		session := serveInit(t, stray+"\n", validInit, "")
		finding := findingFor(session, "id-mismatch")
		if finding == nil || finding.Level != lint.LevelError || finding.Tool != "-" {
			t.Errorf("stray %s: findings = %+v", stray, session.Findings)
		}
	}
}

func TestNullIDAndDuplicateReplyAreNotMismatches(t *testing.T) {
	session := serveInit(t, `{"jsonrpc":"2.0","id":null,"error":{"code":-32700,"message":"parse error"}}`+"\n", validInit,
		`{"jsonrpc":"2.0","id":1,"result":{}}`+"\n")
	if finding := findingFor(session, "id-mismatch"); finding != nil {
		t.Errorf("unexpected %+v", finding)
	}
}

func TestUnknownProtocolVersionIsAWarning(t *testing.T) {
	session := serveInit(t, "", `{"protocolVersion":"2030-01-01","serverInfo":{"name":"s"}}`, "")
	finding := findingFor(session, "protocol-version")
	if finding == nil || finding.Level != lint.LevelWarning || finding.Tool != "-" ||
		!strings.Contains(finding.Message, `"2030-01-01"`) {
		t.Errorf("findings = %+v", session.Findings)
	}
}

func TestKnownProtocolVersionsAreAccepted(t *testing.T) {
	for _, version := range knownProtocolVersions {
		session := serveInit(t, "", fmt.Sprintf(`{"protocolVersion":%q,"serverInfo":{"name":"s"}}`, version), "")
		if len(session.Findings) != 0 {
			t.Errorf("version %s: findings = %+v", version, session.Findings)
		}
	}
}

func TestMissingProtocolVersionIsAWarning(t *testing.T) {
	session := serveInit(t, "", `{"serverInfo":{"name":"s"}}`, "")
	if findingFor(session, "protocol-version") == nil {
		t.Errorf("findings = %+v", session.Findings)
	}
}

func TestMissingServerNameIsAnError(t *testing.T) {
	for _, initResult := range []string{
		`{"protocolVersion":"2025-06-18"}`,
		`{"protocolVersion":"2025-06-18","serverInfo":{"version":"1"}}`,
		`{"protocolVersion":"2025-06-18","serverInfo":{"name":""}}`,
	} {
		session := serveInit(t, "", initResult, "")
		finding := findingFor(session, "serverinfo-missing")
		if finding == nil || finding.Level != lint.LevelError || finding.Tool != "-" {
			t.Errorf("init %s: findings = %+v", initResult, session.Findings)
		}
	}
}
