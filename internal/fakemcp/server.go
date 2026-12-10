// Package fakemcp is a minimal MCP server for tests and demos. It speaks
// newline-delimited JSON-RPC and misbehaves on request through its mode.
package fakemcp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// Server modes.
const (
	// ModeGood completes the handshake and lists three tools.
	ModeGood = "good"
	// ModeHang answers initialize but never answers tools/list.
	ModeHang = "hang"
	// ModeCrash stops serving right after answering initialize.
	ModeCrash = "crash"
)

// ErrCrashed is returned by Serve in crash mode so a wrapping process can exit
// with a failure status, like a server that died.
var ErrCrashed = errors.New("fakemcp: simulated crash after initialize")

const protocolVersion = "2025-06-18"

type request struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
}

type reply struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *replyError     `json:"error,omitempty"`
}

type replyError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

var tools = []map[string]any{
	{
		"name":        "echo",
		"description": "Return the given text unchanged.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"text": map[string]any{"type": "string", "description": "Text to echo."},
			},
			"required": []string{"text"},
		},
	},
	{
		"name":        "add",
		"description": "Add two numbers.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"a": map[string]any{"type": "number", "description": "First addend."},
				"b": map[string]any{"type": "number", "description": "Second addend."},
			},
			"required": []string{"a", "b"},
		},
	},
	{
		"name":        "search",
		"description": "Search documents for a query.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{"type": "string", "description": "Search terms."},
				"limit": map[string]any{"type": "integer", "description": "Maximum number of hits."},
			},
			"required": []string{"query"},
		},
	},
}

// Serve reads requests from r and writes responses to w until r ends. It
// returns nil when r ends, ErrCrashed in crash mode, and an error for an
// unknown mode or an I/O failure.
func Serve(mode string, r io.Reader, w io.Writer) error {
	switch mode {
	case ModeGood, ModeHang, ModeCrash:
	default:
		return fmt.Errorf("fakemcp: unknown mode %q (want good, hang or crash)", mode)
	}

	// bufio.Reader rather than Scanner so long request lines are not rejected.
	br := bufio.NewReader(r)
	for {
		line, readErr := br.ReadBytes('\n')
		if line = bytes.TrimSpace(line); len(line) > 0 {
			if err := respond(mode, line, w); err != nil {
				return err
			}
		}
		if readErr == io.EOF {
			return nil
		}
		if readErr != nil {
			return fmt.Errorf("fakemcp: read: %w", readErr)
		}
	}
}

func respond(mode string, line []byte, w io.Writer) error {
	var req request
	if err := json.Unmarshal(line, &req); err != nil {
		return writeReply(w, reply{ID: json.RawMessage("null"), Error: &replyError{Code: -32700, Message: "parse error"}})
	}
	// Notifications carry no id and get no response.
	if len(req.ID) == 0 {
		return nil
	}

	switch req.Method {
	case "initialize":
		err := writeReply(w, reply{ID: req.ID, Result: map[string]any{
			"protocolVersion": protocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "fakemcp", "version": "0.1.0"},
		}})
		if err == nil && mode == ModeCrash {
			return ErrCrashed
		}
		return err
	case "tools/list":
		if mode == ModeHang {
			return nil
		}
		return writeReply(w, reply{ID: req.ID, Result: map[string]any{"tools": tools}})
	default:
		return writeReply(w, reply{ID: req.ID, Error: &replyError{Code: -32601, Message: "method not found: " + req.Method}})
	}
}

func writeReply(w io.Writer, rep reply) error {
	rep.JSONRPC = "2.0"
	line, err := json.Marshal(rep)
	if err != nil {
		return fmt.Errorf("fakemcp: encode reply: %w", err)
	}
	if _, err := w.Write(append(line, '\n')); err != nil {
		return fmt.Errorf("fakemcp: write: %w", err)
	}
	return nil
}
