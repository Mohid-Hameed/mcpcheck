package fakemcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/mohidhameed/mcpcheck/internal/jsonrpc"
)

// start runs Serve against a Conn over io.Pipe. The returned channel yields
// Serve's error once it returns.
func start(t *testing.T, mode string) (*jsonrpc.Conn, <-chan error) {
	t.Helper()
	serverIn, clientOut := io.Pipe()
	clientIn, serverOut := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := Serve(mode, serverIn, serverOut)
		// Like a dead process: its stdin stops accepting writes, its stdout ends.
		serverIn.Close()
		serverOut.Close()
		done <- err
	}()
	t.Cleanup(func() {
		clientOut.Close()
		clientIn.Close()
	})
	return jsonrpc.NewConn(clientIn, clientOut), done
}

func callWithTimeout(t *testing.T, conn *jsonrpc.Conn, method string) (json.RawMessage, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return conn.Call(ctx, method, nil)
}

func TestNoisyModePrintsBannerThenCompletesHandshake(t *testing.T) {
	conn, _ := start(t, ModeNoisy)

	if _, err := callWithTimeout(t, conn, "initialize"); err != nil {
		t.Fatal(err)
	}
	if got := conn.Skipped(); len(got) != 1 || got[0] != "starting fakemcp..." {
		t.Errorf("Skipped() = %q, want the banner once", got)
	}
	raw, err := callWithTimeout(t, conn, "tools/list")
	if err != nil {
		t.Fatal(err)
	}
	var list struct{ Tools []struct{ Name string } }
	if err := json.Unmarshal(raw, &list); err != nil || len(list.Tools) != 3 {
		t.Errorf("tools = %s, err %v", raw, err)
	}
}

func TestGoodModeHandshakeAndTools(t *testing.T) {
	conn, _ := start(t, ModeGood)

	raw, err := callWithTimeout(t, conn, "initialize")
	if err != nil {
		t.Fatalf("initialize: %v", err)
	}
	var init struct {
		ProtocolVersion string `json:"protocolVersion"`
		ServerInfo      struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"serverInfo"`
	}
	if err := json.Unmarshal(raw, &init); err != nil {
		t.Fatal(err)
	}
	if init.ProtocolVersion != "2025-06-18" || init.ServerInfo.Name != "fakemcp" || init.ServerInfo.Version != "0.1.0" {
		t.Errorf("unexpected initialize result: %s", raw)
	}

	if err := conn.Notify("notifications/initialized", nil); err != nil {
		t.Fatalf("notify: %v", err)
	}

	raw, err = callWithTimeout(t, conn, "tools/list")
	if err != nil {
		t.Fatalf("tools/list: %v", err)
	}
	var list struct {
		Tools []struct {
			Name        string         `json:"name"`
			InputSchema map[string]any `json:"inputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range list.Tools {
		names = append(names, tool.Name)
		if tool.InputSchema["type"] != "object" {
			t.Errorf("tool %s: inputSchema type = %v, want object", tool.Name, tool.InputSchema["type"])
		}
	}
	want := []string{"echo", "add", "search"}
	if len(names) != len(want) {
		t.Fatalf("tools = %v, want %v", names, want)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("tools = %v, want %v", names, want)
		}
	}
}

func TestUnknownMethodReturnsRPCError(t *testing.T) {
	conn, _ := start(t, ModeGood)

	_, err := callWithTimeout(t, conn, "resources/list")
	var rpcErr *jsonrpc.RPCError
	if !errors.As(err, &rpcErr) || rpcErr.Code != -32601 {
		t.Fatalf("err = %v, want RPC error -32601", err)
	}
}

func TestHangModeNeverAnswersToolsList(t *testing.T) {
	conn, _ := start(t, ModeHang)

	if _, err := callWithTimeout(t, conn, "initialize"); err != nil {
		t.Fatalf("initialize: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	_, err := conn.Call(ctx, "tools/list", nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want deadline exceeded", err)
	}
}

func TestCrashModeStopsAfterInitialize(t *testing.T) {
	conn, done := start(t, ModeCrash)

	if _, err := callWithTimeout(t, conn, "initialize"); err != nil {
		t.Fatalf("initialize: %v", err)
	}
	if err := <-done; !errors.Is(err, ErrCrashed) {
		t.Fatalf("Serve error = %v, want ErrCrashed", err)
	}
	if _, err := callWithTimeout(t, conn, "tools/list"); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("err = %v, want closed pipe", err)
	}
}

func TestServeReturnsNilWhenInputEnds(t *testing.T) {
	serverIn, clientOut := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- Serve(ModeGood, serverIn, io.Discard) }()
	clientOut.Close()
	if err := <-done; err != nil {
		t.Fatalf("Serve = %v, want nil", err)
	}
}

func TestServeRejectsUnknownMode(t *testing.T) {
	if err := Serve("bogus", io.LimitReader(nil, 0), io.Discard); err == nil {
		t.Fatal("expected error for unknown mode")
	}
}

func TestPagedModeSplitsFiveToolsOverThreePages(t *testing.T) {
	conn, _ := start(t, ModePaged)
	if _, err := callWithTimeout(t, conn, "initialize"); err != nil {
		t.Fatal(err)
	}

	var counts []int
	var total int
	cursor := ""
	for range 5 {
		var params any
		if cursor != "" {
			params = map[string]string{"cursor": cursor}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		raw, err := conn.Call(ctx, "tools/list", params)
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		var page struct {
			Tools      []json.RawMessage `json:"tools"`
			NextCursor string            `json:"nextCursor"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			t.Fatal(err)
		}
		counts = append(counts, len(page.Tools))
		total += len(page.Tools)
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	if total != 5 || len(counts) != 3 {
		t.Errorf("page sizes = %v, want 3 pages totalling 5 tools", counts)
	}
}

func TestPagedModeRejectsUnknownCursor(t *testing.T) {
	conn, _ := start(t, ModePaged)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err := conn.Call(ctx, "tools/list", map[string]string{"cursor": "bogus"})
	var rpcErr *jsonrpc.RPCError
	if !errors.As(err, &rpcErr) || rpcErr.Code != -32602 {
		t.Fatalf("err = %v, want RPC error -32602", err)
	}
}
