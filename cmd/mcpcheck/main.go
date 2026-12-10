// Command mcpcheck checks MCP servers over stdio and lints their tool schemas.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"time"
	"unicode"

	"github.com/mohidhameed/mcpcheck/internal/client"
	"github.com/mohidhameed/mcpcheck/internal/jsonrpc"
	"github.com/mohidhameed/mcpcheck/internal/lint"
	"github.com/mohidhameed/mcpcheck/internal/proc"
	"github.com/mohidhameed/mcpcheck/internal/version"
)

const usage = `usage: mcpcheck <command>

commands:
  run [--timeout 10s] -- <cmd> [args...]
             start a server, run the stdio handshake and lint its tools
             (exit 0 clean, 1 lint errors, 2 server could not be checked)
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
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return 0
	default:
		fmt.Fprintf(stderr, "mcpcheck: unknown command %q\n\n%s", args[0], usage)
		return 2
	}
}

// Exit codes: 0 no lint errors, 1 lint errors found, 2 the server could not be
// checked.
const (
	exitOK     = 0
	exitErrors = 1
	exitUnable = 2
)

func runServer(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("mcpcheck run", flag.ContinueOnError)
	fs.SetOutput(stderr)
	timeout := fs.Duration("timeout", 10*time.Second, "time allowed for each handshake step")
	if err := fs.Parse(args); err != nil {
		return exitUnable
	}
	command := fs.Args()
	if len(command) == 0 {
		fmt.Fprintln(stderr, "mcpcheck run: missing server command; usage: mcpcheck run [--timeout 10s] -- <cmd> [args...]")
		return exitUnable
	}
	if *timeout <= 0 {
		fmt.Fprintln(stderr, "mcpcheck run: --timeout must be positive")
		return exitUnable
	}

	ctx := context.Background()
	server, err := proc.Start(ctx, command[0], command[1:]...)
	if err != nil {
		fmt.Fprintf(stderr, "mcpcheck run: %v\n", err)
		return exitUnable
	}
	defer server.Close()

	conn := jsonrpc.NewConn(server.Stdout, server.Stdin)
	return Check(ctx, conn, *timeout, stdout, stderr, func() []string {
		server.Close()
		return server.StderrTail()
	})
}

// Check runs the handshake over conn, lints the listed tools and prints the
// report. stderrTail is called only when the handshake fails; it should stop
// the server so the returned lines are complete.
func Check(ctx context.Context, conn *jsonrpc.Conn, timeout time.Duration, stdout, stderr io.Writer, stderrTail func() []string) int {
	session, err := client.Run(ctx, conn, timeout)
	if err != nil {
		reportFailure(stderr, err, conn.Skipped(), stderrTail())
		return exitUnable
	}

	fmt.Fprintf(stdout, "server: %s %s (protocol %s)\n", session.ServerName, session.ServerVersion, session.ProtocolVersion)
	fmt.Fprintf(stdout, "handshake ok: %d tools\n", len(session.Tools))
	tools := make([]lint.Tool, len(session.Tools))
	for i, tool := range session.Tools {
		fmt.Fprintf(stdout, "  - %s\n", singleLine(tool.Name))
		tools[i] = lint.Tool(tool)
	}

	var errorCount, warningCount int
	for _, finding := range lint.Check(tools) {
		fmt.Fprintf(stdout, "%s %s %s: %s\n", finding.Level, finding.Rule, singleLine(finding.Tool), finding.Message)
		if finding.Level == lint.LevelError {
			errorCount++
		} else {
			warningCount++
		}
	}
	fmt.Fprintf(stdout, "%d errors, %d warnings\n", errorCount, warningCount)
	if errorCount > 0 {
		return exitErrors
	}
	return exitOK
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

func reportFailure(w io.Writer, err error, skippedStdout, stderrTail []string) {
	var stepErr *client.StepError
	if errors.As(err, &stepErr) {
		fmt.Fprintf(w, "handshake failed at %s: %v\n", stepErr.Step, stepErr.Err)
	} else {
		fmt.Fprintf(w, "handshake failed: %v\n", err)
	}
	if len(skippedStdout) > 0 {
		fmt.Fprintf(w, "non-JSON stdout lines (%d):\n", len(skippedStdout))
		for _, line := range skippedStdout {
			fmt.Fprintf(w, "  %s\n", line)
		}
	}
	if len(stderrTail) == 0 {
		return
	}
	fmt.Fprintf(w, "last %d stderr lines:\n", len(stderrTail))
	for _, line := range stderrTail {
		fmt.Fprintf(w, "  %s\n", line)
	}
}
