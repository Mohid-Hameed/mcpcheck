// Package config reads Claude Desktop / Cursor style mcpServers files.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
)

// Entry is one server from the mcpServers object.
type Entry struct {
	Name    string
	Command string
	Args    []string
	Env     map[string]string
	// URL is set for remote (HTTP/SSE) servers, which mcpcheck cannot start.
	URL string
}

// Stdio reports whether the entry is started as a child process.
func (e Entry) Stdio() bool { return e.Command != "" }

type rawEntry struct {
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
	URL     string            `json:"url"`
}

// Load reads and parses the file at path.
func Load(path string) ([]Entry, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	entries, err := Parse(content)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return entries, nil
}

// Parse decodes a config file and returns its servers sorted by name.
// An entry with both command and url is treated as a stdio server.
func Parse(content []byte) ([]Entry, error) {
	content = bytes.TrimPrefix(content, []byte("\xef\xbb\xbf"))

	decoder := json.NewDecoder(bytes.NewReader(content))
	var document struct {
		MCPServers map[string]rawEntry `json:"mcpServers"`
	}
	if err := decoder.Decode(&document); err != nil {
		return nil, fmt.Errorf("invalid config JSON: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, errors.New("invalid config JSON: unexpected data after the top-level object")
	}
	if document.MCPServers == nil {
		return nil, errors.New(`config has no "mcpServers" object`)
	}

	entries := make([]Entry, 0, len(document.MCPServers))
	for name, raw := range document.MCPServers {
		if raw.Command == "" && raw.URL == "" {
			return nil, fmt.Errorf("server %q has neither command nor url", name)
		}
		entries = append(entries, Entry{
			Name:    name,
			Command: raw.Command,
			Args:    raw.Args,
			Env:     raw.Env,
			URL:     raw.URL,
		})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	return entries, nil
}
