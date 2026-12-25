package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/shaoyanji/fsvm-kernel/fsvm"
)

const usage = `fsvm-kernel ` + "%s" + `

usage:
  fsvm-kernel ingest [FILE...] [--width 1] [--sketch v1|v2] [--json]
  fsvm-kernel bits --text STRING [--width N] [--sketch v1|v2] [--json]
  fsvm-kernel xs ADDR --topic GLOB [--limit N] [--width N] [--sketch v1|v2] [--json]
  fsvm-kernel stream [--width N] [--sketch v1|v2] [--json]   (bits '0'/'1' on stdin)
  fsvm-kernel serve [--addr 127.0.0.1:8111]                  (MCP server over HTTP)
  fsvm-kernel explain
`

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintf(stderr, usage, version)
		return 2
	}
	var err error
	switch args[0] {
	case "ingest":
		err = cmdIngest(args[1:], stdin, stdout)
	case "bits":
		err = cmdBits(args[1:], stdout)
	case "stream":
		err = cmdStream(args[1:], stdin, stdout)
	case "xs":
		err = cmdXS(args[1:], stdout, stderr)
	case "serve":
		err = cmdServe(args[1:], stdout, stderr)
	case "explain":
		fmt.Fprint(stdout, explainText())
	case "version", "--version":
		fmt.Fprintln(stdout, "fsvm-kernel "+version)
	case "help", "-h", "--help":
		fmt.Fprintf(stdout, usage, version)
	default:
		fmt.Fprintf(stderr, "unknown command %q\n\n", args[0])
		fmt.Fprintf(stderr, usage, version)
		return 2
	}
	if err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	return 0
}

// parseArgs parses flags interspersed with positional arguments.
func parseArgs(fs *flag.FlagSet, args []string) ([]string, error) {
	fs.SetOutput(io.Discard)
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		args = fs.Args()
		if len(args) == 0 {
			return pos, nil
		}
		pos = append(pos, args[0])
		args = args[1:]
	}
}

type kernelFlags struct {
	width  int
	sketch string
	json   bool
}

func (k *kernelFlags) register(fs *flag.FlagSet) {
	fs.IntVar(&k.width, "width", 1, "dilation width (1..255)")
	fs.StringVar(&k.sketch, "sketch", "v1", "sketch version: v1 or v2")
	fs.BoolVar(&k.json, "json", false, "emit JSON")
}

func (k *kernelFlags) newState() (fsvm.State, error) {
	m, err := fsvm.ParseSketchMode(k.sketch)
	if err != nil {
		return fsvm.State{}, err
	}
	return fsvm.New(fsvm.Options{Width: k.width, Mode: m})
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func formatSummary(s fsvm.Summary) string {
	var b strings.Builder
	fmt.Fprintf(&b, "bits_processed: %d\n", s.BitsProcessed)
	fmt.Fprintf(&b, "dilations:      %d (R=%d)\n", s.Dilations, s.R)
	fmt.Fprintf(&b, "markers:        %d\n", s.Markers)
	fmt.Fprintf(&b, "zero_run:       %d\n", s.ZeroRun)
	fmt.Fprintf(&b, "window:         %s\n", s.Window)
	fmt.Fprintf(&b, "last_bit:       %d\n", s.LastBit)
	fmt.Fprintf(&b, "width:          %d\n", s.Width)
	fmt.Fprintf(&b, "sketch:         %s (%s, delta %d)\n", s.SketchValue, s.Sketch, s.SketchDelta)
	fmt.Fprintf(&b, "bagua_byte:     %d\n", s.Bagua.Byte)
	fmt.Fprintf(&b, "posture:        %s\n", s.Bagua.Tag())
	fmt.Fprintf(&b, "end:            %s\n", s.Tag)
	return b.String()
}

func emit(w io.Writer, asJSON bool, st *fsvm.State) error {
	sum := st.Summarize()
	if asJSON {
		return writeJSON(w, sum)
	}
	_, err := io.WriteString(w, formatSummary(sum))
	return err
}

func cmdIngest(args []string, stdin io.Reader, stdout io.Writer) error {
	fs := flag.NewFlagSet("ingest", flag.ContinueOnError)
	var kf kernelFlags
	kf.register(fs)
	files, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	st, err := kf.newState()
	if err != nil {
		return err
	}
	if len(files) == 0 {
		files = []string{"-"}
	}
	for _, name := range files {
		if name == "-" {
			if _, err := io.Copy(&st, stdin); err != nil {
				return err
			}
			continue
		}
		if err := ingestFile(&st, name); err != nil {
			return err
		}
	}
	return emit(stdout, kf.json, &st)
}

func ingestFile(st *fsvm.State, name string) error {
	f, err := os.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(st, f)
	return err
}

func cmdBits(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("bits", flag.ContinueOnError)
	var kf kernelFlags
	kf.register(fs)
	var text string
	var haveText bool
	fs.Func("text", "string whose UTF-8 bytes are ingested", func(v string) error {
		text, haveText = v, true
		return nil
	})
	pos, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return fmt.Errorf("unexpected argument %q", pos[0])
	}
	if !haveText {
		return fmt.Errorf("bits requires --text STRING")
	}
	st, err := kf.newState()
	if err != nil {
		return err
	}
	st.IngestBytes([]byte(text), nil)
	return emit(stdout, kf.json, &st)
}

