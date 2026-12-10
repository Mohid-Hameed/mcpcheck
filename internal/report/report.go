// Package report turns the outcome of a server check into output and an exit code.
package report

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"unicode"

	"github.com/mohidhameed/mcpcheck/internal/lint"
)

// Exit codes: 0 no lint errors, 1 lint errors found, 2 the server could not be
// checked.
const (
	ExitOK     = 0
	ExitErrors = 1
	ExitUnable = 2
)

type Server struct {
	Name            string
	Version         string
	ProtocolVersion string
}

// Failure describes a handshake that did not finish. Step is empty when the
// error is not tied to one handshake step.
type Failure struct {
	Step          string
	Reason        string
	SkippedStdout []string
	Stderr        []string
}

// Result is the outcome of checking one server. Failure is nil when the
// handshake completed. Offline marks a lint of a saved tool list, which has no
// server to describe.
type Result struct {
	Offline  bool
	Server   Server
	Tools    []string
	Findings []lint.Finding
	Failure  *Failure
}

// ExitCode maps a result to the process exit code.
func ExitCode(r Result) int {
	if r.Failure != nil {
		return ExitUnable
	}
	for _, finding := range r.Findings {
		if finding.Level == lint.LevelError {
			return ExitErrors
		}
	}
	return ExitOK
}

// Text writes the human-readable report. A failed result is a diagnostic, so
// callers should pass their error stream for it and their output stream otherwise.
func Text(w io.Writer, r Result) error {
	if r.Failure != nil {
		return textFailure(w, r.Failure)
	}
	if r.Offline {
		if _, err := fmt.Fprintf(w, "%d tools\n", len(r.Tools)); err != nil {
			return err
		}
	} else if _, err := fmt.Fprintf(w, "server: %s %s (protocol %s)\nhandshake ok: %d tools\n",
		r.Server.Name, r.Server.Version, r.Server.ProtocolVersion, len(r.Tools)); err != nil {
		return err
	}
	for _, name := range r.Tools {
		if _, err := fmt.Fprintf(w, "  - %s\n", singleLine(name)); err != nil {
			return err
		}
	}
	var errorCount, warningCount int
	for _, finding := range r.Findings {
		if _, err := fmt.Fprintf(w, "%s %s %s: %s\n", finding.Level, finding.Rule, singleLine(finding.Tool), finding.Message); err != nil {
			return err
		}
		if finding.Level == lint.LevelError {
			errorCount++
		} else {
			warningCount++
		}
	}
	_, err := fmt.Fprintf(w, "%d errors, %d warnings\n", errorCount, warningCount)
	return err
}

func textFailure(w io.Writer, f *Failure) error {
	var err error
	write := func(format string, args ...any) {
		if err == nil {
			_, err = fmt.Fprintf(w, format, args...)
		}
	}
	if f.Step != "" {
		write("handshake failed at %s: %s\n", f.Step, f.Reason)
	} else {
		write("handshake failed: %s\n", f.Reason)
	}
	if len(f.SkippedStdout) > 0 {
		write("non-JSON stdout lines (%d):\n", len(f.SkippedStdout))
		for _, line := range f.SkippedStdout {
			write("  %s\n", line)
		}
	}
	if len(f.Stderr) > 0 {
		write("last %d stderr lines:\n", len(f.Stderr))
		for _, line := range f.Stderr {
			write("  %s\n", line)
		}
	}
	return err
}

type jsonServer struct {
	Name            string `json:"name"`
	Version         string `json:"version"`
	ProtocolVersion string `json:"protocolVersion"`
}

type jsonFailure struct {
	Step          string   `json:"step"`
	Reason        string   `json:"reason"`
	SkippedStdout []string `json:"skippedStdout"`
	Stderr        []string `json:"stderr"`
}

type jsonFinding struct {
	Level   string `json:"level"`
	Rule    string `json:"rule"`
	Tool    string `json:"tool"`
	Message string `json:"message"`
}

type jsonReport struct {
	OK       bool          `json:"ok"`
	Server   *jsonServer   `json:"server"`
	Tools    []string      `json:"tools"`
	Findings []jsonFinding `json:"findings"`
	Failure  *jsonFailure  `json:"failure"`
}

// JSON writes the machine-readable report, indented by two spaces. ok is true
// exactly when ExitCode is ExitOK. server is null for an offline lint. Lists are always arrays, never null.
func JSON(w io.Writer, r Result) error {
	out := jsonReport{
		OK:       ExitCode(r) == ExitOK,
		Tools:    append([]string{}, r.Tools...),
		Findings: make([]jsonFinding, len(r.Findings)),
	}
	if !r.Offline {
		server := jsonServer(r.Server)
		out.Server = &server
	}
	for i, finding := range r.Findings {
		out.Findings[i] = jsonFinding(finding)
	}
	if r.Failure != nil {
		out.Failure = &jsonFailure{
			Step:          r.Failure.Step,
			Reason:        r.Failure.Reason,
			SkippedStdout: append([]string{}, r.Failure.SkippedStdout...),
			Stderr:        append([]string{}, r.Failure.Stderr...),
		}
	}
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	return encoder.Encode(out)
}

// singleLine quotes a server-supplied name only when it holds characters
// that would break the one-finding-per-line output format.
func singleLine(name string) string {
	for _, r := range name {
		if !unicode.IsPrint(r) {
			return strconv.Quote(name)
		}
	}
	return name
}
