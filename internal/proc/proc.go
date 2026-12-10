// Package proc starts an MCP server as a child process and keeps the tail of
// its stderr for failure reports.
package proc

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// StderrLines is how many trailing stderr lines a Process remembers.
const StderrLines = 20

// maxLineBytes keeps one runaway stderr line from filling memory.
const maxLineBytes = 4096

// killGrace bounds how long Close waits for the child's pipes after the kill.
// Without it, a grandchild that inherited stderr (as `go run` leaves behind)
// would block Wait indefinitely.
const killGrace = 2 * time.Second

// Process is a running child whose stdin and stdout carry the MCP session.
type Process struct {
	Stdin  io.WriteCloser
	Stdout io.Reader

	cmd    *exec.Cmd
	cancel context.CancelFunc
	stderr *tailBuffer
	once   sync.Once
}

// Start launches name with args. The child is killed when ctx is cancelled or
// Close is called.
func Start(ctx context.Context, name string, args ...string) (*Process, error) {
	return StartWithEnv(ctx, nil, name, args...)
}

// StartWithEnv is Start with extra environment variables merged over the
// current environment; an extra entry replaces a variable of the same name.
func StartWithEnv(ctx context.Context, extraEnv map[string]string, name string, args ...string) (*Process, error) {
	ctx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(ctx, name, args...)
	if len(extraEnv) > 0 {
		// exec keeps the last value when a name appears twice.
		cmd.Env = os.Environ()
		for key, value := range extraEnv {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	}
	cmd.WaitDelay = killGrace
	tail := &tailBuffer{max: StderrLines}
	cmd.Stderr = tail

	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("stdout pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, fmt.Errorf("start %s: %w", name, err)
	}
	return &Process{Stdin: stdin, Stdout: stdout, cmd: cmd, cancel: cancel, stderr: tail}, nil
}

// Close closes the child's stdin, kills it and waits for it to exit. Closing
// stdin first lets processes started through a wrapper such as `go run` see
// end of input even though only the wrapper receives the kill. The exit status
// is not reported because a killed child always has a failing one.
func (p *Process) Close() {
	p.once.Do(func() {
		p.Stdin.Close()
		p.cancel()
		p.cmd.Wait()
	})
}

// StderrTail returns the last StderrLines lines the child wrote to stderr. Call
// it after Close to be sure everything written has been collected.
func (p *Process) StderrTail() []string {
	return p.stderr.lines()
}

// tailBuffer is an io.Writer that keeps only the last max complete lines.
type tailBuffer struct {
	max int

	mu      sync.Mutex
	done    []string
	partial string
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.partial += string(p)
	for {
		line, rest, found := strings.Cut(t.partial, "\n")
		if !found {
			break
		}
		t.add(strings.TrimSuffix(line, "\r"))
		t.partial = rest
	}
	t.partial = truncateLine(t.partial)
	return len(p), nil
}

// truncateLine cuts line to maxLineBytes, backing up to a rune boundary so
// the cut never leaves a partial multi-byte character.
func truncateLine(line string) string {
	if len(line) <= maxLineBytes {
		return line
	}
	cut := maxLineBytes
	for cut > 0 && !utf8.RuneStart(line[cut]) {
		cut--
	}
	return line[:cut]
}

func (t *tailBuffer) add(line string) {
	line = truncateLine(line)
	if len(t.done) == t.max {
		copy(t.done, t.done[1:])
		t.done = t.done[:t.max-1]
	}
	t.done = append(t.done, line)
}

// lines returns the kept lines, including an unterminated last line.
func (t *tailBuffer) lines() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := append([]string(nil), t.done...)
	if t.partial != "" {
		if len(out) == t.max {
			out = out[1:]
		}
		out = append(out, t.partial)
	}
	return out
}
