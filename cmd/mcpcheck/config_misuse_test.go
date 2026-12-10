package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mohidhameed/mcpcheck/internal/config"
	"github.com/mohidhameed/mcpcheck/internal/report"
)

func rejectingRunner(t *testing.T) entryRunner {
	return func(context.Context, config.Entry, time.Duration) report.Result {
		t.Error("runner must not be called when the config is rejected")
		return report.Result{}
	}
}

func requireConfigRejected(t *testing.T, label string, args []string, wantStderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := checkConfig(args, &out, &errOut, rejectingRunner(t))
	if code != report.ExitUnable {
		t.Errorf("%s: exit = %d, want 2; stderr=%q", label, code, errOut.String())
	}
	if out.Len() != 0 {
		t.Errorf("%s: stdout should be empty, got %q", label, out.String())
	}
	if !strings.Contains(errOut.String(), wantStderr) {
		t.Errorf("%s: stderr = %q, want it to contain %q", label, errOut.String(), wantStderr)
	}
	if strings.Contains(errOut.String(), "goroutine ") || strings.Contains(errOut.String(), "panic") {
		t.Errorf("%s: stderr looks like a stack trace: %q", label, errOut.String())
	}
}

func TestConfigMalformedFilesExitTwoWithoutStdout(t *testing.T) {
	cases := map[string]string{
		"empty file":         ``,
		"whitespace only":    "  \n",
		"truncated":          `{"mcpServers": {"a": {"command": "x"`,
		"trailing garbage":   `{"mcpServers": {}} {"x":1}`,
		"top-level array":    `[]`,
		"top-level null":     `null`,
		"missing mcpServers": `{"servers": {}}`,
		"null mcpServers":    `{"mcpServers": null}`,
		"array mcpServers":   `{"mcpServers": []}`,
		"string entry":       `{"mcpServers": {"a": "node server.js"}}`,
		"null entry":         `{"mcpServers": {"a": null}}`,
		"empty entry":        `{"mcpServers": {"a": {}}}`,
		"empty command":      `{"mcpServers": {"a": {"command": ""}}}`,
		"args not array":     `{"mcpServers": {"a": {"command": "x", "args": "-y"}}}`,
		"args with number":   `{"mcpServers": {"a": {"command": "x", "args": [1]}}}`,
		"env value number":   `{"mcpServers": {"a": {"command": "x", "env": {"K": 1}}}}`,
		"command not string": `{"mcpServers": {"a": {"command": ["x"]}}}`,
	}
	for label, content := range cases {
		for _, format := range []string{"text", "json"} {
			requireConfigRejected(t, label+"/"+format,
				[]string{"--format", format, writeConfig(t, content)}, "mcpcheck config:")
		}
	}
}

func TestConfigEmptyEntryErrorNamesTheServer(t *testing.T) {
	requireConfigRejected(t, "named entry",
		[]string{writeConfig(t, `{"mcpServers": {"good": {"command": "x"}, "broken-one": {}}}`)}, "broken-one")
}

func TestConfigUnreadablePathsExitTwoNamingThePath(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "nope.json")
	requireConfigRejected(t, "missing file", []string{missing}, "nope.json")
	requireConfigRejected(t, "directory", []string{dir}, "mcpcheck config:")
}

func TestConfigArgumentMisuseExitsTwo(t *testing.T) {
	file := writeConfig(t, `{"mcpServers": {"a": {"command": "x"}}}`)
	cases := map[string][]string{
		"no file":            {},
		"two files":          {file, file},
		"flag after file":    {file, "--only", "a"},
		"unknown flag":       {"--bogus", file},
		"zero timeout":       {"--timeout", "0", file},
		"negative timeout":   {"--timeout", "-1s", file},
		"timeout no unit":    {"--timeout", "10", file},
		"timeout garbage":    {"--timeout", "soon", file},
		"format xml":         {"--format", "xml", file},
		"format uppercase":   {"--format", "JSON", file},
		"format empty":       {"--format", "", file},
		"only missing value": {file, "--only"},
		"only unknown":       {"--only", "ghost", file},
		"only wrong case":    {"--only", "A", file},
	}
	for label, args := range cases {
		var out, errOut bytes.Buffer
		code := checkConfig(args, &out, &errOut, rejectingRunner(t))
		if code != report.ExitUnable || out.Len() != 0 || errOut.Len() == 0 {
			t.Errorf("%s: code=%d stdout=%q stderr=%q, want 2, empty stdout, a message", label, code, out.String(), errOut.String())
		}
	}
}

func TestConfigOnlyStillValidatesOtherEntries(t *testing.T) {
	requireConfigRejected(t, "invalid sibling",
		[]string{"--only", "a", writeConfig(t, `{"mcpServers": {"a": {"command": "x"}, "b": {}}}`)}, `"b"`)
}

func TestConfigRealRunnerUnstartableServersFailWithoutHanging(t *testing.T) {
	path := writeConfig(t, `{"mcpServers": {
	  "a-bad-env": {"command": "/definitely/not/here", "env": {"": "x", "A=B": "y"}},
	  "b-missing": {"command": "/definitely/not/here/either"}
	}}`)
	var out, errOut bytes.Buffer
	done := make(chan int, 1)
	go func() { done <- checkConfig([]string{"--timeout", "500ms", path}, &out, &errOut, startAndCheck) }()
	select {
	case code := <-done:
		if code != report.ExitUnable {
			t.Errorf("exit = %d, want 2; stdout=%q stderr=%q", code, out.String(), errOut.String())
		}
		for _, want := range []string{"== a-bad-env ==", "== b-missing ==", "0/2 servers ok"} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("stdout missing %q:\n%s", want, out.String())
			}
		}
	case <-time.After(15 * time.Second):
		t.Fatal("config run hung")
	}
}

func TestConfigJSONFailingWriterExitsTwo(t *testing.T) {
	path := writeConfig(t, `{"mcpServers": {"a": {"command": "x", "args": ["good"]}}}`)
	var checked []string
	var errOut bytes.Buffer
	code := checkConfig([]string{"--format", "json", path}, errWriter{}, &errOut, pipeRunner(t, &checked))
	if code != report.ExitUnable || errOut.Len() == 0 {
		t.Errorf("code=%d stderr=%q, want 2 with a message", code, errOut.String())
	}
}
