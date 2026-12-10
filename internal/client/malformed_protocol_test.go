package client

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"
)

// serveRaw answers initialize and tools/list with the given raw result JSON.
func serveRaw(t *testing.T, initResult, listResult string) (*Session, error) {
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
				fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":%s}`+"\n", req.ID, initResult)
			case "tools/list":
				fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":%s}`+"\n", req.ID, listResult)
			}
		}
	})
	return Run(context.Background(), conn, 2*time.Second)
}

func requireStepError(t *testing.T, label string, session *Session, err error, step string) {
	t.Helper()
	var stepErr *StepError
	if !errors.As(err, &stepErr) || stepErr.Step != step {
		t.Fatalf("%s: err = %v, session = %+v; want StepError at %s", label, err, session, step)
	}
	if !strings.Contains(err.Error(), step) {
		t.Fatalf("%s: message %q does not name the step", label, err)
	}
}

func TestNonStringNextCursorIsToolsListError(t *testing.T) {
	for _, cursor := range []string{`7`, `{"a":1}`, `["x"]`, `true`} {
		session, err := serveRaw(t, validInit, `{"tools":[],"nextCursor":`+cursor+`}`)
		requireStepError(t, "nextCursor "+cursor, session, err, StepToolsList)
	}
}

func TestToolsThatIsNotAnArrayIsToolsListError(t *testing.T) {
	for _, tools := range []string{`{"a":1}`, `"x"`, `5`} {
		session, err := serveRaw(t, validInit, `{"tools":`+tools+`}`)
		requireStepError(t, "tools "+tools, session, err, StepToolsList)
	}
}

func TestNonObjectToolsListResultIsNotAccepted(t *testing.T) {
	for _, result := range []string{`"nope"`, `[]`, `3`} {
		session, err := serveRaw(t, validInit, result)
		requireStepError(t, "tools/list result "+result, session, err, StepToolsList)
	}
}

func TestMalformedInitializeFieldsNeverPanic(t *testing.T) {
	for _, initResult := range []string{
		`"hello"`, `[]`, `42`,
		`{"protocolVersion":20250618,"serverInfo":{"name":"s"}}`,
		`{"protocolVersion":"2025-06-18","serverInfo":"s"}`,
		`{"protocolVersion":"2025-06-18","serverInfo":{"name":["s"]}}`,
	} {
		session, err := serveRaw(t, initResult, `{"tools":[]}`)
		if err != nil {
			requireStepError(t, "initialize "+initResult, session, err, StepInitialize)
			continue
		}
		if findingFor(session, "serverinfo-missing") == nil {
			t.Errorf("initialize %s accepted without a serverinfo-missing finding: %+v", initResult, session.Findings)
		}
	}
}

func TestPaginationLoopStillReportsToolsCollectedBeforeIt(t *testing.T) {
	conn := serveTools(t, func(cursor string) string {
		return `{"tools":[{"name":"t` + cursor + `"}],"nextCursor":"a"}`
	})
	session, err := Run(context.Background(), conn, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if len(session.Tools) != 2 {
		t.Fatalf("tools = %d, want 2 collected before the repeat", len(session.Tools))
	}
	if f := findingFor(session, "pagination-loop"); f == nil || f.Tool != "-" || f.Level != "error" {
		t.Fatalf("pagination-loop finding = %+v", f)
	}
}
