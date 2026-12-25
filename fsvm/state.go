// Package fsvm implements the FSVM (Fibonacci-radix streaming state machine)
// kernel: an O(1)-per-bit, fixed-footprint stream state with dilation events,
// sparse zero-run markers and a rolling sketch.
//
// [bagua:li:101:5:evidenced-policy:ground] behavior here is covered by tests.
package fsvm

import (
	"errors"
	"fmt"
	"math"
	"math/bits"
)

// SketchMode selects the sketch fold.
type SketchMode uint8

const (
	// SketchV1 is the XOR fold of a per-bit seed and a window term.
	SketchV1 SketchMode = 1
	// SketchV2 is the multiply/add/rotate fold (mixSketch).
	SketchV2 SketchMode = 2
)

// String returns "v1" or "v2".
func (m SketchMode) String() string {
	switch m {
	case SketchV1:
		return "v1"
	case SketchV2:
		return "v2"
	}
	return fmt.Sprintf("invalid(%d)", uint8(m))
}

// ParseSketchMode parses "v1" or "v2".
func ParseSketchMode(s string) (SketchMode, error) {
	switch s {
	case "v1":
		return SketchV1, nil
	case "v2":
		return SketchV2, nil
	}
	return 0, fmt.Errorf("unknown sketch mode %q (want v1 or v2)", s)
}

const (
	// DefaultMulA is the odd multiplier used by both sketch versions.
	DefaultMulA uint64 = 0x9E3779B97F4A7C15
	// DefaultMulB is the default additive window multiplier for sketch v2.
	DefaultMulB uint64 = 0xC2B2AE3D27D4EB4F
	// FirstMarker is the first zero-run length that emits a MARKER.
	FirstMarker uint64 = 8
	// StateSize is the required footprint of State in bytes.
	StateSize = 96

	seed0 uint64 = 0xD6E8FEB86659FD93
	seed1 uint64 = 0xA0761D6478BD642F
	kRun  uint64 = 0xFF51AFD7ED558CCD
	kDil  uint64 = 0xC4CEB9FE1A85EC53
)

// ErrEvenMultiplier is returned when a sketch multiplier is even.
var ErrEvenMultiplier = errors.New("fsvm: sketch multiplier must be odd")

// State is the complete kernel state. Its size is exactly StateSize bytes.
type State struct {
	BitsProcessed uint64
	Dilations     uint64
	Markers       uint64
	ZeroRun       uint64
	Sketch        uint64
	NextMarker    uint64 // next zero-run length that emits a MARKER; 0 = exhausted
	SaltA         uint64
	SaltB         uint64
	MulA          uint64
	MulB          uint64
	R             uint32 // dilation exponent
	W             uint16 // 6-bit hexagram window (last six bits)
	LastBit       uint8
	SketchDelta   uint8 // Hamming distance between previous and new sketch
	Width         uint8 // dilate when a 1-run is longer than Width
	Mode          SketchMode
	OneRun        uint16 // current 1-run length (saturating)
	_             [4]byte
}

// Options configure a new State. Zero values select defaults.
type Options struct {
	Width int        // 1..255, default 1
	Mode  SketchMode // default SketchV1
	SaltA uint64
	SaltB uint64
	MulA  uint64 // must be odd; 0 = DefaultMulA
	MulB  uint64 // 0 = DefaultMulB
}

// New returns an initialized State or an error for invalid options.
func New(o Options) (State, error) {
	if o.Width == 0 {
		o.Width = 1
	}
	if o.Width < 1 || o.Width > 255 {
		return State{}, fmt.Errorf("fsvm: width %d out of range 1..255", o.Width)
	}
	if o.Mode == 0 {
		o.Mode = SketchV1
	}
	if o.Mode != SketchV1 && o.Mode != SketchV2 {
		return State{}, fmt.Errorf("fsvm: invalid sketch mode %d", o.Mode)
	}
	if o.MulA == 0 {
		o.MulA = DefaultMulA
	}
	if o.MulA&1 == 0 {
		return State{}, ErrEvenMultiplier
	}
	if o.MulB == 0 {
		o.MulB = DefaultMulB
	}
	return State{
		Width: uint8(o.Width), Mode: o.Mode,
		SaltA: o.SaltA, SaltB: o.SaltB, MulA: o.MulA, MulB: o.MulB,
		NextMarker: FirstMarker,
	}, nil
}

// EventKind identifies an emitted event.
type EventKind uint8

const (
	EventNone EventKind = iota
	EventDilate
	EventMarker
)

