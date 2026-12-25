package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func rpc(t *testing.T, url, body string) (int, map[string]any) {
	t.Helper()
	resp, err := http.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var m map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&m)
	return resp.StatusCode, m
}

func toolText(t *testing.T, m map[string]any) (string, bool) {
	t.Helper()
	res := m["result"].(map[string]any)
	c := res["content"].([]any)[0].(map[string]any)
	return c["text"].(string), res["isError"].(bool)
}

func TestMCPInitializeAndToolsList(t *testing.T) {
	ts := httptest.NewServer(newMCPServer().mux())
	defer ts.Close()
	code, m := rpc(t, ts.URL+"/mcp", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`)
	if code != 200 {
		t.Fatal(code)
	}
	res := m["result"].(map[string]any)
	if res["protocolVersion"] != "2024-11-05" || res["serverInfo"].(map[string]any)["name"] != "fsvm-kernel" {
		t.Fatalf("%v", res)
	}
	if _, ok := res["capabilities"].(map[string]any)["tools"]; !ok {
		t.Fatal("no tools capability")
	}
	code, _ = rpc(t, ts.URL+"/mcp", `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	if code != http.StatusAccepted {
		t.Fatalf("notification code=%d", code)
	}
	_, m = rpc(t, ts.URL+"/mcp", `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	names := map[string]bool{}
	for _, x := range m["result"].(map[string]any)["tools"].([]any) {
		names[x.(map[string]any)["name"].(string)] = true
	}
	for _, n := range []string{"fsvm_ingest", "fsvm_state", "fsvm_sketch"} {
		if !names[n] {
			t.Errorf("missing tool %s", n)
		}
	}
}

func TestMCPToolCalls(t *testing.T) {
	ts := httptest.NewServer(newMCPServer().mux())
	defer ts.Close()
	call := func(name, args string) (string, bool) {
		_, m := rpc(t, ts.URL, `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"`+name+`","arguments":`+args+`}}`)
		return toolText(t, m)
	}
	txt, isErr := call("fsvm_ingest", `{"bits":"0000000011","sketch":"v2","width":1}`)
	if isErr {
		t.Fatal(txt)
	}
	var sum map[string]any
	_ = json.Unmarshal([]byte(txt), &sum)
	if sum["markers"].(float64) != 1 || sum["dilations"].(float64) != 1 || sum["sketch_mode"] != "v2" {
		t.Fatalf("%v", sum)
	}
	st, _ := call("fsvm_state", `{}`)
	if st != txt {
		t.Fatalf("state differs from ingest result:\n%s\n%s", st, txt)
	}
	sk, _ := call("fsvm_sketch", `{}`)
	if !strings.Contains(sk, sum["sketch"].(string)) {
		t.Fatalf("sketch %s", sk)
	}
	// append continues the session.
	txt, _ = call("fsvm_ingest", `{"text":"A","append":true}`)
	_ = json.Unmarshal([]byte(txt), &sum)
	if sum["bits_processed"].(float64) != 18 || sum["sketch_mode"] != "v2" {
		t.Fatalf("%v", sum)
	}
	// non-append resets.
	txt, _ = call("fsvm_ingest", `{"text":"A"}`)
	_ = json.Unmarshal([]byte(txt), &sum)
	if sum["bits_processed"].(float64) != 8 || sum["sketch_mode"] != "v1" {
		t.Fatalf("%v", sum)
	}
	for _, bad := range []string{`{}`, `{"bits":"1","text":"a"}`, `{"bits":"12"}`, `{"bits":"1","sketch":"v9"}`, `{"bits":"1","width":999}`, `{"bits":5}`} {
		if msg, isErr := call("fsvm_ingest", bad); !isErr {
			t.Errorf("%s accepted: %s", bad, msg)
		}
	}
}

func TestMCPErrors(t *testing.T) {
	ts := httptest.NewServer(newMCPServer().mux())
	defer ts.Close()
	_, m := rpc(t, ts.URL, `{"jsonrpc":"2.0","id":1,"method":"nope"}`)
	if m["error"].(map[string]any)["code"].(float64) != -32601 {
		t.Fatalf("%v", m)
	}
	_, m = rpc(t, ts.URL, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"zzz"}}`)
	if m["error"].(map[string]any)["code"].(float64) != -32602 {
		t.Fatalf("%v", m)
	}
	_, m = rpc(t, ts.URL, `not json`)
	if m["error"].(map[string]any)["code"].(float64) != -32700 {
		t.Fatalf("%v", m)
	}
	resp, err := http.Get(ts.URL + "/mcp")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatal(resp.StatusCode)
	}
}
