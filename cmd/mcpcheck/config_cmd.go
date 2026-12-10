package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/mohidhameed/mcpcheck/internal/config"
	"github.com/mohidhameed/mcpcheck/internal/jsonrpc"
	"github.com/mohidhameed/mcpcheck/internal/proc"
	"github.com/mohidhameed/mcpcheck/internal/report"
)

// entryRunner checks one stdio config entry. Tests replace it so no process
// is started.
type entryRunner func(ctx context.Context, entry config.Entry, timeout time.Duration) report.Result

const skipReason = "url servers are not supported, only stdio"

// startAndCheck is the entryRunner used by the real command. A server that
// cannot be started is reported as a failed result so the other entries still run.
func startAndCheck(ctx context.Context, entry config.Entry, timeout time.Duration) report.Result {
	server, err := proc.StartWithEnv(ctx, entry.Env, entry.Command, entry.Args...)
	if err != nil {
		return report.Result{Failure: &report.Failure{Reason: err.Error()}}
	}
	defer server.Close()

	conn := jsonrpc.NewConn(server.Stdout, server.Stdin)
	return checkResult(ctx, conn, timeout, func() []string {
		server.Close()
		return server.StderrTail()
	})
}

// skippedJSON is the value for a url entry in the JSON report.
type skippedJSON struct {
	Skipped bool   `json:"skipped"`
	Reason  string `json:"reason"`
}

// headerName quotes names containing control characters so a newline in a
// server name cannot split the "== name ==" header across lines.
func headerName(name string) string {
	if strings.ContainsFunc(name, unicode.IsControl) {
		return strconv.Quote(name)
	}
	return name
}

func checkConfig(args []string, stdout, stderr io.Writer, runEntry entryRunner) int {
	fs := flag.NewFlagSet("mcpcheck config", flag.ContinueOnError)
	fs.SetOutput(stderr)
	timeout := fs.Duration("timeout", 10*time.Second, "time allowed for each handshake step")
	format := fs.String("format", "text", "report format: text or json")
	only := fs.String("only", "", "check only the server with this name")
	if err := fs.Parse(args); err != nil {
		return report.ExitUnable
	}
	if *format != "text" && *format != "json" {
		fmt.Fprintf(stderr, "mcpcheck config: --format must be text or json, got %q\n", *format)
		return report.ExitUnable
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "mcpcheck config: expected exactly one file; usage: mcpcheck config [--timeout 10s] [--format text|json] [--only name] <file>")
		return report.ExitUnable
	}
	if *timeout <= 0 {
		fmt.Fprintln(stderr, "mcpcheck config: --timeout must be positive")
		return report.ExitUnable
	}

	entries, err := config.Load(fs.Arg(0))
	if err != nil {
		fmt.Fprintf(stderr, "mcpcheck config: %v\n", err)
		return report.ExitUnable
	}
	if *only != "" {
		var selected []config.Entry
		for _, entry := range entries {
			if entry.Name == *only {
				selected = append(selected, entry)
			}
		}
		if len(selected) == 0 {
			fmt.Fprintf(stderr, "mcpcheck config: no server named %q in %s\n", *only, fs.Arg(0))
			return report.ExitUnable
		}
		entries = selected
	}

	ctx := context.Background()
	exit := report.ExitOK
	var checked, ok, skipped int
	jsonReports := make(map[string]any, len(entries))
	var writeErr error
	write := func(format string, args ...any) {
		if writeErr == nil {
			_, writeErr = fmt.Fprintf(stdout, format, args...)
		}
	}

	for _, entry := range entries {
		if !entry.Stdio() {
			skipped++
			jsonReports[entry.Name] = skippedJSON{Skipped: true, Reason: skipReason}
			if *format == "text" {
				write("== %s ==\nskipped: %s\n\n", headerName(entry.Name), skipReason)
			}
			continue
		}

		result := runEntry(ctx, entry, *timeout)
		checked++
		code := report.ExitCode(result)
		if code == report.ExitOK {
			ok++
		}
		exit = max(exit, code)

		var rendered bytes.Buffer
		if *format == "json" {
			err = report.JSON(&rendered, result)
			jsonReports[entry.Name] = json.RawMessage(bytes.TrimSpace(rendered.Bytes()))
		} else {
			err = report.Text(&rendered, result)
			write("== %s ==\n%s\n", headerName(entry.Name), rendered.String())
		}
		if err != nil {
			fmt.Fprintf(stderr, "mcpcheck config: rendering report for %s: %v\n", entry.Name, err)
			return report.ExitUnable
		}
	}

	if *format == "json" {
		encoder := json.NewEncoder(stdout)
		encoder.SetIndent("", "  ")
		writeErr = encoder.Encode(jsonReports)
	} else {
		write("%d/%d servers ok\n", ok, checked)
		if skipped > 0 {
			write("%d skipped\n", skipped)
		}
	}
	if writeErr != nil {
		fmt.Fprintf(stderr, "mcpcheck config: writing report: %v\n", writeErr)
		return report.ExitUnable
	}
	return exit
}
