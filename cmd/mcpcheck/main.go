// Command mcpcheck checks MCP servers over stdio and lints their tool schemas.
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/mohidhameed/mcpcheck/internal/version"
)

const usage = `usage: mcpcheck <command>

commands:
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
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return 0
	default:
		fmt.Fprintf(stderr, "mcpcheck: unknown command %q\n\n%s", args[0], usage)
		return 2
	}
}
