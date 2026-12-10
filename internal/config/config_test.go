package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestParseSortsEntriesAndReadsCommandFields(t *testing.T) {
	entries, err := Parse([]byte(`{"mcpServers": {
		"zeta": {"command": "node", "args": ["a.js", "--x"], "env": {"K": "v"}},
		"alpha": {"command": "uvx"}
	}}`))
	if err != nil {
		t.Fatal(err)
	}
	want := []Entry{
		{Name: "alpha", Command: "uvx"},
		{Name: "zeta", Command: "node", Args: []string{"a.js", "--x"}, Env: map[string]string{"K": "v"}},
	}
	if !reflect.DeepEqual(entries, want) {
		t.Fatalf("got %+v, want %+v", entries, want)
	}
	if !entries[0].Stdio() || !entries[1].Stdio() {
		t.Fatal("command entries must be stdio")
	}
}

func TestParseURLEntryIsNotStdio(t *testing.T) {
	entries, err := Parse([]byte(`{"mcpServers": {"remote": {"url": "https://example.com/sse"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Stdio() || entries[0].URL != "https://example.com/sse" {
		t.Fatalf("unexpected entries: %+v", entries)
	}
}

func TestParseCommandWinsOverURL(t *testing.T) {
	entries, err := Parse([]byte(`{"mcpServers": {"both": {"command": "x", "url": "http://h"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if !entries[0].Stdio() {
		t.Fatal("entry with command should be stdio")
	}
}

func TestParseEmptyServersIsValid(t *testing.T) {
	entries, err := Parse([]byte(`{"mcpServers": {}}`))
	if err != nil || len(entries) != 0 {
		t.Fatalf("entries=%v err=%v", entries, err)
	}
}

func TestParseAcceptsBOM(t *testing.T) {
	if _, err := Parse([]byte("\xef\xbb\xbf" + `{"mcpServers": {"a": {"command": "x"}}}`)); err != nil {
		t.Fatal(err)
	}
}

func TestParseMalformedInput(t *testing.T) {
	cases := map[string]struct{ content, message string }{
		"empty":             {``, "invalid config JSON"},
		"not json":          {`mcpServers`, "invalid config JSON"},
		"truncated":         {`{"mcpServers": {"a": {"command": "x"}`, "invalid config JSON"},
		"trailing data":     {`{"mcpServers": {}} {}`, "after the top-level object"},
		"missing key":       {`{"servers": {}}`, `no "mcpServers" object`},
		"null servers":      {`{"mcpServers": null}`, `no "mcpServers" object`},
		"servers is array":  {`{"mcpServers": []}`, "invalid config JSON"},
		"top level array":   {`[]`, "invalid config JSON"},
		"no command or url": {`{"mcpServers": {"a": {}}}`, `server "a" has neither command nor url`},
		"command not str":   {`{"mcpServers": {"a": {"command": 5}}}`, "invalid config JSON"},
		"args not strings":  {`{"mcpServers": {"a": {"command": "x", "args": [1]}}}`, "invalid config JSON"},
		"env not strings":   {`{"mcpServers": {"a": {"command": "x", "env": {"K": 1}}}}`, "invalid config JSON"},
		"entry is null":     {`{"mcpServers": {"a": null}}`, `server "a" has neither command nor url`},
	}
	for label, tc := range cases {
		_, err := Parse([]byte(tc.content))
		if err == nil || !strings.Contains(err.Error(), tc.message) {
			t.Errorf("%s: err = %v, want containing %q", label, err, tc.message)
		}
	}
}

func TestLoadReadsFileAndNamesPathInErrors(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "good.json")
	if err := os.WriteFile(good, []byte(`{"mcpServers": {"a": {"command": "x"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	entries, err := Load(good)
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries=%v err=%v", entries, err)
	}

	bad := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(bad, []byte(`{`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(bad); err == nil || !strings.Contains(err.Error(), bad) {
		t.Fatalf("error should name the path, got %v", err)
	}
	if _, err := Load(filepath.Join(dir, "missing.json")); !os.IsNotExist(err) {
		t.Fatalf("want not-exist error, got %v", err)
	}
}
