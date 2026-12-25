package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVersion(t *testing.T) {
	if version == "" {
		t.Fatal("empty version")
	}
}

func runCLI(t *testing.T, stdin string, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := run(args, strings.NewReader(stdin), &out, &errb)
	return code, out.String(), errb.String()
}

func TestCLIBitsJSON(t *testing.T) {
	code, out, errs := runCLI(t, "", "bits", "--text", "ÿ", "--json", "--sketch", "v2")
	if code != 0 {
		t.Fatalf("code=%d %s", code, errs)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatal(err, out)
	}
	// "ÿ" is C3 BF = 11000011 10111111 -> 16 bits.
	if m["bits_processed"].(float64) != 16 || m["sketch_mode"] != "v2" {
		t.Fatalf("%v", m)
	}
	if m["dilations"].(float64) != 8 { // 1-runs of 2, 3 and 6 -> 1+2+5
		t.Fatalf("dilations=%v", m["dilations"])
	}
}

func TestCLIStream(t *testing.T) {
	code, out, errs := runCLI(t, "0000 0000\n11\n", "stream")
	if code != 0 {
		t.Fatalf("code=%d %s", code, errs)
	}
	for _, want := range []string{"bits_processed: 10", "markers:        1", "dilations:      1", "[bagua:zhen:100:4:policy-boundary:act]"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if code, _, errs := runCLI(t, "01x", "stream"); code != 1 || !strings.Contains(errs, "invalid bit") {
		t.Fatalf("code=%d err=%s", code, errs)
	}
}

func TestCLIIngestFilesAndFlagOrder(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.bin")
	if err := os.WriteFile(p, []byte{0xFF, 0x00}, 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errs := runCLI(t, "", "ingest", p, "--width", "2", "--json")
	if code != 0 {
		t.Fatalf("code=%d %s", code, errs)
	}
	var m map[string]any
	_ = json.Unmarshal([]byte(out), &m)
	if m["bits_processed"].(float64) != 16 || m["width"].(float64) != 2 || m["dilations"].(float64) != 6 {
		t.Fatalf("%v", m)
	}
	code, out, _ = runCLI(t, "\xff", "ingest")
	if code != 0 || !strings.Contains(out, "bits_processed: 8") {
		t.Fatalf("stdin ingest: %d %s", code, out)
	}
	if code, _, _ := runCLI(t, "", "ingest", filepath.Join(dir, "missing")); code != 1 {
		t.Fatal("missing file must fail")
	}
}

func TestCLIErrors(t *testing.T) {
	cases := [][]string{
		{},
		{"bogus"},
		{"bits"},
		{"bits", "--text", "x", "--sketch", "v9"},
		{"bits", "--text", "x", "--width", "0x"},
		{"bits", "--text", "x", "--width", "300"},
		{"xs"},
		{"xs", "127.0.0.1:1", "--topic", "bad..topic"},
	}
	for _, c := range cases {
		if code, _, _ := runCLI(t, "", c...); code == 0 {
			t.Errorf("%v: expected failure", c)
		}
	}
	if code, out, _ := runCLI(t, "", "explain"); code != 0 || !strings.Contains(out, "NOT CLAIMED") || !strings.Contains(out, "96 bytes") {
		t.Fatal("explain output")
	}
}

func TestParseXSAddr(t *testing.T) {
	cases := []struct {
		in, base, sock string
		bad            bool
	}{
		{"http://localhost:8080/", "http://localhost:8080", "", false},
		{"https://h.example:443", "https://h.example:443", "", false},
		{"127.0.0.1:8080", "http://127.0.0.1:8080", "", false},
		{"./store/sock", "http://xs", "./store/sock", false},
		{"/run/xs/sock", "http://xs", "/run/xs/sock", false},
		{"unix:/tmp/x", "http://xs", "/tmp/x", false},
		{"", "", "", true},
		{"unix:", "", "", true},
		{"nonsense", "", "", true},
		{"http://", "", "", true},
	}
	for _, c := range cases {
		b, s, err := parseXSAddr(c.in)
		if (err != nil) != c.bad || b != c.base || s != c.sock {
			t.Errorf("%q -> %q %q %v", c.in, b, s, err)
		}
	}
}

func TestValidTopicGlob(t *testing.T) {
	good := []string{"*", "a", "prefix.*", "a.b-c_d", "a,b.*", "_x"}
	bad := []string{"", "1a", "a..b", "a.", "a b", "*a", "a,,b", "a/b", strings.Repeat("a", 256)}
	for _, g := range good {
		if err := validTopicGlob(g); err != nil {
			t.Errorf("%q rejected: %v", g, err)
		}
	}
	for _, g := range bad {
		if validTopicGlob(g) == nil {
			t.Errorf("%q accepted", g)
		}
	}
}

func fakeXS(t *testing.T, gets *[]string) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*gets = append(*gets, r.Method+" "+r.URL.RequestURI())
		if r.Method != http.MethodGet {
			t.Errorf("non-GET request %s", r.Method)
		}
		switch {
		case r.URL.Path == "/":
			io.WriteString(w, `{"id":"1","topic":"t.a","meta":{"text":"A"}}`+"\n")
			io.WriteString(w, `{"id":"2","topic":"t.b","hash":"sha256-abc","meta":{}}`+"\n")
			io.WriteString(w, `{"id":"3","topic":"t.c"}`+"\n")
			io.WriteString(w, `{"id":"4","topic":"t.d","hash":"sha256-missing"}`+"\n")
		case r.URL.Path == "/cas/sha256-abc":
			w.Write([]byte("B"))
		default:
			http.NotFound(w, r)
		}
	})
}

func TestXSOverTCP(t *testing.T) {
	var gets []string
	ts := httptest.NewServer(fakeXS(t, &gets))
	defer ts.Close()
	var out, errb bytes.Buffer
	code := run([]string{"xs", ts.URL, "--topic", "t.*", "--limit", "10", "--json"}, nil, &out, &errb)
	if code != 0 {
		t.Fatalf("code=%d %s", code, errb.String())
	}
	var m map[string]any
	if err := json.Unmarshal(out.Bytes(), &m); err != nil {
		t.Fatal(err, out.String())
	}
	if m["frames"].(float64) != 4 || m["ingested"].(float64) != 2 || m["skipped"].(float64) != 2 || m["bits_processed"].(float64) != 16 {
		t.Fatalf("%v", m)
	}
	if !strings.Contains(errb.String(), "no meta.text and no hash") || !strings.Contains(errb.String(), "cas fetch failed") {
		t.Fatalf("notes: %s", errb.String())
	}
	if len(gets) == 0 || !strings.Contains(gets[0], "topic=t.%2A") || !strings.Contains(gets[0], "limit=10") {
		t.Fatalf("gets=%v", gets)
	}
}

func TestXSOverUnixSocket(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Skip("unix sockets unavailable:", err)
	}
	var gets []string
	srv := &http.Server{Handler: fakeXS(t, &gets)}
	go srv.Serve(l)
	defer srv.Close()
	code, out, errs := runCLI(t, "", "xs", sock, "--topic", "*")
	if code != 0 || !strings.Contains(out, "frames:         4 (ingested 2, skipped 2)") {
		t.Fatalf("code=%d out=%s err=%s", code, out, errs)
	}
}

func TestXSServerError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", 500)
	}))
	defer ts.Close()
	if code, _, errs := runCLI(t, "", "xs", ts.URL, "--topic", "*"); code != 1 || !strings.Contains(errs, "500") {
		t.Fatalf("code=%d %s", code, errs)
	}
}
