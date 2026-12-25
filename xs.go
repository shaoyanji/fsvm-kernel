package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/shaoyanji/fsvm-kernel/fsvm"
)

// xsFrame is the subset of an xs frame this tool reads.
type xsFrame struct {
	ID    string         `json:"id"`
	Topic string         `json:"topic"`
	Hash  string         `json:"hash"`
	Meta  map[string]any `json:"meta"`
}

type xsReport struct {
	Frames   int `json:"frames"`
	Ingested int `json:"ingested"`
	Skipped  int `json:"skipped"`
	fsvm.Summary
}

// parseXSAddr turns an xs store address into an HTTP base URL and, for Unix
// sockets, a socket path. Accepted forms: http(s)://host:port[/], host:port,
// unix:/path, and filesystem paths (absolute, ./relative, or ending in
// "sock").
func parseXSAddr(addr string) (base string, sock string, err error) {
	addr = strings.TrimSpace(addr)
	switch {
	case addr == "":
		return "", "", errors.New("empty xs address")
	case strings.HasPrefix(addr, "http://"), strings.HasPrefix(addr, "https://"):
		u, perr := url.Parse(addr)
		if perr != nil || u.Host == "" {
			return "", "", fmt.Errorf("invalid xs address %q", addr)
		}
		return strings.TrimRight(addr, "/"), "", nil
	case strings.HasPrefix(addr, "unix:"):
		p := strings.TrimPrefix(strings.TrimPrefix(addr, "unix:"), "//")
		if p == "" {
			return "", "", errors.New("empty unix socket path")
		}
		return "http://xs", p, nil
	case strings.HasPrefix(addr, "/"), strings.HasPrefix(addr, "./"), strings.HasPrefix(addr, "../"), strings.HasSuffix(addr, "sock"):
		return "http://xs", addr, nil
	}
	if _, port, serr := net.SplitHostPort(addr); serr == nil && port != "" {
		return "http://" + addr, "", nil
	}
	return "", "", fmt.Errorf("unrecognized xs address %q (want unix:/path, /path/sock, host:port or http://...)", addr)
}

// validTopicGlob checks the xs topic charset for a comma list of globs:
// [A-Za-z_][A-Za-z0-9_.-]* with optional "*" wildcard, max 255 bytes, no
// "..", no trailing dot.
func validTopicGlob(g string) error {
	if g == "" {
		return errors.New("empty topic")
	}
	for _, part := range strings.Split(g, ",") {
		if part == "*" {
			continue
		}
		if part == "" || len(part) > 255 {
			return fmt.Errorf("invalid topic %q", part)
		}
		if strings.Contains(part, "..") || strings.HasSuffix(part, ".") {
			return fmt.Errorf("invalid topic %q (no '..' or trailing '.')", part)
		}
		for i := 0; i < len(part); i++ {
			c := part[i]
			alpha := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_'
			rest := alpha || c >= '0' && c <= '9' || c == '.' || c == '-'
			switch {
			case i == 0 && !alpha:
				return fmt.Errorf("invalid topic %q (must start with letter or _)", part)
			case c == '*' && i == len(part)-1 && i > 0 && part[i-1] == '.':
			case !rest:
				return fmt.Errorf("invalid topic %q (bad character %q)", part, c)
			}
		}
	}
	return nil
}

// frameText returns the ingestible text from meta.text.
func frameText(f xsFrame) (string, bool) {
	s, ok := f.Meta["text"].(string)
	return s, ok
}

func newXSClient(sock string) *http.Client {
	tr := &http.Transport{}
	if sock != "" {
		tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", sock)
		}
	}
	return &http.Client{Transport: tr, Timeout: 60 * time.Second}
}

func xsGet(c *http.Client, u string, accept string) (*http.Response, error) {
	req, err := http.NewRequest(http.MethodGet, u, nil) // read-only: GET only
	if err != nil {
		return nil, err
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		resp.Body.Close()
		return nil, fmt.Errorf("GET %s: %s", req.URL.Path, resp.Status)
	}
	return resp, nil
}

// xsIngest reads frames from the store and feeds their content into st.
// Notes about skipped frames go to notes.
func xsIngest(c *http.Client, base, topic string, limit int, st *fsvm.State, notes io.Writer) (xsReport, error) {
	var rep xsReport
	q := url.Values{"topic": {topic}}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	resp, err := xsGet(c, base+"/?"+q.Encode(), "application/x-ndjson")
	if err != nil {
		return rep, err
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var f xsFrame
		if err := json.Unmarshal([]byte(line), &f); err != nil {
			return rep, fmt.Errorf("bad frame JSON: %w", err)
		}
		rep.Frames++
		if f.Topic == "xs.lagged" {
			rep.Skipped++
			fmt.Fprintf(notes, "note: skipped %s (xs.lagged marker)\n", f.ID)
			continue
		}
		if text, ok := frameText(f); ok {
			st.IngestBytes([]byte(text), nil)
			rep.Ingested++
			continue
		}
		if f.Hash == "" {
			rep.Skipped++
			fmt.Fprintf(notes, "note: skipped frame %s (topic %s): no meta.text and no hash\n", f.ID, f.Topic)
			continue
		}
		cr, err := xsGet(c, base+"/cas/"+url.PathEscape(f.Hash), "")
		if err != nil {
			rep.Skipped++
			fmt.Fprintf(notes, "note: skipped frame %s: cas fetch failed: %v\n", f.ID, err)
			continue
		}
		_, cerr := io.Copy(st, cr.Body)
		cr.Body.Close()
		if cerr != nil {
			return rep, fmt.Errorf("frame %s: reading cas content: %w", f.ID, cerr)
		}
		rep.Ingested++
	}
	if err := sc.Err(); err != nil {
		return rep, err
	}
	return rep, nil
}

func cmdXS(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("xs", flag.ContinueOnError)
	var kf kernelFlags
	kf.register(fs)
	topic := fs.String("topic", "", "topic glob (e.g. 'prefix.*', '*', 'a,b')")
	limit := fs.Int("limit", 0, "maximum frames to read (0 = no limit)")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New("xs requires exactly one ADDR")
	}
	if *limit < 0 {
		return errors.New("--limit must be >= 0")
	}
	if err := validTopicGlob(*topic); err != nil {
		return err
	}
	base, sock, err := parseXSAddr(pos[0])
	if err != nil {
		return err
	}
	st, err := kf.newState()
	if err != nil {
		return err
	}
	rep, err := xsIngest(newXSClient(sock), base, *topic, *limit, &st, stderr)
	if err != nil {
		return err
	}
	rep.Summary = st.Summarize()
	if kf.json {
		return writeJSON(stdout, rep)
	}
	fmt.Fprintf(stdout, "frames:         %d (ingested %d, skipped %d)\n", rep.Frames, rep.Ingested, rep.Skipped)
	_, err = io.WriteString(stdout, formatSummary(rep.Summary))
	return err
}
