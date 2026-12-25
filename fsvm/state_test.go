package fsvm

import (
	"errors"
	"math/rand"
	"strings"
	"testing"
	"unsafe"
)

func mustNew(t testing.TB, o Options) State {
	t.Helper()
	s, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestStateSize(t *testing.T) {
	if got := unsafe.Sizeof(State{}); got != StateSize {
		t.Fatalf("sizeof(State)=%d want %d", got, StateSize)
	}
}

func TestDilation(t *testing.T) {
	s := mustNew(t, Options{})
	var evs []EventKind
	if err := s.IngestBitString("0110111", func(e Event) { evs = append(evs, e.Kind) }); err != nil {
		t.Fatal(err)
	}
	// 1,1 -> dilate; 1,1,1 -> two more.
	if s.R != 3 || s.Dilations != 3 || len(evs) != 3 {
		t.Fatalf("R=%d dil=%d evs=%d", s.R, s.Dilations, len(evs))
	}
	if s.ZeroRun != 0 || s.LastBit != 1 {
		t.Fatalf("zero=%d last=%d", s.ZeroRun, s.LastBit)
	}
}

func TestDilationWidthNested(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	var in strings.Builder
	for i := 0; i < 5000; i++ {
		in.WriteByte('0' + byte(r.Intn(2)))
	}
	prev := uint64(1 << 62)
	for w := 1; w <= 6; w++ {
		s := mustNew(t, Options{Width: w})
		_ = s.IngestBitString(in.String(), nil)
		if s.Dilations > prev {
			t.Fatalf("width %d has more dilations (%d) than width %d (%d)", w, s.Dilations, w-1, prev)
		}
		prev = s.Dilations
	}
	s := mustNew(t, Options{Width: 2})
	_ = s.IngestBitString("11", nil)
	if s.R != 0 {
		t.Fatal("width 2 must not dilate on a 1-run of 2")
	}
	_ = s.IngestBitString("1", nil)
	if s.R != 1 {
		t.Fatal("width 2 must dilate on a 1-run of 3")
	}
}

func TestZeroRunMarkers(t *testing.T) {
	s := mustNew(t, Options{})
	var ks []uint64
	zeros := strings.Repeat("0", 40)
	_ = s.IngestBitString(zeros, func(e Event) {
		if e.Kind == EventMarker {
			ks = append(ks, e.K)
		}
	})
	if len(ks) != 3 || ks[0] != 8 || ks[1] != 16 || ks[2] != 32 {
		t.Fatalf("markers=%v want [8 16 32]", ks)
	}
	if s.Markers != 3 || s.ZeroRun != 40 {
		t.Fatalf("Markers=%d ZeroRun=%d", s.Markers, s.ZeroRun)
	}
	// A 1 resets the run and the threshold.
	_ = s.IngestBitString("1"+strings.Repeat("0", 8), func(e Event) { ks = append(ks, e.K) })
	if len(ks) != 4 || ks[3] != 8 {
		t.Fatalf("markers after reset=%v", ks)
	}
}

func TestMarkerThresholdExhaustion(t *testing.T) {
	s := mustNew(t, Options{})
	s.NextMarker = 1 << 63
	s.ZeroRun = 1<<63 - 1
	if ev := s.Ingest(0); ev.Kind != EventMarker || ev.K != 1<<63 {
		t.Fatalf("ev=%+v", ev)
	}
	if s.NextMarker != 0 {
		t.Fatalf("NextMarker=%d want 0", s.NextMarker)
	}
	if ev := s.Ingest(0); ev.Kind != EventNone {
		t.Fatalf("unexpected event %+v", ev)
	}
}

func TestWindow(t *testing.T) {
	s := mustNew(t, Options{})
	_ = s.IngestBitString("1011001", nil)
	if s.W != 0b011001 || s.WindowBits() != "011001" {
		t.Fatalf("W=%06b", s.W)
	}
}

func TestSketchV1WindowMultiplier(t *testing.T) {
	r := rand.New(rand.NewSource(42))
	seen := map[uint64]bool{}
	for i := 0; i < 3000; i++ {
		s := mustNew(t, Options{Mode: SketchV1})
		for j := 0; j < 256; j++ {
			s.Ingest(uint8(r.Intn(2)))
		}
		seen[s.Sketch] = true
	}
	if len(seen) < 2900 {
		t.Fatalf("only %d distinct sketches over 3000 streams", len(seen))
	}
}

func TestSketchV1AllZeroParityLimited(t *testing.T) {
	// Documented limitation: all-zero input only toggles one seed.
	s := mustNew(t, Options{Mode: SketchV1})
	seen := map[uint64]bool{}
	for i := 0; i < 100; i++ {
		s.Ingest(0)
		seen[s.Sketch] = true
	}
	if len(seen) != 2 {
		t.Fatalf("distinct all-zero sketches=%d want 2", len(seen))
	}
}

func TestSketchV2OddMultiplier(t *testing.T) {
	if _, err := New(Options{Mode: SketchV2, MulA: 2}); !errors.Is(err, ErrEvenMultiplier) {
		t.Fatalf("err=%v want ErrEvenMultiplier", err)
	}
	if _, err := New(Options{Mode: SketchV1, MulA: 1 << 40}); !errors.Is(err, ErrEvenMultiplier) {
		t.Fatalf("v1 err=%v", err)
	}
	if err := CheckOdd(4); err == nil {
		t.Fatal("CheckOdd(4) must fail")
	}
	if err := CheckOdd(DefaultMulA); err != nil {
		t.Fatal(err)
	}
	// Round-trip: with odd a, sk*a+b is invertible via the modular inverse.
	a := uint64(0x9E3779B97F4A7C15)
	inv := a
	for i := 0; i < 6; i++ {
		inv *= 2 - a*inv
	}
	if a*inv != 1 {
		t.Fatal("inverse computation failed")
	}
	r := rand.New(rand.NewSource(7))
	for i := 0; i < 1000; i++ {
		sk, b, rot := r.Uint64(), r.Uint64(), 1+r.Intn(63)
		m := MixSketch(sk, a, b, rot)
		back := (rotr(m, rot) - b) * inv
		if back != sk {
			t.Fatalf("round trip failed for sk=%x", sk)
		}
	}
}

func rotr(x uint64, r int) uint64 { return x>>uint(r) | x<<uint(64-r) }

func TestSketchV2DistinguishesAndIsDeterministic(t *testing.T) {
	run := func(in string, m SketchMode) uint64 {
		s := mustNew(t, Options{Mode: m})
		_ = s.IngestBitString(in, nil)
		return s.Sketch
	}
	if run("1011000111", SketchV2) != run("1011000111", SketchV2) {
		t.Fatal("not deterministic")
	}
	if run("1011000111", SketchV2) == run("1011000110", SketchV2) {
		t.Fatal("v2 collision on adjacent inputs")
	}
	if run("1011000111", SketchV1) == run("1011000111", SketchV2) {
		t.Fatal("v1 and v2 unexpectedly equal")
	}
}

func TestO1Bounded(t *testing.T) {
	for _, m := range []SketchMode{SketchV1, SketchV2} {
		s := mustNew(t, Options{Mode: m})
		buf := []byte("hello, fsvm \x00\xff\x0f")
		n := testing.AllocsPerRun(1000, func() {
			s.Ingest(1)
			s.Ingest(0)
			s.IngestBytes(buf, nil)
		})
		if n != 0 {
			t.Fatalf("mode %v allocs=%v want 0", m, n)
		}
	}
}

func TestIngestBytesMSBFirst(t *testing.T) {
	a := mustNew(t, Options{})
	b := mustNew(t, Options{})
	a.IngestBytes([]byte{0xA5}, nil)
	_ = b.IngestBitString("10100101", nil)
	if a != b {
		t.Fatal("0xA5 must equal bits 10100101")
	}
	c := mustNew(t, Options{})
	if _, err := c.Write([]byte{0xA5}); err != nil || c != a {
		t.Fatal("Write must match IngestBytes")
	}
}

func TestIngestBitStringErrors(t *testing.T) {
	s := mustNew(t, Options{})
	if err := s.IngestBitString("01 2", nil); err == nil {
		t.Fatal("expected error")
	}
	if s.BitsProcessed != 2 {
		t.Fatalf("bits=%d", s.BitsProcessed)
	}
}

func TestOptionsValidation(t *testing.T) {
	if _, err := New(Options{Width: 256}); err == nil {
		t.Fatal("width 256 accepted")
	}
	if _, err := New(Options{Width: -1}); err == nil {
		t.Fatal("width -1 accepted")
	}
	if _, err := New(Options{Mode: 9}); err == nil {
		t.Fatal("mode 9 accepted")
	}
	if _, err := ParseSketchMode("v3"); err == nil {
		t.Fatal("v3 accepted")
	}
	if m, err := ParseSketchMode("v2"); err != nil || m != SketchV2 || m.String() != "v2" {
		t.Fatal("v2 parse")
	}
}

func TestValidInvariant(t *testing.T) {
	s := mustNew(t, Options{})
	_ = s.IngestBitString("1101000000001", nil)
	if !s.Valid() {
		t.Fatal("state should be valid")
	}
	s.W = 64
	if s.Valid() {
		t.Fatal("W=64 must be invalid")
	}
}
