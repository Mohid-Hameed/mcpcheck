// Package client runs the MCP startup sequence over a jsonrpc.Conn.
package client

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/mohidhameed/mcpcheck/internal/jsonrpc"
	"github.com/mohidhameed/mcpcheck/internal/lint"
	"github.com/mohidhameed/mcpcheck/internal/version"
)

// ProtocolVersion is the MCP revision mcpcheck announces in initialize.
const ProtocolVersion = "2025-06-18"

// Step names used in StepError.
const (
	StepInitialize  = "initialize"
	StepInitialized = "notifications/initialized"
	StepToolsList   = "tools/list"
)

// knownProtocolVersions are the MCP revisions mcpcheck recognizes.
var knownProtocolVersions = []string{"2024-11-05", "2025-03-26", "2025-06-18"}

// maxStdoutLineShown limits how much of the first stray stdout line goes into
// the finding message.
const maxStdoutLineShown = 80

// maxToolPages bounds pagination so a server that keeps returning new cursors
// cannot keep the check running forever. The limit of 50 is the documented
// behavior of mcpcheck: a server that needs more pages fails at tools/list
// (exit 2) instead of being followed further.
const maxToolPages = 50

// Tool is one entry of a tools/list result. The schema stays raw so lint rules
// can inspect exactly what the server sent.
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"inputSchema,omitempty"`
}

// Session is the outcome of a completed handshake.
type Session struct {
	ServerName      string
	ServerVersion   string
	ProtocolVersion string
	Tools           []Tool
	// Findings are protocol problems seen during the session, as opposed to
	// problems in the tool schemas.
	Findings []lint.Finding
}

// StepError reports which step of the handshake failed and why.
type StepError struct {
	Step string
	Err  error
}

func (e *StepError) Error() string { return fmt.Sprintf("%s: %v", e.Step, e.Err) }

func (e *StepError) Unwrap() error { return e.Err }

// Run performs initialize, notifications/initialized and tools/list (following
// nextCursor) on conn. Each request gets its own stepTimeout.
func Run(ctx context.Context, conn *jsonrpc.Conn, stepTimeout time.Duration) (*Session, error) {
	initParams := map[string]any{
		"protocolVersion": ProtocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "mcpcheck", "version": version.Version},
	}
	raw, err := call(ctx, conn, StepInitialize, initParams, stepTimeout)
	if err != nil {
		return nil, err
	}
	var initResult struct {
		ProtocolVersion string `json:"protocolVersion"`
		ServerInfo      struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"serverInfo"`
	}
	if err := json.Unmarshal(raw, &initResult); err != nil {
		return nil, &StepError{Step: StepInitialize, Err: fmt.Errorf("invalid result: %w", err)}
	}

	if err := conn.Notify(StepInitialized, nil); err != nil {
		return nil, &StepError{Step: StepInitialized, Err: err}
	}

	session := &Session{
		ServerName:      initResult.ServerInfo.Name,
		ServerVersion:   initResult.ServerInfo.Version,
		ProtocolVersion: initResult.ProtocolVersion,
	}
	session.Findings = append(session.Findings, initializeFindings(session)...)
	if err := listTools(ctx, conn, session, stepTimeout); err != nil {
		return nil, err
	}
	session.Findings = append(session.Findings, connectionFindings(conn)...)
	return session, nil
}

// listTools follows nextCursor and appends every page's tools to session. A
// repeating cursor ends the listing with a finding rather than an error, so the
// tools collected so far are still linted.
func listTools(ctx context.Context, conn *jsonrpc.Conn, session *Session, stepTimeout time.Duration) error {
	cursor := ""
	sentCursors := map[string]bool{}
	for page := 0; page < maxToolPages; page++ {
		var params any
		if cursor != "" {
			params = map[string]any{"cursor": cursor}
		}
		raw, err := call(ctx, conn, StepToolsList, params, stepTimeout)
		if err != nil {
			return err
		}
		var list struct {
			Tools      []Tool `json:"tools"`
			NextCursor string `json:"nextCursor"`
		}
		if err := json.Unmarshal(raw, &list); err != nil {
			return &StepError{Step: StepToolsList, Err: fmt.Errorf("invalid result: %w", err)}
		}
		session.Tools = append(session.Tools, list.Tools...)
		if list.NextCursor == "" {
			return nil
		}
		if sentCursors[list.NextCursor] {
			session.Findings = append(session.Findings, protocolFinding(lint.LevelError, "pagination-loop",
				fmt.Sprintf("tools/list returned cursor %q again", list.NextCursor)))
			return nil
		}
		sentCursors[list.NextCursor] = true
		cursor = list.NextCursor
	}
	return &StepError{Step: StepToolsList, Err: fmt.Errorf("more than %d pages", maxToolPages)}
}

func initializeFindings(session *Session) []lint.Finding {
	var findings []lint.Finding
	if !slices.Contains(knownProtocolVersions, session.ProtocolVersion) {
		findings = append(findings, protocolFinding(lint.LevelWarning, "protocol-version",
			fmt.Sprintf("server answered protocolVersion %q, expected one of %s",
				session.ProtocolVersion, strings.Join(knownProtocolVersions, ", "))))
	}
	if session.ServerName == "" {
		findings = append(findings, protocolFinding(lint.LevelError, "serverinfo-missing",
			"initialize result has no serverInfo.name"))
	}
	return findings
}

// connectionFindings reports what the connection saw outside matched
// request/response pairs. It runs after the last step so late output counts.
func connectionFindings(conn *jsonrpc.Conn) []lint.Finding {
	var findings []lint.Finding
	if skipped := conn.Skipped(); len(skipped) > 0 {
		findings = append(findings, protocolFinding(lint.LevelWarning, "stdout-noise",
			fmt.Sprintf("server wrote non-JSON to stdout: %q", truncateRunes(skipped[0], maxStdoutLineShown))))
	}
	if unknown := conn.UnknownIDs(); len(unknown) > 0 {
		findings = append(findings, protocolFinding(lint.LevelError, "id-mismatch",
			fmt.Sprintf("received a response with id %s, which was never sent", unknown[0])))
	}
	return findings
}

func protocolFinding(level, rule, message string) lint.Finding {
	return lint.Finding{Level: level, Rule: rule, Tool: "-", Message: message}
}

func truncateRunes(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit])
}

func call(ctx context.Context, conn *jsonrpc.Conn, step string, params any, timeout time.Duration) (json.RawMessage, error) {
	stepCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	raw, err := conn.Call(stepCtx, step, params)
	if err != nil {
		return nil, &StepError{Step: step, Err: describe(err, timeout)}
	}
	return raw, nil
}

func describe(err error, timeout time.Duration) error {
	if err == context.DeadlineExceeded {
		return fmt.Errorf("no response within %s: %w", timeout, err)
	}
	return err
}
