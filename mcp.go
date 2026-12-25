package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"time"

	"github.com/shaoyanji/fsvm-kernel/fsvm"
)

const (
	defaultProtocol = "2025-03-26"
	maxBody         = 4 << 20
	maxInput        = 1 << 20
)

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// mcpServer holds one kernel session shared by all tool calls.
type mcpServer struct {
	mu sync.Mutex
	st fsvm.State
}

func newMCPServer() *mcpServer {
	st, _ := fsvm.New(fsvm.Options{})
	return &mcpServer{st: st}
}

var toolList = []map[string]any{
	{
		"name":        "fsvm_ingest",
		"description": "Ingest bits ('0'/'1' string) or text (UTF-8 bytes, MSB-first) into a kernel state. Starts a fresh state unless append is true.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"bits":   map[string]any{"type": "string", "description": "string of 0 and 1"},
				"text":   map[string]any{"type": "string", "description": "text whose UTF-8 bits are ingested"},
				"width":  map[string]any{"type": "integer", "minimum": 1, "maximum": 255, "default": 1},
				"sketch": map[string]any{"type": "string", "enum": []string{"v1", "v2"}, "default": "v1"},
				"append": map[string]any{"type": "boolean", "description": "continue the current state; width and sketch are ignored", "default": false},
			},
		},
	},
	{
		"name":        "fsvm_state",
		"description": "Return the current kernel state summary, including the bagua annotation.",
		"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
	},
	{
		"name":        "fsvm_sketch",
		"description": "Return the current sketch value and mode.",
		"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
	},
}

type ingestArgs struct {
	Bits   *string `json:"bits"`
	Text   *string `json:"text"`
	Width  int     `json:"width"`
	Sketch string  `json:"sketch"`
	Append bool    `json:"append"`
}

func textResult(v any, isErr bool) map[string]any {
	var s string
	if str, ok := v.(string); ok {
		s = str
	} else {
		b, _ := json.Marshal(v)
		s = string(b)
	}
	return map[string]any{"content": []map[string]any{{"type": "text", "text": s}}, "isError": isErr}
}

func (m *mcpServer) callTool(name string, raw json.RawMessage) map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch name {
	case "fsvm_state":
		return textResult(m.st.Summarize(), false)
	case "fsvm_sketch":
		return textResult(map[string]any{
			"sketch": fmt.Sprintf("0x%016x", m.st.Sketch), "sketch_mode": m.st.Mode.String(),
			"sketch_delta": m.st.SketchDelta, "bits_processed": m.st.BitsProcessed,
		}, false)
	case "fsvm_ingest":
		var a ingestArgs
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &a); err != nil {
				return textResult("invalid arguments: "+err.Error(), true)
			}
		}
		if (a.Bits == nil) == (a.Text == nil) {
			return textResult("exactly one of bits or text is required", true)
		}
		if a.Bits != nil && len(*a.Bits) > maxInput || a.Text != nil && len(*a.Text) > maxInput {
			return textResult("input too large", true)
		}
		st := m.st
		if !a.Append {
			mode := fsvm.SketchV1
			if a.Sketch != "" {
				var err error
				if mode, err = fsvm.ParseSketchMode(a.Sketch); err != nil {
					return textResult(err.Error(), true)
				}
			}
			var err error
			if st, err = fsvm.New(fsvm.Options{Width: a.Width, Mode: mode}); err != nil {
				return textResult(err.Error(), true)
			}
		}
		if a.Bits != nil {
			if err := st.IngestBitString(*a.Bits, nil); err != nil {
				return textResult(err.Error(), true)
			}
		} else {
			st.IngestBytes([]byte(*a.Text), nil)
		}
		m.st = st
		return textResult(st.Summarize(), false)
	}
	return nil
}

// handle processes one request. A nil response means a notification.
func (m *mcpServer) handle(req rpcRequest) *rpcResponse {
	isNote := len(req.ID) == 0
	reply := func(res any) *rpcResponse {
		if isNote {
			return nil
		}
		return &rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: res}
	}
	fail := func(code int, msg string) *rpcResponse {
		if isNote {
			return nil
		}
		return &rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{code, msg}}
	}
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		if p.ProtocolVersion == "" {
			p.ProtocolVersion = defaultProtocol
		}
		return reply(map[string]any{
			"protocolVersion": p.ProtocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": "fsvm-kernel", "version": version},
		})
	case "ping":
		return reply(map[string]any{})
	case "tools/list":
		return reply(map[string]any{"tools": toolList})
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil || p.Name == "" {
			return fail(-32602, "invalid params")
		}
		res := m.callTool(p.Name, p.Arguments)
		if res == nil {
			return fail(-32602, "unknown tool "+p.Name)
		}
		return reply(res)
	}
	if isNote {
		return nil // notifications/initialized and friends
	}
	return fail(-32601, "method not found: "+req.Method)
}

func (m *mcpServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		http.Error(w, "request too large or unreadable", http.StatusRequestEntityTooLarge)
		return
	}
	var req rpcRequest
	if err := json.Unmarshal(body, &req); err != nil || req.Method == "" {
		writeRPC(w, &rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{-32700, "parse error"}})
		return
	}
	resp := m.handle(req)
	if resp == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	writeRPC(w, resp)
}

func writeRPC(w http.ResponseWriter, resp *rpcResponse) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func (m *mcpServer) mux() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/mcp", m)
	mux.Handle("/", m)
	return mux
}

func cmdServe(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	addr := fs.String("addr", "127.0.0.1:8111", "listen address")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return fmt.Errorf("unexpected argument %q", pos[0])
	}
	srv := &http.Server{
		Addr: *addr, Handler: newMCPServer().mux(),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	fmt.Fprintf(stdout, "fsvm-kernel MCP server listening on http://%s/mcp\n", *addr)
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
		sctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := srv.Shutdown(sctx); err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
}
