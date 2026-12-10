// Package client runs the MCP startup sequence over a jsonrpc.Conn.
package client

import (
	"context"
	"encoding/json"
	"fmt"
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

// maxToolPages bounds pagination so a server that keeps returning new cursors
// cannot keep the check running forever.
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
	cursor := ""
	sentCursors := map[string]bool{}
	for page := 0; page < maxToolPages; page++ {
		var params any
		if cursor != "" {
			params = map[string]any{"cursor": cursor}
		}
		raw, err := call(ctx, conn, StepToolsList, params, stepTimeout)
		if err != nil {
			return nil, err
		}
		var list struct {
			Tools      []Tool `json:"tools"`
			NextCursor string `json:"nextCursor"`
		}
		if err := json.Unmarshal(raw, &list); err != nil {
			return nil, &StepError{Step: StepToolsList, Err: fmt.Errorf("invalid result: %w", err)}
		}
		session.Tools = append(session.Tools, list.Tools...)
		if list.NextCursor == "" {
			return session, nil
		}
		if sentCursors[list.NextCursor] {
			session.Findings = append(session.Findings, lint.Finding{
				Level:   lint.LevelError,
				Rule:    "pagination-loop",
				Tool:    "-",
				Message: fmt.Sprintf("tools/list returned cursor %q again", list.NextCursor),
			})
			return session, nil
		}
		sentCursors[list.NextCursor] = true
		cursor = list.NextCursor
	}
	return nil, &StepError{Step: StepToolsList, Err: fmt.Errorf("more than %d pages", maxToolPages)}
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
