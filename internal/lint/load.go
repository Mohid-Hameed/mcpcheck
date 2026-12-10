package lint

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// toolsEnvelope matches both a tools/list result and a full JSON-RPC
// response that wraps one. Fields stay raw so absence can be told apart
// from an empty list.
type toolsEnvelope struct {
	Tools  json.RawMessage `json:"tools"`
	Result json.RawMessage `json:"result"`
	Error  json.RawMessage `json:"error"`
}

// LoadTools reads a saved tools/list payload. It accepts a bare array of
// tools, a result object ({"tools": [...]}), or a full JSON-RPC response
// ({"result": {"tools": [...]}}).
func LoadTools(r io.Reader) ([]Tool, error) {
	// Windows editors prepend a BOM, which encoding/json rejects.
	buffered := bufio.NewReader(r)
	if prefix, err := buffered.Peek(3); err == nil && bytes.Equal(prefix, []byte("\xef\xbb\xbf")) {
		buffered.Discard(3)
	}
	dec := json.NewDecoder(buffered)
	var document json.RawMessage
	if err := dec.Decode(&document); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("empty input: expected JSON")
		}
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("invalid JSON: unexpected data after the first value")
	}

	if bytes.HasPrefix(document, []byte("[")) {
		return decodeTools(document)
	}

	var envelope toolsEnvelope
	if err := json.Unmarshal(document, &envelope); err != nil {
		return nil, fmt.Errorf("expected an object or an array of tools: %w", err)
	}
	if !isAbsent(envelope.Result) {
		var inner toolsEnvelope
		if err := json.Unmarshal(envelope.Result, &inner); err != nil {
			return nil, fmt.Errorf("invalid result: %w", err)
		}
		envelope.Tools = inner.Tools
	}
	if envelope.Tools == nil {
		if !isAbsent(envelope.Error) {
			return nil, errors.New("input is a JSON-RPC error response, not a tools/list result")
		}
		return nil, errors.New(`no "tools" array found`)
	}
	return decodeTools(envelope.Tools)
}

func decodeTools(raw json.RawMessage) ([]Tool, error) {
	var tools []Tool
	if err := json.Unmarshal(raw, &tools); err != nil {
		return nil, fmt.Errorf(`invalid "tools" array: %w`, err)
	}
	return tools, nil
}
