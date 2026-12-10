package proc

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

// TestMain lets the test binary act as a child process: with HELPER_MODE set
// it runs the named behavior instead of the tests.
func TestMain(m *testing.M) {
	switch os.Getenv("HELPER_MODE") {
	case "echo":
		scanner := bufio.NewScanner(os.Stdin)
		for scanner.Scan() {
			fmt.Println("got " + scanner.Text())
		}
		os.Exit(0)
	case "noisy":
		for i := 1; i <= 30; i++ {
			fmt.Fprintf(os.Stderr, "line %d\n", i)
		}
		fmt.Fprint(os.Stderr, "no newline")
		os.Exit(3)
	case "sleep":
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func helper(t *testing.T, mode string) {
	t.Helper()
	t.Setenv("HELPER_MODE", mode)
}

func TestStartConnectsStdinAndStdout(t *testing.T) {
	helper(t, "echo")
	p, err := Start(context.Background(), os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	if _, err := fmt.Fprintln(p.Stdin, "hello"); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(p.Stdout).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	if line != "got hello\n" {
		t.Errorf("line = %q", line)
	}
}

func TestStderrTailKeepsLastLines(t *testing.T) {
	helper(t, "noisy")
	p, err := Start(context.Background(), os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	// Close kills the child, so wait for it to finish writing first; stdout
	// reaches EOF only once the child has exited.
	if _, err := io.Copy(io.Discard, p.Stdout); err != nil {
		t.Fatal(err)
	}
	p.Close()

	got := p.StderrTail()
	if len(got) != StderrLines {
		t.Fatalf("got %d lines, want %d: %q", len(got), StderrLines, got)
	}
	if got[0] != "line 12" || got[len(got)-2] != "line 30" || got[len(got)-1] != "no newline" {
		t.Errorf("unexpected tail: %q", got)
	}
}

func TestContextCancelKillsChild(t *testing.T) {
	helper(t, "sleep")
	ctx, cancel := context.WithCancel(context.Background())
	p, err := Start(ctx, os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	cancel()

	exited := make(chan struct{})
	go func() {
		p.Close()
		close(exited)
	}()
	select {
	case <-exited:
	case <-time.After(5 * time.Second):
		t.Fatal("child still running after context cancel")
	}
}

func TestStartMissingCommand(t *testing.T) {
	_, err := Start(context.Background(), "mcpcheck-no-such-command")
	if err == nil || !strings.Contains(err.Error(), "mcpcheck-no-such-command") {
		t.Errorf("err = %v, want it to name the command", err)
	}
}

func TestCloseTwiceIsSafe(t *testing.T) {
	helper(t, "echo")
	p, err := Start(context.Background(), os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	p.Close()
	p.Close()
}

func TestRunsFakemcpWithGoRun(t *testing.T) {
	if testing.Short() {
		t.Skip("go run is slow")
	}
	helper(t, "")
	p, err := Start(context.Background(), "go", "run", "../../cmd/fakemcp", "-mode", "good")
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	req := `{"jsonrpc":"2.0","id":1,"method":"initialize"}` + "\n"
	if _, err := p.Stdin.Write([]byte(req)); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(p.Stdout).ReadString('\n')
	if err != nil {
		t.Fatalf("reading reply: %v (stderr %q)", err, p.StderrTail())
	}
	if !strings.Contains(line, `"serverInfo"`) {
		t.Errorf("reply = %q", line)
	}
}
