// Command mcpcheck checks MCP servers over stdio and lints their tool schemas.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/mohidhameed/mcpcheck/internal/client"
	"github.com/mohidhameed/mcpcheck/internal/jsonrpc"
	"github.com/mohidhameed/mcpcheck/internal/lint"
	"github.com/mohidhameed/mcpcheck/internal/proc"
	"github.com/mohidhameed/mcpcheck/internal/report"
	"github.com/mohidhameed/mcpcheck/internal/version"
)

const usage = `usage: mcpcheck <command>

commands:
  run [--timeout 10s] [--format text|json] -- <cmd> [args...]
             start a server, run the stdio handshake and lint its tools
             (exit 0 clean, 1 lint errors, 2 server could not be checked)
  lint [--format text|json] <file>
             lint a saved tools/list JSON file without starting a server
             (exit 0 clean, 1 lint errors, 2 file could not be read)
  config [--timeout 10s] [--format text|json] [--only name] <file>
             check every stdio server in an mcpServers file, one after another
             (exit code is the highest code of any server)
  version    print the mcpcheck version
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "version", "--version":
		fmt.Fprintf(stdout, "mcpcheck %s\n", version.Version)
		return 0
	case "run":
		return runServer(args[1:], stdout, stderr)
	case "lint":
		return lintFile(args[1:], stdout, stderr)
	case "config":
		return checkConfig(args[1:], stdout, stderr, startAndCheck)
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return 0
	default:
		fmt.Fprintf(stderr, "mcpcheck: unknown command %q\n\n%s", args[0], usage)
		return 2
	}
}

func runServer(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("mcpcheck run", flag.ContinueOnError)
	fs.SetOutput(stderr)
	timeout := fs.Duration("timeout", 10*time.Second, "time allowed for each handshake step")
	format := fs.String("format", "text", "report format: text or json")
	if err := fs.Parse(args); err != nil {
		return report.ExitUnable
	}
	if *format != "text" && *format != "json" {
		fmt.Fprintf(stderr, "mcpcheck run: --format must be text or json, got %q\n", *format)
		return report.ExitUnable
	}
	command := fs.Args()
	if len(command) == 0 {
		fmt.Fprintln(stderr, "mcpcheck run: missing server command; usage: mcpcheck run [--timeout 10s] [--format text|json] -- <cmd> [args...]")
		return report.ExitUnable
	}
	if *timeout <= 0 {
		fmt.Fprintln(stderr, "mcpcheck run: --timeout must be positive")
		return report.ExitUnable
	}

	ctx := context.Background()
	server, err := proc.Start(ctx, command[0], command[1:]...)
	if err != nil {
		fmt.Fprintf(stderr, "mcpcheck run: %v\n", err)
		return report.ExitUnable
	}
	defer server.Close()

	conn := jsonrpc.NewConn(server.Stdout, server.Stdin)
	result := checkResult(ctx, conn, *timeout, func() []string {
		server.Close()
		return server.StderrTail()
	})
	if *format == "json" {
		// A consumer of JSON reads one stream, so failures go to stdout too.
		if err := report.JSON(stdout, result); err != nil {
			fmt.Fprintf(stderr, "mcpcheck run: writing report: %v\n", err)
			return report.ExitUnable
		}
		return report.ExitCode(result)
	}
	return emitText(stdout, stderr, result)
}

func lintFile(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("mcpcheck lint", flag.ContinueOnError)
	fs.SetOutput(stderr)
	format := fs.String("format", "text", "report format: text or json")
	if err := fs.Parse(args); err != nil {
		return report.ExitUnable
	}
	if *format != "text" && *format != "json" {
		fmt.Fprintf(stderr, "mcpcheck lint: --format must be text or json, got %q\n", *format)
		return report.ExitUnable
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "mcpcheck lint: expected exactly one file; usage: mcpcheck lint [--format text|json] <file>")
		return report.ExitUnable
	}

	file, err := os.Open(fs.Arg(0))
	if err != nil {
		fmt.Fprintf(stderr, "mcpcheck lint: %v\n", err)
		return report.ExitUnable
	}
	defer file.Close()
	tools, err := lint.LoadTools(file)
	if err != nil {
		fmt.Fprintf(stderr, "mcpcheck lint: %s: %v\n", fs.Arg(0), err)
		return report.ExitUnable
	}

	names := make([]string, len(tools))
	for i, tool := range tools {
		names[i] = tool.Name
	}
	result := report.Result{Offline: true, Tools: names, Findings: lint.Check(tools)}
	if *format == "json" {
		err = report.JSON(stdout, result)
	} else {
		err = report.Text(stdout, result)
	}
	if err != nil {
		fmt.Fprintf(stderr, "mcpcheck lint: writing report: %v\n", err)
		return report.ExitUnable
	}
	return report.ExitCode(result)
}

// Check runs the handshake over conn, lints the listed tools and prints the
// text report. stderrTail is called only when the handshake fails; it should
// stop the server so the returned lines are complete.
func Check(ctx context.Context, conn *jsonrpc.Conn, timeout time.Duration, stdout, stderr io.Writer, stderrTail func() []string) int {
	return emitText(stdout, stderr, checkResult(ctx, conn, timeout, stderrTail))
}

func checkResult(ctx context.Context, conn *jsonrpc.Conn, timeout time.Duration, stderrTail func() []string) report.Result {
	session, err := client.Run(ctx, conn, timeout)
	if err != nil {
		return report.Result{Failure: failureOf(err, conn.Skipped(), stderrTail())}
	}

	tools := make([]lint.Tool, len(session.Tools))
	names := make([]string, len(session.Tools))
	for i, tool := range session.Tools {
		tools[i] = lint.Tool(tool)
		names[i] = tool.Name
	}
	return report.Result{
		Server: report.Server{
			Name:            session.ServerName,
			Version:         session.ServerVersion,
			ProtocolVersion: session.ProtocolVersion,
		},
		Tools:    names,
		Findings: append(session.Findings, lint.Check(tools)...),
	}
}

// emitText prints the result and returns its exit code. If the report cannot be
// written, the exit code is ExitUnable so a truncated report is never read as a
// clean run.
func emitText(stdout, stderr io.Writer, result report.Result) int {
	w := stdout
	if result.Failure != nil {
		w = stderr
	}
	if err := report.Text(w, result); err != nil {
		fmt.Fprintf(stderr, "mcpcheck run: writing report: %v\n", err)
		return report.ExitUnable
	}
	return report.ExitCode(result)
}

func failureOf(err error, skippedStdout, stderrTail []string) *report.Failure {
	failure := &report.Failure{Reason: err.Error(), SkippedStdout: skippedStdout, Stderr: stderrTail}
	var stepErr *client.StepError
	if errors.As(err, &stepErr) {
		failure.Step = stepErr.Step
		failure.Reason = stepErr.Err.Error()
	}
	return failure
}