func cmdStream(args []string, stdin io.Reader, stdout io.Writer) error {
	fs := flag.NewFlagSet("stream", flag.ContinueOnError)
	var kf kernelFlags
	kf.register(fs)
	pos, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return fmt.Errorf("unexpected argument %q", pos[0])
	}
	st, err := kf.newState()
	if err != nil {
		return err
	}
	buf := make([]byte, 32*1024)
	for {
		n, rerr := stdin.Read(buf)
		if n > 0 {
			if err := st.IngestBitString(string(buf[:n]), nil); err != nil {
				return err
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return rerr
		}
	}
	return emit(stdout, kf.json, &st)
}

func explainText() string {
	var b strings.Builder
	b.WriteString(`FSVM kernel state (96 bytes)

  offset size field
       0    8 BitsProcessed uint64
       8    8 Dilations     uint64
      16    8 Markers       uint64
      24    8 ZeroRun       uint64   current run of 0 bits
      32    8 Sketch        uint64
      40    8 NextMarker    uint64   next zero-run length that emits MARKER
      48    8 SaltA         uint64
      56    8 SaltB         uint64
      64    8 MulA          uint64   odd sketch multiplier
      72    8 MulB          uint64   sketch v2 window multiplier
      80    4 R             uint32   dilation exponent
      84    2 W             uint16   6-bit hexagram window
      86    1 LastBit       uint8
      87    1 SketchDelta   uint8    Hamming distance of last sketch change
      88    1 Width         uint8    dilate when a 1-run is longer than Width
      89    1 Mode          uint8    1=sketch v1, 2=sketch v2
      90    2 OneRun        uint16   current 1-run (saturating)
      92    4 (padding)

Events (per bit, O(1), no allocation)
  DILATE      bit 1 ending a 1-run longer than Width: R++        ` + fsvm.EventTag(fsvm.EventDilate) + `
  MARKER(k)   ZeroRun reaches 8, 16, 32, ... (reset by a 1)      ` + fsvm.EventTag(fsvm.EventMarker) + `
  stream end  summary only                                       ` + fsvm.EndTag() + `

Summary bagua byte = code + evidence_rank*8 + pareto_parity*64 + holds*128
  posture: zhen if any DILATE, else li if any MARKER, else kun
  evidence_rank: 0 once any bit was processed, 1 for an empty state
  holds: state invariants valid; pareto_parity: events <= bits processed

Sketch v1: sk ^= seed(bit) ^ SaltA ^ W*MulA
Sketch v2: sk = RotateLeft64(sk*MulA + fold(bit, W, ZeroRun, R, salts), 1+W%63)
Multipliers must be odd; even values are rejected.

NOT CLAIMED
  - not a universal or cryptographic hash
  - the fibtransponder spec reports ~1.5% random collisions (not re-measured here)
  - pure XOR is parity-limited on all-zero input (v1 yields only 2 values)
  - width thresholds are nested: width >= n tests longer 1-runs
  - no semantic identity claim
`)
	return b.String()
}