// Event is the result of ingesting one bit.
type Event struct {
	Kind EventKind
	K    uint64 // zero-run length for MARKER
}

// String renders "", "DILATE" or "MARKER(k)".
func (e Event) String() string {
	switch e.Kind {
	case EventDilate:
		return "DILATE"
	case EventMarker:
		return fmt.Sprintf("MARKER(%d)", e.K)
	}
	return ""
}

// Ingest consumes one bit (only the low bit of b is used) in O(1) time with
// no allocation.
func (s *State) Ingest(b uint8) Event {
	b &= 1
	var ev Event
	s.BitsProcessed++
	if b == 1 {
		if s.OneRun < math.MaxUint16 {
			s.OneRun++
		}
		if s.LastBit == 1 && uint16(s.Width) < s.OneRun {
			s.R++
			s.Dilations++
			ev = Event{Kind: EventDilate}
		}
		s.ZeroRun = 0
		s.NextMarker = FirstMarker
	} else {
		s.OneRun = 0
		s.ZeroRun++
		if s.NextMarker != 0 && s.ZeroRun == s.NextMarker {
			s.Markers++
			ev = Event{Kind: EventMarker, K: s.ZeroRun}
			if s.NextMarker > math.MaxUint64/2 {
				s.NextMarker = 0
			} else {
				s.NextMarker <<= 1
			}
		}
	}
	s.W = (s.W<<1 | uint16(b)) & 63
	old := s.Sketch
	switch s.Mode {
	case SketchV2:
		s.Sketch = s.foldV2(b)
	default:
		s.Sketch = s.foldV1(b)
	}
	s.SketchDelta = uint8(bits.OnesCount64(old ^ s.Sketch))
	s.LastBit = b
	return ev
}

func seed(b uint8) uint64 {
	if b == 1 {
		return seed1
	}
	return seed0
}

func (s *State) foldV1(b uint8) uint64 {
	return s.Sketch ^ seed(b) ^ s.SaltA ^ uint64(s.W)*s.MulA
}

func (s *State) foldV2(b uint8) uint64 {
	t := seed(b) ^ s.SaltA
	t += uint64(s.W) * s.MulB
	t ^= s.ZeroRun * kRun
	t ^= uint64(s.R) * kDil
	t += s.SaltB
	return MixSketch(s.Sketch, s.MulA, t, 1+int(s.W%63))
}

// MixSketch is RotateLeft64(sk*a + b, r). The multiplier a must be odd for the
// multiplication to be a bijection; callers validate it (see CheckOdd).
func MixSketch(sk, a, b uint64, r int) uint64 {
	return bits.RotateLeft64(sk*a+b, r)
}

// CheckOdd returns ErrEvenMultiplier when a is even.
func CheckOdd(a uint64) error {
	if a&1 == 0 {
		return ErrEvenMultiplier
	}
	return nil
}

// IngestBytes ingests p MSB-first. fn, if non-nil, is called for each event.
func (s *State) IngestBytes(p []byte, fn func(Event)) {
	for _, c := range p {
		for i := 7; i >= 0; i-- {
			ev := s.Ingest(c >> uint(i))
			if fn != nil && ev.Kind != EventNone {
				fn(ev)
			}
		}
	}
}

// Write implements io.Writer by ingesting p as bytes, MSB-first.
func (s *State) Write(p []byte) (int, error) {
	s.IngestBytes(p, nil)
	return len(p), nil
}

// IngestBitString ingests a string of '0' and '1' characters. ASCII
// whitespace is ignored; any other character is an error and nothing after it
// is consumed.
func (s *State) IngestBitString(str string, fn func(Event)) error {
	for i := 0; i < len(str); i++ {
		var b uint8
		switch str[i] {
		case '0':
		case '1':
			b = 1
		case ' ', '\t', '\r', '\n':
			continue
		default:
			return fmt.Errorf("invalid bit character %q at offset %d", str[i], i)
		}
		if ev := s.Ingest(b); fn != nil && ev.Kind != EventNone {
			fn(ev)
		}
	}
	return nil
}

// WindowBits returns the 6-bit window as a binary string.
func (s *State) WindowBits() string {
	return fmt.Sprintf("%06b", s.W&63)
}

// Valid reports whether the state's internal invariants hold.
func (s *State) Valid() bool {
	return s.W < 64 && s.LastBit <= 1 && s.Width >= 1 &&
		(s.Mode == SketchV1 || s.Mode == SketchV2) && s.MulA&1 == 1 &&
		uint32(s.Dilations) == s.R && s.Dilations+s.Markers <= s.BitsProcessed
}
