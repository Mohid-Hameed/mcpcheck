// Command fakemcp runs the fake MCP server from internal/fakemcp over stdio.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/mohidhameed/mcpcheck/internal/fakemcp"
)

func main() {
	mode := flag.String("mode", fakemcp.ModeGood, "server behavior: good, warn, bad, hang, crash, paged or noisy")
	flag.Parse()

	if err := fakemcp.Serve(*mode, os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
