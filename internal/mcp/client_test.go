package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"
	"time"
)

// TestRequestOverPipes builds a client over plain pipes (no spawn) and checks
// Request returns raw results, a server error as *RPCError, and a transport
// failure once the server side closes.
func TestRequestOverPipes(t *testing.T) {
	srvIn, cliOut := io.Pipe() // client writes requests here
	cliIn, srvOut := io.Pipe() // server writes responses here
	go func() {
		dec := json.NewDecoder(srvIn)
		enc := json.NewEncoder(srvOut)
		for {
			var req rpcRequest
			if err := dec.Decode(&req); err != nil {
				_ = srvOut.Close()
				return
			}
			switch req.Method {
			case "x/hello":
				_ = enc.Encode(rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: json.RawMessage(`{"protocol":1}`)})
			case "x/close":
				_ = srvOut.Close()
				return
			default:
				_ = enc.Encode(rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32601, Message: "method not found"}})
			}
		}
	}()
	c := NewClient(cliIn, cliOut)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	raw, err := c.Request(ctx, "x/hello", nil)
	if err != nil || string(raw) != `{"protocol":1}` {
		t.Fatalf("hello = %s, %v", raw, err)
	}
	_, err = c.Request(ctx, "x/nope", map[string]any{})
	var rpcErr *RPCError
	if !errors.As(err, &rpcErr) || rpcErr.Code != -32601 || rpcErr.Method != "x/nope" {
		t.Fatalf("want *RPCError -32601, got %v", err)
	}
	if err.Error() != "mcp x/nope: method not found" {
		t.Fatalf("error text changed: %q", err.Error())
	}
	_, err = c.Request(ctx, "x/close", nil)
	if err == nil || errors.As(err, &rpcErr) {
		t.Fatalf("want a transport error after close, got %v", err)
	}
}

// CallToolResult keeps the result's _meta for the host; CallTool drops it.
func TestCallToolResultKeepsMeta(t *testing.T) {
	srvIn, cliOut := io.Pipe()
	cliIn, srvOut := io.Pipe()
	go func() {
		dec := json.NewDecoder(srvIn)
		enc := json.NewEncoder(srvOut)
		for {
			var req rpcRequest
			if err := dec.Decode(&req); err != nil {
				_ = srvOut.Close()
				return
			}
			_ = enc.Encode(rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: json.RawMessage(`{"content":[{"type":"text","text":"a"},{"type":"text","text":"b"}],"isError":true,"_meta":{"x/y":{"n":1}}}`)})
		}
	}()
	c := NewClient(cliIn, cliOut)
	defer func() { _ = cliOut.Close() }()
	res, err := c.CallToolResult(t.Context(), "t", json.RawMessage(`{}`))
	if err != nil || res.Text != "ab" || !res.IsError || string(res.Meta) != `{"x/y":{"n":1}}` {
		t.Fatalf("CallToolResult = %+v, %v", res, err)
	}
	text, isErr, err := c.CallTool(t.Context(), "t", nil)
	if err != nil || text != "ab" || !isErr {
		t.Fatalf("CallTool = %q, %v, %v", text, isErr, err)
	}
}
