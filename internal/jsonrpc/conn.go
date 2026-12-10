// Package jsonrpc implements newline-delimited JSON-RPC 2.0 framing over an
// io.Reader and io.Writer, as used by the MCP stdio transport.
package jsonrpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
)

// ErrClosed is returned when the peer's output ends before a response arrives.
var ErrClosed = errors.New("jsonrpc: connection closed")

// maxRecordedLine caps how much of each skipped line is kept, so a server that
// dumps large non-JSON output cannot grow the record without bound. It is
// 80 characters (the longest excerpt reports show) at up to 4 bytes each, so
// multi-byte text still yields a full excerpt.
const maxRecordedLine = 80 * 4

// RPCError is the error object of a JSON-RPC error response.
type RPCError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *RPCError) Error() string {
	return fmt.Sprintf("json-rpc error %d: %s", e.Code, e.Message)
}

type message struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *RPCError       `json:"error,omitempty"`
}

type response struct {
	result json.RawMessage
	err    error
}

// Conn sends requests and notifications and matches responses by id. A
// background goroutine reads the incoming stream until it ends.
type Conn struct {
	w   io.Writer
	wmu sync.Mutex

	mu      sync.Mutex
	nextID  int64
	pending map[int64]chan response
	skipped []string
	unknown []string
	readErr error

	done chan struct{}
}

// NewConn starts reading r immediately.
func NewConn(r io.Reader, w io.Writer) *Conn {
	c := &Conn{
		w:       w,
		pending: make(map[int64]chan response),
		done:    make(chan struct{}),
	}
	go c.readLoop(r)
	return c
}

// Call sends a request and waits for the response with the same id. It returns
// the raw result, an *RPCError if the peer answered with an error, ctx.Err() if
// ctx ends first, or an error wrapping ErrClosed if the stream ends first.
func (c *Conn) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	replies := make(chan response, 1)

	c.mu.Lock()
	c.nextID++
	id := c.nextID
	c.pending[id] = replies
	c.mu.Unlock()
	defer c.forget(id)

	frame := struct {
		JSONRPC string `json:"jsonrpc"`
		ID      int64  `json:"id"`
		Method  string `json:"method"`
		Params  any    `json:"params,omitempty"`
	}{"2.0", id, method, params}
	if err := c.write(frame); err != nil {
		return nil, err
	}

	select {
	case reply := <-replies:
		return reply.result, reply.err
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.done:
		// The reader delivers a reply before closing done, so one may be waiting.
		select {
		case reply := <-replies:
			return reply.result, reply.err
		default:
			return nil, c.closedError()
		}
	}
}

// Notify sends a notification, which has no id and expects no response.
func (c *Conn) Notify(method string, params any) error {
	return c.write(struct {
		JSONRPC string `json:"jsonrpc"`
		Method  string `json:"method"`
		Params  any    `json:"params,omitempty"`
	}{"2.0", method, params})
}

// Skipped returns the non-JSON lines read so far, truncated to a fixed length.
func (c *Conn) Skipped() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.skipped...)
}

// UnknownIDs returns the ids of responses that did not match any request sent
// on this connection. A null id, used by servers to answer unparseable input,
// is not counted.
func (c *Conn) UnknownIDs() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.unknown...)
}

func (c *Conn) write(frame any) error {
	line, err := json.Marshal(frame)
	if err != nil {
		return fmt.Errorf("jsonrpc: encode message: %w", err)
	}
	line = append(line, '\n')
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if _, err := c.w.Write(line); err != nil {
		return fmt.Errorf("jsonrpc: write: %w", err)
	}
	return nil
}

func (c *Conn) forget(id int64) {
	c.mu.Lock()
	delete(c.pending, id)
	c.mu.Unlock()
}

func (c *Conn) closedError() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.readErr != nil {
		return fmt.Errorf("%w: %v", ErrClosed, c.readErr)
	}
	return ErrClosed
}

func (c *Conn) readLoop(r io.Reader) {
	defer close(c.done)
	// bufio.Reader rather than Scanner: tools/list replies can exceed Scanner's
	// token limit.
	br := bufio.NewReader(r)
	for {
		line, err := br.ReadBytes('\n')
		if line = bytes.TrimSpace(line); len(line) > 0 {
			c.dispatch(line)
		}
		if err != nil {
			if err != io.EOF {
				c.mu.Lock()
				c.readErr = err
				c.mu.Unlock()
			}
			return
		}
	}
}

func (c *Conn) dispatch(line []byte) {
	var msg message
	if err := json.Unmarshal(line, &msg); err != nil {
		c.recordSkipped(line)
		return
	}
	// Requests and notifications from the server carry a method; the checker
	// does not serve any, so only responses are matched.
	if msg.Method != "" || len(msg.ID) == 0 {
		return
	}
	if string(msg.ID) == "null" {
		return
	}
	var id int64
	if err := json.Unmarshal(msg.ID, &id); err != nil {
		c.recordUnknownID(msg.ID)
		return
	}

	c.mu.Lock()
	replies, ok := c.pending[id]
	sent := id >= 1 && id <= c.nextID
	c.mu.Unlock()
	if !sent {
		c.recordUnknownID(msg.ID)
		return
	}
	// A reply to a request that already finished is a duplicate, not a
	// mismatch: its id was sent.
	if !ok {
		return
	}
	if msg.Error != nil {
		replies <- response{err: msg.Error}
		return
	}
	replies <- response{result: msg.Result}
}

func (c *Conn) recordUnknownID(raw json.RawMessage) {
	c.mu.Lock()
	c.unknown = append(c.unknown, string(raw))
	c.mu.Unlock()
}

func (c *Conn) recordSkipped(line []byte) {
	if len(line) > maxRecordedLine {
		line = line[:maxRecordedLine]
	}
	c.mu.Lock()
	c.skipped = append(c.skipped, string(line))
	c.mu.Unlock()
}
