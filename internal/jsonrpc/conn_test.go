package jsonrpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

// peer is the far end of a Conn: it reads what the Conn writes and writes what
// the Conn reads.
type peer struct {
	in  *bufio.Reader
	out io.WriteCloser
}

func newPipedConn(t *testing.T) (*Conn, *peer) {
	t.Helper()
	connR, peerW := io.Pipe()
	peerR, connW := io.Pipe()
	t.Cleanup(func() { peerW.Close(); connW.Close() })
	return NewConn(connR, connW), &peer{in: bufio.NewReader(peerR), out: peerW}
}

func (p *peer) readFrame(t *testing.T) map[string]any {
	t.Helper()
	line, err := p.in.ReadBytes('\n')
	if err != nil {
		t.Errorf("read frame: %v", err)
		return nil
	}
	var frame map[string]any
	if err := json.Unmarshal(line, &frame); err != nil {
		t.Errorf("frame %q is not JSON: %v", line, err)
	}
	return frame
}

func (p *peer) writeLine(t *testing.T, line string) {
	t.Helper()
	if _, err := io.WriteString(p.out, line+"\n"); err != nil {
		t.Errorf("write line: %v", err)
	}
}

func TestNotifyWritesOneLineWithoutID(t *testing.T) {
	var out bytes.Buffer
	c := NewConn(strings.NewReader(""), &out)

	if err := c.Notify("notifications/initialized", nil); err != nil {
		t.Fatal(err)
	}

	want := `{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n"
	if out.String() != want {
		t.Errorf("got %q, want %q", out.String(), want)
	}
}

func TestCallWritesRequestAndReturnsResult(t *testing.T) {
	c, p := newPipedConn(t)
	go func() {
		frame := p.readFrame(t)
		if frame["method"] != "tools/list" || frame["jsonrpc"] != "2.0" {
			t.Errorf("unexpected request: %v", frame)
		}
		params, _ := frame["params"].(map[string]any)
		if params["cursor"] != "abc" {
			t.Errorf("params not forwarded: %v", frame["params"])
		}
		p.writeLine(t, `{"jsonrpc":"2.0","id":1,"result":{"tools":[]}}`)
	}()

	got, err := c.Call(context.Background(), "tools/list", map[string]string{"cursor": "abc"})
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `{"tools":[]}` {
		t.Errorf("result = %s", got)
	}
}

func TestCallMatchesResponsesByID(t *testing.T) {
	c, p := newPipedConn(t)
	go func() {
		p.readFrame(t)
		// A response for an id nobody asked about must not satisfy the call.
		p.writeLine(t, `{"jsonrpc":"2.0","id":99,"result":"stray"}`)
		p.writeLine(t, `{"jsonrpc":"2.0","id":1,"result":"mine"}`)
	}()

	got, err := c.Call(context.Background(), "ping", nil)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `"mine"` {
		t.Errorf("result = %s", got)
	}
}

func TestCallIgnoresServerNotifications(t *testing.T) {
	c, p := newPipedConn(t)
	go func() {
		p.readFrame(t)
		p.writeLine(t, `{"jsonrpc":"2.0","method":"notifications/message","params":{"level":"info"}}`)
		p.writeLine(t, `{"jsonrpc":"2.0","id":1,"result":true}`)
	}()

	got, err := c.Call(context.Background(), "ping", nil)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "true" {
		t.Errorf("result = %s", got)
	}
}

func TestCallReturnsRPCError(t *testing.T) {
	c, p := newPipedConn(t)
	go func() {
		p.readFrame(t)
		p.writeLine(t, `{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"Method not found"}}`)
	}()

	_, err := c.Call(context.Background(), "nope", nil)

	var rpcErr *RPCError
	if !errors.As(err, &rpcErr) {
		t.Fatalf("err = %v, want *RPCError", err)
	}
	if rpcErr.Code != -32601 || rpcErr.Message != "Method not found" {
		t.Errorf("rpcErr = %+v", rpcErr)
	}
}

func TestNonJSONLinesAreSkippedAndRecorded(t *testing.T) {
	c, p := newPipedConn(t)
	go func() {
		p.readFrame(t)
		p.writeLine(t, "server starting on stdio...")
		p.writeLine(t, "")
		p.writeLine(t, `{"truncated":`)
		p.writeLine(t, "42")
		p.writeLine(t, `{"jsonrpc":"2.0","id":1,"result":"ok"}`)
	}()

	got, err := c.Call(context.Background(), "ping", nil)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `"ok"` {
		t.Errorf("result = %s", got)
	}
	want := []string{"server starting on stdio...", `{"truncated":`, "42"}
	gotSkipped := c.Skipped()
	if strings.Join(gotSkipped, "|") != strings.Join(want, "|") {
		t.Errorf("Skipped() = %q, want %q", gotSkipped, want)
	}
}

func TestResponsesWithUnsentIDsAreRecorded(t *testing.T) {
	c, p := newPipedConn(t)
	go func() {
		p.readFrame(t)
		p.writeLine(t, `{"jsonrpc":"2.0","id":7,"result":1}`)
		p.writeLine(t, `{"jsonrpc":"2.0","id":"x","result":1}`)
		p.writeLine(t, `{"jsonrpc":"2.0","id":0,"result":1}`)
		p.writeLine(t, `{"jsonrpc":"2.0","id":null,"error":{"code":-32700,"message":"parse error"}}`)
		p.writeLine(t, `{"jsonrpc":"2.0","id":1,"result":"ok"}`)
	}()

	if _, err := c.Call(context.Background(), "ping", nil); err != nil {
		t.Fatal(err)
	}
	want := `7|"x"|0`
	if got := strings.Join(c.UnknownIDs(), "|"); got != want {
		t.Errorf("UnknownIDs() = %q, want %q", got, want)
	}
}

func TestDuplicateReplyToFinishedRequestIsNotUnknown(t *testing.T) {
	c, p := newPipedConn(t)
	go func() {
		p.readFrame(t)
		p.writeLine(t, `{"jsonrpc":"2.0","id":1,"result":"ok"}`)
		p.writeLine(t, `{"jsonrpc":"2.0","id":1,"result":"again"}`)
		p.readFrame(t)
		p.writeLine(t, `{"jsonrpc":"2.0","id":2,"result":"second"}`)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := c.Call(ctx, "ping", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Call(ctx, "ping", nil); err != nil {
		t.Fatal(err)
	}
	if got := c.UnknownIDs(); len(got) != 0 {
		t.Errorf("UnknownIDs() = %q, want none", got)
	}
}

func TestSkippedLinesAreTruncated(t *testing.T) {
	long := strings.Repeat("x", maxRecordedLine*3)
	c := NewConn(strings.NewReader(long+"\n"), io.Discard)

	_, err := c.Call(context.Background(), "ping", nil)
	if !errors.Is(err, ErrClosed) {
		t.Fatalf("err = %v, want ErrClosed", err)
	}

	skipped := c.Skipped()
	if len(skipped) != 1 || len(skipped[0]) != maxRecordedLine {
		t.Errorf("recorded = %d lines, first length %d", len(skipped), len(skipped[0]))
	}
}

func TestLargeResponseLine(t *testing.T) {
	c, p := newPipedConn(t)
	big := strings.Repeat("a", 1<<20)
	go func() {
		p.readFrame(t)
		p.writeLine(t, `{"jsonrpc":"2.0","id":1,"result":"`+big+`"}`)
	}()

	got, err := c.Call(context.Background(), "ping", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(big)+2 {
		t.Errorf("result length = %d", len(got))
	}
}

func TestCallReturnsErrClosedWhenStreamEnds(t *testing.T) {
	c, p := newPipedConn(t)
	go func() {
		p.readFrame(t)
		p.out.Close()
	}()

	_, err := c.Call(context.Background(), "ping", nil)
	if !errors.Is(err, ErrClosed) {
		t.Errorf("err = %v, want ErrClosed", err)
	}
}

func TestCallHonorsContext(t *testing.T) {
	c, p := newPipedConn(t)
	go p.readFrame(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()

	_, err := c.Call(ctx, "ping", nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want DeadlineExceeded", err)
	}
}

func TestCallIDsIncrease(t *testing.T) {
	c, p := newPipedConn(t)
	go func() {
		for _, id := range []string{"1", "2"} {
			frame := p.readFrame(t)
			if got, _ := json.Marshal(frame["id"]); string(got) != id {
				t.Errorf("id = %s, want %s", got, id)
			}
			p.writeLine(t, `{"jsonrpc":"2.0","id":`+id+`,"result":null}`)
		}
	}()

	for range 2 {
		if _, err := c.Call(context.Background(), "ping", nil); err != nil {
			t.Fatal(err)
		}
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestWriteErrorIsReturned(t *testing.T) {
	c := NewConn(strings.NewReader(""), failingWriter{})

	if err := c.Notify("x", nil); !errors.Is(err, io.ErrClosedPipe) {
		t.Errorf("Notify err = %v", err)
	}
	if _, err := c.Call(context.Background(), "x", nil); !errors.Is(err, io.ErrClosedPipe) {
		t.Errorf("Call err = %v", err)
	}
}
