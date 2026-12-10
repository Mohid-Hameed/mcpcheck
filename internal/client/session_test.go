package client

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/mohidhameed/mcpcheck/internal/fakemcp"
	"github.com/mohidhameed/mcpcheck/internal/jsonrpc"
)

func connect(t *testing.T, serve func(r io.Reader, w io.Writer)) *jsonrpc.Conn {
	t.Helper()
	serverIn, clientOut := io.Pipe()
	clientIn, serverOut := io.Pipe()
	go func() {
		serve(serverIn, serverOut)
		serverIn.Close()
		serverOut.Close()
	}()
	t.Cleanup(func() {
		clientOut.Close()
		clientIn.Close()
	})
	return jsonrpc.NewConn(clientIn, clientOut)
}

func connectFake(t *testing.T, mode string) *jsonrpc.Conn {
	return connect(t, func(r io.Reader, w io.Writer) { _ = fakemcp.Serve(mode, r, w) })
}

func TestRunGoodServer(t *testing.T) {
	session, err := Run(context.Background(), connectFake(t, fakemcp.ModeGood), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if session.ServerName != "fakemcp" || session.ServerVersion != "0.1.0" || session.ProtocolVersion != "2025-06-18" {
		t.Errorf("session = %+v", session)
	}
	var names []string
	for _, tool := range session.Tools {
		names = append(names, tool.Name)
		if len(tool.InputSchema) == 0 {
			t.Errorf("tool %s has no inputSchema", tool.Name)
		}
	}
	if fmt.Sprint(names) != "[echo add search]" {
		t.Errorf("tools = %v", names)
	}
}

func TestRunHangNamesToolsListStep(t *testing.T) {
	_, err := Run(context.Background(), connectFake(t, fakemcp.ModeHang), 100*time.Millisecond)
	var stepErr *StepError
	if !errors.As(err, &stepErr) || stepErr.Step != StepToolsList {
		t.Fatalf("err = %v, want StepError at tools/list", err)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want deadline exceeded", err)
	}
}

func TestRunCrashFailsAfterInitialize(t *testing.T) {
	_, err := Run(context.Background(), connectFake(t, fakemcp.ModeCrash), 2*time.Second)
	var stepErr *StepError
	if !errors.As(err, &stepErr) {
		t.Fatalf("err = %v, want StepError", err)
	}
	// The server dies after answering initialize, so the failure shows up at
	// the notification write or at tools/list depending on timing.
	if stepErr.Step != StepInitialized && stepErr.Step != StepToolsList {
		t.Errorf("step = %q", stepErr.Step)
	}
}

func TestRunServerExitsBeforeInitialize(t *testing.T) {
	conn := connect(t, func(io.Reader, io.Writer) {})
	_, err := Run(context.Background(), conn, 2*time.Second)
	var stepErr *StepError
	if !errors.As(err, &stepErr) || stepErr.Step != StepInitialize {
		t.Fatalf("err = %v, want StepError at initialize", err)
	}
}

func TestRunRPCErrorOnInitialize(t *testing.T) {
	conn := connect(t, func(r io.Reader, w io.Writer) {
		br := bufio.NewReader(r)
		line, _ := br.ReadBytes('\n')
		var req struct {
			ID json.RawMessage `json:"id"`
		}
		_ = json.Unmarshal(line, &req)
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"error":{"code":-32000,"message":"nope"}}`+"\n", req.ID)
		io.Copy(io.Discard, br)
	})
	_, err := Run(context.Background(), conn, 2*time.Second)
	var stepErr *StepError
	var rpcErr *jsonrpc.RPCError
	if !errors.As(err, &stepErr) || stepErr.Step != StepInitialize || !errors.As(err, &rpcErr) || rpcErr.Code != -32000 {
		t.Fatalf("err = %v, want RPC error at initialize", err)
	}
}

func TestRunFollowsPagination(t *testing.T) {
	cursors := make(chan string, 4)
	conn := connect(t, func(r io.Reader, w io.Writer) {
		br := bufio.NewReader(r)
		for {
			line, err := br.ReadBytes('\n')
			if err != nil {
				return
			}
			var req struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
				Params struct {
					Cursor string `json:"cursor"`
				} `json:"params"`
			}
			_ = json.Unmarshal(line, &req)
			switch {
			case req.Method == "initialize":
				fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":"2025-06-18","serverInfo":{"name":"paged","version":"1"}}}`+"\n", req.ID)
			case req.Method == "tools/list" && req.Params.Cursor == "":
				cursors <- "first"
				fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"tools":[{"name":"one"}],"nextCursor":"p2"}}`+"\n", req.ID)
			case req.Method == "tools/list":
				cursors <- req.Params.Cursor
				fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"tools":[{"name":"two"}]}}`+"\n", req.ID)
			}
		}
	})

	session, err := Run(context.Background(), conn, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if len(session.Tools) != 2 || session.Tools[0].Name != "one" || session.Tools[1].Name != "two" {
		t.Errorf("tools = %+v", session.Tools)
	}
	if first, second := <-cursors, <-cursors; first != "first" || second != "p2" {
		t.Errorf("cursors = %q, %q", first, second)
	}
}
