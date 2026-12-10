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
	"github.com/mohidhameed/mcpcheck/internal/proc"
	"github.com/mohidhameed/mcpcheck/internal/version"
)

const usage = `usage: mcpcheck <command>

commands:
  run [--timeout 10s] -- <cmd> [args...]
             start a server and run the stdio handshake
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

// Exit codes: 0 handshake completed, 2 the server could not be checked.
const (
	exitOK     = 0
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
	session, err := client.Run(ctx, conn, *timeout)
	if err != nil {
		server.Close()
		reportFailure(stderr, err, conn.Skipped(), server.StderrTail())
		return exitUnable
	}

	fmt.Fprintf(stdout, "server: %s %s (protocol %s)\n", session.ServerName, session.ServerVersion, session.ProtocolVersion)
	fmt.Fprintf(stdout, "handshake ok: %d tools\n", len(session.Tools))
	for _, tool := range session.Tools {
		fmt.Fprintf(stdout, "  - %s\n", tool.Name)
	}
	return exitOK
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
